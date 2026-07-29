// Package sidecar reads the context sidecars Claude Code's statusline writes.
//
// ~/.claude/.ctx/<pid>.json is the only channel exposing a session's context-window
// usage, and it is keyed on the claude process's pid — which makes a bare pid lookup
// tempting and wrong. Pids get recycled, a resumed session leaves its previous sidecar
// behind, and roughly two thirds of the directory belongs to processes that are gone.
// "The file named after my pid" therefore answers *some* session's usage, not
// necessarily this one's.
//
// The session id a hook receives on stdin is the authority. Every read here is validated
// against it: a sidecar whose session id differs is rejected rather than returned, and
// where several match, the live and most recently written one wins instead of whatever
// the directory listing happened to yield first.
package sidecar

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	"github.com/joshuajolley/agent-msg/internal/session"
)

// Errors returned by Resolve.
var (
	// ErrNoSessionID means the caller did not supply the identity to validate against.
	// Guessing from the pid is exactly the behaviour this package exists to remove, so
	// there is no fallback.
	ErrNoSessionID = errors.New("a session id is required")

	// ErrNoSidecar means no sidecar in the directory belongs to that session. It is an
	// ordinary condition — a session that has not rendered a statusline yet has no
	// sidecar — and callers should treat it as "nothing to do", not as a failure.
	ErrNoSidecar = errors.New("no sidecar for this session")
)

// Sidecar is the on-disk document, as statusline.sh writes it.
type Sidecar struct {
	PID               int     `json:"pid"`
	SessionID         string  `json:"session_id"`
	UsedPercentage    float64 `json:"used_percentage"`
	ContextWindowSize int     `json:"context_window_size"`
	TranscriptPath    string  `json:"transcript_path"`
	CWD               string  `json:"cwd"`
	UpdatedAt         int64   `json:"updated_at"`
}

// Source records how a sidecar was found, so a caller can log the difference between
// the cheap path and the one that had to recover from a bad pid.
type Source string

const (
	// SourcePID means the pid the caller offered named a sidecar that turned out to
	// belong to the right session — the ordinary case.
	SourcePID Source = "pid"

	// SourceScan means the caller offered no pid, or the file for it did not exist,
	// and the directory scan found the session's sidecar.
	SourceScan Source = "scan"

	// SourceMismatch means the pid named a sidecar belonging to a *different* session.
	// The scan recovered, but the caller should count this: it is the stale-pid hazard
	// happening, and it is invisible unless someone records it.
	SourceMismatch Source = "scan-after-mismatch"
)

// Resolution is a sidecar plus what a caller needs to decide whether to believe it.
type Resolution struct {
	Sidecar
	Path string
	// Alive means the process that wrote this sidecar is still the process holding that
	// pid — not merely that some process does. See stillRunning.
	Alive  bool
	Age    time.Duration
	Source Source
}

// Store reads sidecars from a directory.
type Store struct {
	dir string
	// alive, owner and now are overridable so tests can build a directory of dead and
	// recycled pids without racing the process table, the registry, or the clock.
	alive func(pid int) bool
	owner func(pid int) (sessionID string, known bool)
	now   func() time.Time
}

// DefaultDir returns the statusline's sidecar directory.
func DefaultDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ".claude/.ctx"
	}
	return filepath.Join(home, ".claude", ".ctx")
}

// NewStore returns a Store reading from dir, resolving liveness against the default
// session registry. An empty dir means DefaultDir.
func NewStore(dir string) *Store { return NewStoreWithRegistry(dir, "") }

// NewStoreWithRegistry additionally names the session registry directory.
//
// The two travel together: a sidecar is only believed when the registry agrees about it,
// so pointing one at a fixture directory and leaving the other on the real $HOME produces
// an answer assembled from two different machines.
func NewStoreWithRegistry(dir, registryDir string) *Store {
	if dir == "" {
		dir = DefaultDir()
	}
	registry := session.NewStore(registryDir)
	return &Store{
		dir:   dir,
		alive: session.Alive,
		owner: func(pid int) (string, bool) {
			sess, err := registry.ByPID(pid)
			if err != nil {
				return "", false
			}
			return sess.SessionID, true
		},
		now: time.Now,
	}
}

// sidecarFilePattern matches the <pid>.json naming. It deliberately excludes the
// `<pid>.json.<pid>` temp files the statusline orphans when it dies mid-write: those
// are truncated or half-written, and treating one as a sidecar is how a session reads
// its own usage as zero.
var sidecarFilePattern = regexp.MustCompile(`^\d+\.json$`)

// Resolve returns the sidecar belonging to sessionID.
//
// hintPID is the caller's guess — a hook's $PPID, which is usually the claude process.
// It is a shortcut, never an authority: the file it names is returned only if it agrees
// about the session id. Otherwise, and whenever the guess is absent or missing, the
// directory is scanned and the best match wins: alive before dead, then most recently
// written. Glob order never decides anything.
func (s *Store) Resolve(sessionID string, hintPID int) (*Resolution, error) {
	if sessionID == "" {
		return nil, ErrNoSessionID
	}

	// One clock reading for the whole resolution, so two sidecars written in the same
	// second compare as equally fresh rather than differing by however long it took to
	// read the first one — which is what decides the tie below.
	at := s.now()

	mismatched := false
	var staleHint *Resolution
	if hintPID > 0 {
		res, err := s.read(filepath.Join(s.dir, strconv.Itoa(hintPID)+".json"), at)
		switch {
		case err == nil && res.SessionID == sessionID && res.Alive:
			res.Source = SourcePID
			return res, nil
		case err == nil && res.SessionID == sessionID:
			// Ours, but its process is gone. Taking the shortcut here would return a
			// dead sidecar while a live one sat unread in the same directory — the
			// ranking below exists precisely to prefer the live one, and a hint is not
			// a reason to skip it. Kept as the fallback for when the scan finds nothing.
			staleHint = res
		case err == nil:
			// The pid named a real sidecar owned by somebody else. Recoverable, but
			// worth carrying forward — this is the hazard, observed.
			mismatched = true
		}
	}

	entries, err := os.ReadDir(s.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNoSidecar
	}
	if err != nil {
		return nil, fmt.Errorf("read sidecar dir: %w", err)
	}

	var best *Resolution
	for _, entry := range entries {
		if entry.IsDir() || !sidecarFilePattern.MatchString(entry.Name()) {
			continue
		}
		res, err := s.read(filepath.Join(s.dir, entry.Name()), at)
		if err != nil || res.SessionID != sessionID {
			continue
		}
		if better(res, best) {
			best = res
		}
	}
	if best == nil {
		// Nothing better exists, so the stale one the hint found is the only account of
		// this session there is. Returned rather than hidden: the caller declines to act
		// on it *and* records why, which is the difference between a counted staleness
		// and an invisible one.
		if staleHint != nil {
			staleHint.Source = SourcePID
			return staleHint, nil
		}
		return nil, ErrNoSidecar
	}

	best.Source = SourceScan
	if mismatched {
		best.Source = SourceMismatch
	}
	return best, nil
}

// better reports whether candidate should displace incumbent.
//
// Liveness outranks recency because a dead process's percentage describes a session that
// has stopped moving, however recently it was written; among equals the newer file is
// the truer one. Ties break on the lower pid purely so the result is deterministic.
func better(candidate, incumbent *Resolution) bool {
	if incumbent == nil {
		return true
	}
	if candidate.Alive != incumbent.Alive {
		return candidate.Alive
	}
	if candidate.Age != incumbent.Age {
		return candidate.Age < incumbent.Age
	}
	return candidate.PID < incumbent.PID
}

// read loads one sidecar and decorates it with the facts that are not in the file:
// whether its process still exists and how stale the document is.
func (s *Store) read(path string, at time.Time) (*Resolution, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc Sidecar
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse sidecar %s: %w", path, err)
	}
	if doc.SessionID == "" {
		return nil, fmt.Errorf("sidecar %s has no session id", path)
	}

	written := time.Unix(doc.UpdatedAt, 0)
	if doc.UpdatedAt <= 0 {
		// Older sidecars predate the updated_at field; the mtime says the same thing
		// one write later.
		var info fs.FileInfo
		if info, err = os.Stat(path); err != nil {
			return nil, err
		}
		written = info.ModTime()
	}

	age := at.Sub(written)
	if age < 0 {
		age = 0 // a clock skew ahead of us is not freshness worth ranking on
	}

	return &Resolution{
		Sidecar: doc,
		Path:    path,
		Alive:   s.stillRunning(doc),
		Age:     age,
	}, nil
}

// stillRunning reports whether the process that wrote this sidecar is the one that holds
// the pid now.
//
// `kill -0` alone cannot answer that. It says a process exists, not that it is the same
// process: macOS wraps its pid space in hours on a busy machine, and sidecars outlive
// their writers by days, so a stale file's pid gets reissued to something unrelated and
// then reads as alive. That is the original bug wearing a different hat — a bare pid
// question trusted without asking whose it is.
//
// Claude Code's session registry settles it, because it is keyed on the same pid and
// carries the session id too. Agreement between the two is the only thing that proves the
// sidecar's process is still the session's process.
//
// A live session with no registry entry therefore reads as not-running, and the guard
// declines to fire. That is the safe direction and a rare one: the registry is written
// when a session's status changes, so a session that has been working long enough to fill
// its context window has one.
func (s *Store) stillRunning(doc Sidecar) bool {
	if !s.alive(doc.PID) {
		return false
	}
	owner, known := s.owner(doc.PID)
	return known && owner == doc.SessionID
}
