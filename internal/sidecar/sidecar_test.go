package sidecar

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// now anchors the fake clock. Ages in these tests are relative to it, so nothing depends
// on how long the test itself takes.
var now = time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC)

// testStore builds a Store over dir where `registry` is the whole world: a pid in it is
// running, and the session id it maps to is what Claude Code's registry says that pid
// belongs to. A pid mapped to a *different* session than its sidecar claims is the
// recycled-pid case — running, but not the process that wrote the file.
func testStore(dir string, registry map[int]string) *Store {
	return &Store{
		dir:   dir,
		alive: func(pid int) bool { _, running := registry[pid]; return running },
		owner: func(pid int) (string, bool) { id, known := registry[pid]; return id, known },
		now:   func() time.Time { return now },
	}
}

// owns is shorthand for the ordinary case: these pids are running and the registry
// agrees they belong to sess.
func owns(sess string, pids ...int) map[int]string {
	registry := make(map[int]string, len(pids))
	for _, pid := range pids {
		registry[pid] = sess
	}
	return registry
}

// writeSidecar drops a sidecar shaped exactly like statusline.sh writes one.
func writeSidecar(t *testing.T, dir string, pid int, sessionID string, pct float64, age time.Duration) string {
	t.Helper()
	path := filepath.Join(dir, fmt.Sprintf("%d.json", pid))
	body := fmt.Sprintf(
		`{"pid":%d,"session_id":%q,"used_percentage":%v,"context_window_size":1000000,"transcript_path":"/tmp/%s.jsonl","cwd":"/tmp","updated_at":%d}`,
		pid, sessionID, pct, sessionID, now.Add(-age).Unix())
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write sidecar: %v", err)
	}
	return path
}

// The case observed on 2026-07-28: session 3eed6e05 owns two sidecars, and the dead one
// sorts first. `grep -ls … | head -1` picked the dead one and the guard evaluated a
// percentage belonging to a process that had exited 18 hours earlier.
func TestResolvePrefersLiveOverGlobOrder(t *testing.T) {
	dir := t.TempDir()
	const sess = "3eed6e05-4862-4a45-a4fd-aad664f84437"
	dead := writeSidecar(t, dir, 73611, sess, 44, 18*time.Hour)
	live := writeSidecar(t, dir, 88839, sess, 17, 30*time.Second)

	res, err := testStore(dir, owns(sess, 88839)).Resolve(sess, 0)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if res.Path == dead {
		t.Fatalf("resolved the dead sidecar %s — glob order won", dead)
	}
	if res.Path != live {
		t.Fatalf("resolved %s, want %s", res.Path, live)
	}
	if res.UsedPercentage != 17 {
		t.Errorf("used_percentage = %v, want 17 (the live process's number)", res.UsedPercentage)
	}
	if !res.Alive {
		t.Error("Alive = false for the live sidecar")
	}
	if res.Age != 30*time.Second {
		t.Errorf("Age = %v, want 30s", res.Age)
	}
	if res.Source != SourceScan {
		t.Errorf("Source = %q, want %q", res.Source, SourceScan)
	}
}

// The same case with the filenames swapped, so the right answer is the one ReadDir hands
// over *first*.
//
// "Never by glob order" has two halves, and a suite where the correct sidecar is always
// lexically last only pins one of them: it cannot tell correct selection apart from
// last-found-wins. Both orderings, or the property is half-tested.
func TestResolvePrefersLiveWhenTheLiveOneSortsFirst(t *testing.T) {
	dir := t.TempDir()
	const sess = "3eed6e05-4862-4a45-a4fd-aad664f84437"
	live := writeSidecar(t, dir, 10000, sess, 17, 30*time.Second)
	dead := writeSidecar(t, dir, 99999, sess, 44, 18*time.Hour)

	res, err := testStore(dir, owns(sess, 10000)).Resolve(sess, 0)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if res.Path == dead {
		t.Fatalf("resolved the dead sidecar %s — last-found won", dead)
	}
	if res.Path != live {
		t.Fatalf("resolved %s, want %s", res.Path, live)
	}
}

// Recency only decides among sidecars that are equally alive — a fresher document from a
// process that has exited still describes a session that stopped moving.
func TestResolvePrefersRecentAmongLive(t *testing.T) {
	dir := t.TempDir()
	const sess = "s-recent"
	writeSidecar(t, dir, 100, sess, 20, 10*time.Minute)
	newest := writeSidecar(t, dir, 200, sess, 46, 5*time.Second)

	res, err := testStore(dir, owns(sess, 100, 200)).Resolve(sess, 0)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if res.Path != newest {
		t.Fatalf("resolved %s, want the newest %s", res.Path, newest)
	}
}

// Recency, with the newest sorting first.
func TestResolvePrefersRecentWhenTheNewestSortsFirst(t *testing.T) {
	dir := t.TempDir()
	const sess = "s-recent-first"
	newest := writeSidecar(t, dir, 100, sess, 46, 5*time.Second)
	writeSidecar(t, dir, 200, sess, 20, 10*time.Minute)

	res, err := testStore(dir, owns(sess, 100, 200)).Resolve(sess, 0)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if res.Path != newest {
		t.Fatalf("resolved %s, want the newest %s", res.Path, newest)
	}
}

// `kill -0` says a process exists, not that it is the same process. macOS reissues pids
// within hours and sidecars outlive their writers by days, so a stale file's pid comes
// back around and reads as alive — the original bug wearing a different hat.
func TestResolveTreatsARecycledPIDAsNotRunning(t *testing.T) {
	dir := t.TempDir()
	const sess = "s-recycled"
	writeSidecar(t, dir, 73611, sess, 44, 18*time.Hour)

	// Pid 73611 is running — as something else entirely.
	res, err := testStore(dir, map[int]string{73611: "an-unrelated-process-session"}).Resolve(sess, 0)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if res.Alive {
		t.Error("Alive = true for a reissued pid; 44% from last night would be fired on as fact")
	}
	// Still returned, not hidden: the caller declines to fire *and* logs why.
	if res.Path == "" || res.Age != 18*time.Hour {
		t.Errorf("want the stale sidecar reported with its age, got path=%q age=%v", res.Path, res.Age)
	}
}

// The registry disagreeing outranks recency: a fresher sidecar whose pid now belongs to
// somebody else describes nothing, while the older one still describes this session.
func TestResolvePrefersTheSidecarTheRegistryConfirms(t *testing.T) {
	dir := t.TempDir()
	const sess = "s-confirmed"
	writeSidecar(t, dir, 300, sess, 44, 10*time.Second) // fresher, but pid reissued
	genuine := writeSidecar(t, dir, 400, sess, 21, 5*time.Minute)

	res, err := testStore(dir, map[int]string{300: "someone-else", 400: sess}).Resolve(sess, 0)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if res.Path != genuine {
		t.Fatalf("resolved %s, want %s", res.Path, genuine)
	}
}

// Two sidecars written in the same second must not be ordered by how long it took to read
// the first one — which is what happens if the clock is sampled per file rather than per
// resolution, and it makes the documented tie-break unreachable.
func TestResolveTieBreaksOnPIDNotReadOrder(t *testing.T) {
	dir := t.TempDir()
	const sess = "s-tie"
	// "10001.json" sorts before "9999.json" lexically, so read order favours the higher pid.
	high := writeSidecar(t, dir, 10001, sess, 30, time.Minute)
	low := writeSidecar(t, dir, 9999, sess, 30, time.Minute)

	res, err := testStore(dir, owns(sess, 9999, 10001)).Resolve(sess, 0)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if res.Path == high {
		t.Fatalf("resolved %s — read order decided the tie, not the documented rule", high)
	}
	if res.Path != low {
		t.Fatalf("resolved %s, want %s", res.Path, low)
	}
}

// End-state 15: a pid lookup landing on another session's sidecar must not be adopted.
// Before this, the guard read `sid` out of whichever file the pid named — so a Stop hook
// could fire against a foreign session, spending its cooldown and its fire budget.
func TestResolveRejectsForeignSidecarForHintPID(t *testing.T) {
	dir := t.TempDir()
	writeSidecar(t, dir, 4242, "somebody-elses-session", 91, time.Minute)

	_, err := testStore(dir, map[int]string{4242: "somebody-elses-session"}).Resolve("my-session", 4242)
	if !errors.Is(err, ErrNoSidecar) {
		t.Fatalf("err = %v, want ErrNoSidecar — a foreign sidecar must never stand in for our own", err)
	}
}

// The recovery path: the hint is wrong but the session does own a sidecar elsewhere. The
// answer is still correct, and the mismatch is reported so it can be counted.
func TestResolveRecoversFromMismatchedHint(t *testing.T) {
	dir := t.TempDir()
	writeSidecar(t, dir, 4242, "somebody-elses-session", 91, time.Minute)
	mine := writeSidecar(t, dir, 5150, "my-session", 34, 20*time.Second)

	res, err := testStore(dir, map[int]string{4242: "somebody-elses-session", 5150: "my-session"}).Resolve("my-session", 4242)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if res.Path != mine {
		t.Fatalf("resolved %s, want %s", res.Path, mine)
	}
	if res.Source != SourceMismatch {
		t.Errorf("Source = %q, want %q so the hazard is counted rather than silent", res.Source, SourceMismatch)
	}
}

// The hint is a shortcut past the directory scan, and a shortcut that returns a dead
// sidecar while a live one sits unread in the same directory is worse than no shortcut.
// Ranking is the rule; the hint only skips it when it lands on something current.
func TestResolveDoesNotShortCircuitOnAStaleHint(t *testing.T) {
	dir := t.TempDir()
	const sess = "s-stale-hint"
	writeSidecar(t, dir, 5000, sess, 44, 18*time.Hour) // the hint, ours, process gone
	live := writeSidecar(t, dir, 6000, sess, 17, 10*time.Second)

	res, err := testStore(dir, owns(sess, 6000)).Resolve(sess, 5000)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if res.Path != live {
		t.Fatalf("resolved %s, want the live %s — the hint skipped the ranking", res.Path, live)
	}
	if res.UsedPercentage != 17 {
		t.Errorf("used_percentage = %v, want 17", res.UsedPercentage)
	}
}

// ...but when the stale hint is all there is, it is still the only account of this
// session, and the caller needs it in order to say *why* it is standing down.
func TestResolveReturnsAStaleHintWhenNothingBetterExists(t *testing.T) {
	dir := t.TempDir()
	const sess = "s-only-stale"
	only := writeSidecar(t, dir, 5000, sess, 44, 18*time.Hour)

	res, err := testStore(dir, nil).Resolve(sess, 5000)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if res.Path != only || res.Alive {
		t.Fatalf("got %s alive=%v, want %s reported as not running", res.Path, res.Alive, only)
	}
}

func TestResolveUsesHintWhenItAgrees(t *testing.T) {
	dir := t.TempDir()
	mine := writeSidecar(t, dir, 5150, "my-session", 34, 20*time.Second)

	res, err := testStore(dir, owns("my-session", 5150)).Resolve("my-session", 5150)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if res.Path != mine || res.Source != SourcePID {
		t.Fatalf("resolved %s via %q, want %s via %q", res.Path, res.Source, mine, SourcePID)
	}
}

// The statusline orphans <pid>.json.<pid> temps when it dies mid-write; three of the four
// on disk are zero bytes. Treating one as a sidecar reads the session's usage as nothing.
func TestResolveIgnoresTempLitterAndJunk(t *testing.T) {
	dir := t.TempDir()
	const sess = "s-litter"
	real := writeSidecar(t, dir, 5041, sess, 44, time.Minute)

	for name, body := range map[string]string{
		"5041.json.37650": "",
		"5041.json.44516": fmt.Sprintf(`{"pid":5041,"session_id":%q,"used_percentage":99}`, sess),
		"guard.log":       "not json at all",
		"notapid.json":    fmt.Sprintf(`{"pid":1,"session_id":%q,"used_percentage":98}`, sess),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	res, err := testStore(dir, owns(sess, 5041)).Resolve(sess, 0)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if res.Path != real {
		t.Fatalf("resolved %s, want the real sidecar %s", res.Path, real)
	}
}

func TestResolveSkipsUnreadableAndAnonymousSidecars(t *testing.T) {
	dir := t.TempDir()
	const sess = "s-broken"
	good := writeSidecar(t, dir, 700, sess, 12, time.Minute)
	// Truncated mid-write, and a complete document with no identity in it. Neither can
	// be attributed to a session, so neither may be returned for one.
	if err := os.WriteFile(filepath.Join(dir, "701.json"), []byte(`{"pid":701,"sess`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "702.json"), []byte(`{"pid":702,"used_percentage":88}`), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := testStore(dir, owns(sess, 700, 701, 702)).Resolve(sess, 701)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if res.Path != good {
		t.Fatalf("resolved %s, want %s", res.Path, good)
	}
	// An unreadable hint is a miss, not a mismatch: nothing claimed another identity.
	if res.Source != SourceScan {
		t.Errorf("Source = %q, want %q", res.Source, SourceScan)
	}
}

// Sidecars written before updated_at existed still have to be aged, or every one of them
// ranks as equally fresh.
func TestResolveFallsBackToMtimeWithoutUpdatedAt(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "900.json")
	if err := os.WriteFile(path, []byte(`{"pid":900,"session_id":"s-old","used_percentage":40}`), 0o644); err != nil {
		t.Fatal(err)
	}
	mtime := now.Add(-90 * time.Minute)
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}

	res, err := testStore(dir, owns("s-old", 900)).Resolve("s-old", 0)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if res.Age != 90*time.Minute {
		t.Errorf("Age = %v, want 90m from the mtime", res.Age)
	}
}

func TestResolveRequiresASessionID(t *testing.T) {
	dir := t.TempDir()
	writeSidecar(t, dir, 5150, "my-session", 34, time.Second)

	if _, err := testStore(dir, owns("my-session", 5150)).Resolve("", 5150); !errors.Is(err, ErrNoSessionID) {
		t.Fatalf("err = %v, want ErrNoSessionID — identity is never inferred from a pid", err)
	}
}

func TestResolveMissingDirectoryIsOrdinary(t *testing.T) {
	_, err := testStore(filepath.Join(t.TempDir(), "absent"), nil).Resolve("s", 0)
	if !errors.Is(err, ErrNoSidecar) {
		t.Fatalf("err = %v, want ErrNoSidecar", err)
	}
}
