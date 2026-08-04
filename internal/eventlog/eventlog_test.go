package eventlog

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func readLines(t *testing.T, path string) []map[string]any {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatalf("open log: %v", err)
	}
	defer func() { _ = file.Close() }()

	var out []map[string]any
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		if strings.TrimSpace(scanner.Text()) == "" {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal(scanner.Bytes(), &obj); err != nil {
			t.Fatalf("line is not JSON: %q: %v", scanner.Text(), err)
		}
		out = append(out, obj)
	}
	return out
}

func TestAppendWritesOneParseableLinePerEvent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	w := New(path)

	w.Append(Event{Kind: KindSend, Outcome: "delivered", Target: "sess:0.0", LatencyMS: 1200})
	w.Append(Event{Kind: KindGuard, Outcome: "fired", Reason: "over threshold", Pct: 44})

	lines := readLines(t, path)
	if len(lines) != 2 {
		t.Fatalf("got %d lines, want 2", len(lines))
	}
	if lines[0]["kind"] != "send" || lines[0]["target"] != "sess:0.0" {
		t.Errorf("send line wrong: %v", lines[0])
	}
	if lines[1]["kind"] != "guard" || lines[1]["reason"] != "over threshold" {
		t.Errorf("guard line wrong: %v", lines[1])
	}
	if _, ok := lines[0]["ts"].(string); !ok {
		t.Error("no timestamp on the event")
	}
	// Fields that do not apply to a kind stay out of its line, so the log reads as what
	// happened rather than a wall of zeroes.
	if _, present := lines[0]["pct"]; present {
		t.Error("send event carries a guard-only field")
	}
}

// End-state 4. The log is diagnostic; the send is the job. A caller must not be able to
// fail because the log could not be written — which is enforced here by the type system
// as much as by this test: Append returns nothing to check.
func TestAppendSurvivesAnUnwritableLog(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.jsonl")

	// A directory where the file should be: every open-for-write fails, permanently.
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		New(path).Append(Event{Kind: KindSend, Outcome: "delivered"})
	}()
	<-done // a panic here fails the test; a hang is the other failure worth catching
}

func TestAppendSurvivesAnUnwritableDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "readonly")
	if err := os.Mkdir(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	New(filepath.Join(dir, "events.jsonl")).Append(Event{Kind: KindGuard, Outcome: "fired"})
}

func TestRotationBoundsTheLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	w := New(path)
	w.maxBytes = 512 // small enough that a handful of events trips it
	w.keep = 2

	for i := 0; i < 40; i++ {
		w.Append(Event{Kind: KindSend, Outcome: "delivered", Target: fmt.Sprintf("sess:0.%d", i)})
	}

	for _, suffix := range []string{"", ".1", ".2"} {
		if _, err := os.Stat(path + suffix); err != nil {
			t.Errorf("expected %s to exist: %v", path+suffix, err)
		}
	}
	// The whole point of a cap: the oldest file is dropped, not kept forever.
	if _, err := os.Stat(path + ".3"); !os.IsNotExist(err) {
		t.Errorf("kept more history than the policy allows: %v", err)
	}

	// The live file is still a valid log, not a truncated fragment.
	lines := readLines(t, path)
	if len(lines) == 0 {
		t.Fatal("current log is empty after rotation")
	}
	last := lines[len(lines)-1]
	if last["target"] != "sess:0.39" {
		t.Errorf("newest event is %v, want the last one written", last["target"])
	}
}

func TestDefaultPathHonoursTheEnvironmentOverride(t *testing.T) {
	t.Setenv("AGENT_MSG_EVENT_LOG", "/tmp/somewhere-else.jsonl")
	if got := DefaultPath(); got != "/tmp/somewhere-else.jsonl" {
		t.Errorf("DefaultPath() = %q, want the override", got)
	}
}

// Concurrent writers are the normal case, not an edge one: every guard evaluation on
// every turn of every session appends here, and there are ~20 sessions on this machine.
// Without these, the entire lock could be deleted and the suite stayed green — the
// textbook "would still pass if the code under test were removed".
func TestConcurrentAppendsAllLandIntact(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	const writers = 50

	var wg sync.WaitGroup
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			New(path).Append(Event{Kind: KindGuard, Outcome: "fired", Target: fmt.Sprintf("w%d", i)})
		}(i)
	}
	wg.Wait()

	// readLines fails the test on any line that is not parseable JSON, so a torn write
	// is caught here as well as a lost one.
	lines := readLines(t, path)
	if len(lines) != writers {
		t.Fatalf("got %d lines, want %d — appends were lost or torn", len(lines), writers)
	}
	seen := map[string]bool{}
	for _, l := range lines {
		seen[fmt.Sprint(l["target"])] = true
	}
	if len(seen) != writers {
		t.Errorf("%d distinct events survived, want %d", len(seen), writers)
	}
}

// The hazard the lock actually exists for: one writer passing the size check while
// another rotates the file out from under it, so the first writes into a file that is
// being renamed away.
func TestConcurrentAppendsAcrossARotation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	const writers = 60
	const keep = 8 // deep enough that nothing is dropped by policy

	var wg sync.WaitGroup
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			w := New(path)
			w.maxBytes = 512
			w.keep = keep
			w.Append(Event{Kind: KindGuard, Outcome: "fired", Target: fmt.Sprintf("w%d", i)})
		}(i)
	}
	wg.Wait()

	total := 0
	for n := 0; n <= keep; n++ {
		p := path
		if n > 0 {
			p = fmt.Sprintf("%s.%d", path, n)
		}
		if _, err := os.Stat(p); err == nil {
			total += len(readLines(t, p))
		}
	}
	if total != writers {
		t.Fatalf("%d events survived rotation, want %d — a rotation raced an append", total, writers)
	}
}
