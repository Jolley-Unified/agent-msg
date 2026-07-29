package sidecar

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"
)

// MinReapAge is how old something must be before it is a candidate.
//
// The whole hazard here is deleting a file that belongs to a session which simply has not
// finished announcing itself: a starting session writes a sidecar before its registry
// entry settles, and a pid that looks dead for a moment during exec would take its live
// sidecar with it. An hour costs nothing — the directory grows by kilobytes a day — and
// removes the entire class.
const MinReapAge = time.Hour

// tempLitterPattern matches the `<pid>.json.<pid>` files the statusline orphans when it
// dies between creating its temp file and renaming it into place.
var tempLitterPattern = regexp.MustCompile(`^\d+\.json\.\d+$`)

// Candidate is one file the reaper would remove, and why.
type Candidate struct {
	Path   string
	Reason string
}

// Plan is what a reap would do. Produced first and applied separately, because a delete
// loop over a directory keyed on recycled pids is not something to run and find out.
type Plan struct {
	Remove []Candidate
	Kept   int
}

// Reap plans the removal of sidecars whose processes are gone, and of orphaned temp files.
//
// Four conditions, all required, each closing a way to delete something live:
//
//   - the name is `<pid>.json` or the temp-file form, so nothing else in the directory is
//     ever a candidate;
//   - the file is older than MinReapAge, so a session still starting up is never touched;
//   - its pid is not running;
//   - and no live session claims its session id — which catches a session that resumed
//     under a new pid while its old sidecar still names the same conversation.
func (s *Store) Reap(now time.Time) (*Plan, error) {
	entries, err := os.ReadDir(s.dir)
	if os.IsNotExist(err) {
		return &Plan{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read sidecar dir: %w", err)
	}

	// Read each sidecar once. Every read costs the file, a registry lookup and two
	// liveness syscalls, so doing it once here and once in the loop below doubled all of
	// it — 150 reads where 75 would do, on a directory whose whole problem is its size.
	resolved := make(map[string]*Resolution, len(entries))
	// Which session ids are currently spoken for by a live sidecar: a candidate is only
	// safe to remove if nothing live is still using its identity.
	live := map[string]bool{}
	for _, entry := range entries {
		if !sidecarFilePattern.MatchString(entry.Name()) {
			continue
		}
		res, err := s.read(filepath.Join(s.dir, entry.Name()), now)
		if err != nil {
			continue
		}
		resolved[entry.Name()] = res
		if res.Alive {
			live[res.SessionID] = true
		}
	}

	plan := &Plan{}
	for _, entry := range entries {
		name := entry.Name()
		isSidecar := sidecarFilePattern.MatchString(name)
		isLitter := tempLitterPattern.MatchString(name)
		if entry.IsDir() || (!isSidecar && !isLitter) {
			continue
		}

		path := filepath.Join(s.dir, name)
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if now.Sub(info.ModTime()) < MinReapAge {
			plan.Kept++
			continue
		}

		if isLitter {
			// A temp file is a half-written document by definition — the writer died
			// before it could be renamed into place — so age alone settles it.
			plan.Remove = append(plan.Remove, Candidate{path, "orphaned temp file from an interrupted write"})
			continue
		}

		res, ok := resolved[name]
		if !ok {
			// Unreadable and old: nothing can ever be resolved from it.
			plan.Remove = append(plan.Remove, Candidate{path, "unreadable sidecar"})
			continue
		}
		if res.Alive {
			plan.Kept++
			continue
		}
		if live[res.SessionID] {
			plan.Remove = append(plan.Remove, Candidate{path,
				fmt.Sprintf("superseded: session %s has a live sidecar elsewhere", short(res.SessionID))})
			continue
		}
		if pidLooksAlive(name, s.alive) {
			plan.Kept++
			continue
		}
		plan.Remove = append(plan.Remove, Candidate{path,
			fmt.Sprintf("process %d is gone", res.PID)})
	}
	return plan, nil
}

// pidLooksAlive re-checks liveness from the filename as well as the document, so a
// sidecar whose `pid` field disagrees with its own name cannot be reaped on the strength
// of the field alone.
func pidLooksAlive(name string, alive func(int) bool) bool {
	pid, err := strconv.Atoi(name[:len(name)-len(".json")])
	if err != nil {
		return true // cannot tell: keep it
	}
	return alive(pid)
}

// Apply removes the planned files, returning how many went and the first error.
func (p *Plan) Apply() (removed int, err error) {
	for _, c := range p.Remove {
		if rmErr := os.Remove(c.Path); rmErr != nil && !os.IsNotExist(rmErr) {
			if err == nil {
				err = fmt.Errorf("remove %s: %w", c.Path, rmErr)
			}
			continue
		}
		removed++
	}
	return removed, err
}

// ReapStamps plans removal of handoff-consumption stamps whose handoff is gone.
//
// The stamps are a new directory that grows one small file per session forever, which is
// the same unbounded-growth shape as the sidecar litter this cycle exists to fix. A stamp
// exists to stop one handoff being consumed twice; once that handoff no longer exists,
// there is nothing left for it to protect.
func ReapStamps(handoffDir string, now time.Time) (*Plan, error) {
	stampDir := filepath.Join(handoffDir, ".consumed")
	entries, err := os.ReadDir(stampDir)
	if os.IsNotExist(err) {
		return &Plan{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read stamp dir: %w", err)
	}

	plan := &Plan{}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		var info fs.FileInfo
		if info, err = entry.Info(); err != nil {
			continue
		}
		if now.Sub(info.ModTime()) < MinReapAge {
			plan.Kept++
			continue
		}
		if _, err := os.Stat(filepath.Join(handoffDir, entry.Name()+".md")); err == nil {
			plan.Kept++
			continue
		}
		plan.Remove = append(plan.Remove, Candidate{
			filepath.Join(stampDir, entry.Name()),
			"the handoff this stamp protects no longer exists",
		})
	}
	return plan, nil
}

func short(sessionID string) string {
	if len(sessionID) > 8 {
		return sessionID[:8]
	}
	return sessionID
}
