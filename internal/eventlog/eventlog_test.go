package eventlog

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readLines(t *testing.T, path string) []map[string]any {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatalf("open log: %v", err)
	}
	defer file.Close()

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
	t.Cleanup(func() { os.Chmod(dir, 0o700) })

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
