package sidecar

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// age backdates a file so the reaper's minimum-age condition can be exercised without
// waiting an hour.
func age(t *testing.T, path string, d time.Duration) {
	t.Helper()
	when := now.Add(-d)
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatal(err)
	}
}

func planPaths(p *Plan) string {
	names := make([]string, 0, len(p.Remove))
	for _, c := range p.Remove {
		names = append(names, filepath.Base(c.Path))
	}
	return strings.Join(names, ",")
}

func removes(p *Plan, name string) bool {
	for _, c := range p.Remove {
		if filepath.Base(c.Path) == name {
			return true
		}
	}
	return false
}

func TestReapRemovesDeadSidecarsAndKeepsLiveOnes(t *testing.T) {
	dir := t.TempDir()
	dead := writeSidecar(t, dir, 111, "gone-session", 40, 0)
	live := writeSidecar(t, dir, 222, "live-session", 20, 0)
	age(t, dead, 3*time.Hour)
	age(t, live, 3*time.Hour)

	plan, err := testStore(dir, owns("live-session", 222)).Reap(now)
	if err != nil {
		t.Fatalf("Reap: %v", err)
	}
	if !removes(plan, "111.json") {
		t.Errorf("dead sidecar was kept; plan = %s", planPaths(plan))
	}
	if removes(plan, "222.json") {
		t.Errorf("live sidecar was planned for removal; plan = %s", planPaths(plan))
	}
}

// The condition that matters most. A sidecar written minutes ago may belong to a session
// still announcing itself — its registry entry lands after its first statusline render —
// and reaping it would delete a live session's only record of its own context.
func TestReapNeverTouchesAnythingRecent(t *testing.T) {
	dir := t.TempDir()
	fresh := writeSidecar(t, dir, 111, "gone-session", 40, 0)
	age(t, fresh, 5*time.Minute)

	plan, err := testStore(dir, nil).Reap(now)
	if err != nil {
		t.Fatalf("Reap: %v", err)
	}
	if len(plan.Remove) != 0 {
		t.Fatalf("reaped a %v-old file: %s", 5*time.Minute, planPaths(plan))
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Errorf("fresh sidecar disappeared: %v", err)
	}
}

// A resumed session leaves its old sidecar behind under the old pid. That is exactly the
// duplicate this reaper is for — but only because the session is provably still around
// under a different pid, so nothing is being guessed at.
func TestReapRemovesSupersededDuplicates(t *testing.T) {
	dir := t.TempDir()
	const sess = "resumed-session"
	old := writeSidecar(t, dir, 111, sess, 44, 0)
	current := writeSidecar(t, dir, 222, sess, 12, 0)
	age(t, old, 20*time.Hour)
	age(t, current, 20*time.Hour)

	plan, err := testStore(dir, owns(sess, 222)).Reap(now)
	if err != nil {
		t.Fatalf("Reap: %v", err)
	}
	if !removes(plan, "111.json") || removes(plan, "222.json") {
		t.Fatalf("wanted only the superseded sidecar removed; plan = %s", planPaths(plan))
	}
}

func TestReapRemovesOrphanedTempFilesAndLeavesEverythingElse(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"5041.json.37650", "5041.json.44516"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		age(t, path, 2*time.Hour)
	}
	// Files the reaper has no business touching, whatever their age.
	for _, name := range []string{"guard.log", "events.jsonl", "some-session-id.guard", "notes.txt"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("keep me"), 0o600); err != nil {
			t.Fatal(err)
		}
		age(t, path, 200*time.Hour)
	}

	plan, err := testStore(dir, nil).Reap(now)
	if err != nil {
		t.Fatalf("Reap: %v", err)
	}
	if len(plan.Remove) != 2 {
		t.Fatalf("plan = %s, want only the two temp files", planPaths(plan))
	}
	if _, err := plan.Apply(); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	for _, name := range []string{"guard.log", "events.jsonl", "some-session-id.guard", "notes.txt"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("reaper removed %s, which is not its business: %v", name, err)
		}
	}
}

func TestReapOnMissingDirectoryIsHarmless(t *testing.T) {
	plan, err := testStore(filepath.Join(t.TempDir(), "absent"), nil).Reap(now)
	if err != nil {
		t.Fatalf("Reap on missing dir: %v", err)
	}
	if len(plan.Remove) != 0 {
		t.Errorf("planned removals in a directory that does not exist: %s", planPaths(plan))
	}
}

func TestReapStampsOnlyWhenTheHandoffIsGone(t *testing.T) {
	handoffs := t.TempDir()
	stamps := filepath.Join(handoffs, ".consumed")
	if err := os.Mkdir(stamps, 0o700); err != nil {
		t.Fatal(err)
	}

	// One stamp whose handoff still exists, one whose handoff is gone.
	if err := os.WriteFile(filepath.Join(handoffs, "kept-session.md"), []byte("handoff"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"kept-session", "gone-session"} {
		path := filepath.Join(stamps, name)
		if err := os.WriteFile(path, []byte("123-456\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		age(t, path, 5*time.Hour)
	}

	plan, err := ReapStamps(handoffs, now)
	if err != nil {
		t.Fatalf("ReapStamps: %v", err)
	}
	if !removes(plan, "gone-session") {
		t.Errorf("orphaned stamp kept; plan = %s", planPaths(plan))
	}
	if removes(plan, "kept-session") {
		t.Errorf("removed a stamp that is still protecting a handoff; plan = %s", planPaths(plan))
	}
}
