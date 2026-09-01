// Package eventlog records what the loop actually did, one JSON object per line.
//
// The loop's problem was never that it failed — it was that success and failure looked
// identical from outside. A guard log said "handoff requested" whether or not anything
// was delivered; a send that timed out after 120 seconds left no trace at all. Answering
// "did this work?" took a hand-tailed log, a ps, a transcript grep and a scratch session,
// and one question ("why did that send exit early having done nothing?") could not be
// answered at all, because nothing recorded what a send did.
//
// So: every send appends its outcome, and every guard evaluation appends its decision and
// the reason for it. Plain JSONL rather than OpenTelemetry — there is no stable Go OTLP
// file exporter, which removed the only argument spans had over lines you can grep.
//
// Writing here must never break the thing being recorded. Every failure is swallowed: a
// send whose event cannot be written is still a send, and a full disk should degrade
// observability, not delivery.
package eventlog

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/joshuajolley/agent-msg/internal/flock"
	"github.com/joshuajolley/agent-msg/internal/sidecar"
)

// Rotation policy. The log is per-turn rather than per-incident — a guard evaluation is
// recorded on every turn of every session — so it grows with how much work is happening,
// not with how often the loop fires. Slow, but unbounded, and an append-only file quietly
// filling a disk is a failure mode the loop did not previously have.
const (
	maxBytes = 10 << 20 // rotate at 10 MB
	keepOld  = 2        // events.jsonl.1, events.jsonl.2 — a ~30 MB ceiling
)

// Kind distinguishes what produced a line.
type Kind string

const (
	KindSend  Kind = "send"
	KindGuard Kind = "guard"

	// KindResume is written by the PostCompact hook, through `agent-msg event`. It is
	// the far end of the same cycle the guard opens, and it lived in a separate prose
	// log until the split made "did the resume fire, and why not?" unanswerable from
	// the file self-compact tells the agent to watch.
	KindResume Kind = "resume"

	// KindAnswer is one relayed decision into an AskUserQuestion picker. Kept separate
	// from KindSend because the two have different failure modes and only one of them
	// can answer a dialog — counting them together would hide exactly that.
	KindAnswer Kind = "answer"
)

// Event is one line of the log.
//
// One flat struct for both kinds rather than a union: the whole point is that a human can
// grep it and a one-liner can aggregate it, and that is easier when every line has the
// same shape. Fields that do not apply are omitted rather than zero-filled.
type Event struct {
	TS      string `json:"ts"`
	Kind    Kind   `json:"kind"`
	Outcome string `json:"outcome"`
	Reason  string `json:"reason,omitempty"`
	Session string `json:"session,omitempty"`

	// Send fields.
	Target        string `json:"target,omitempty"`
	PaneState     string `json:"pane_state,omitempty"`
	SessionStatus string `json:"session_status,omitempty"`
	WaitMS        int64  `json:"wait_ms,omitempty"`
	LatencyMS     int64  `json:"latency_ms,omitempty"`
	Raw           bool   `json:"raw,omitempty"`
	Forced        bool   `json:"forced,omitempty"`
	Transport     string `json:"transport,omitempty"`

	// Answer fields. Noted records that a note rode along, never the note itself: it is
	// a human's steer on a live decision and belongs in the session, not in a log file
	// that outlives it.
	Option string `json:"option,omitempty"`
	Noted  bool   `json:"noted,omitempty"`

	// Guard fields. Alive is a pointer so that "the sidecar's process is gone" is
	// distinguishable from "this line is not about a sidecar".
	Pct         int    `json:"pct,omitempty"`
	Sidecar     string `json:"sidecar,omitempty"`
	SidecarAge  int64  `json:"sidecar_age_s,omitempty"`
	Alive       *bool  `json:"sidecar_alive,omitempty"`
	Source      string `json:"sidecar_source,omitempty"`
	Threshold   int    `json:"threshold,omitempty"`
	HandoffPath string `json:"handoff,omitempty"`

	Error string `json:"error,omitempty"`
}

// DefaultPath returns the log's location: beside guard.log, in the directory that already
// holds the loop's other state. AGENT_MSG_EVENT_LOG overrides it, which is how a test
// keeps its events out of the real one.
func DefaultPath() string {
	if path := os.Getenv("AGENT_MSG_EVENT_LOG"); path != "" {
		return path
	}
	return filepath.Join(sidecar.DefaultDir(), "events.jsonl")
}

// Writer appends events to one file.
type Writer struct {
	path     string
	maxBytes int64
	keep     int
}

// New returns a Writer for path. An empty path means DefaultPath.
func New(path string) *Writer {
	if path == "" {
		path = DefaultPath()
	}
	return &Writer{path: path, maxBytes: maxBytes, keep: keepOld}
}

// Append writes one event and returns nothing, on purpose.
//
// There is no error to handle: the caller is in the middle of doing the real work, and
// every sensible response to "the log write failed" is to carry on. Diagnosing a broken
// log is what AGENT_MSG_EVENTLOG_DEBUG is for.
func (w *Writer) Append(e Event) {
	if err := w.append(e); err != nil && os.Getenv("AGENT_MSG_EVENTLOG_DEBUG") != "" {
		fmt.Fprintf(os.Stderr, "eventlog: %v\n", err)
	}
}

func (w *Writer) append(e Event) error {
	if e.TS == "" {
		e.TS = time.Now().Format("2006-01-02T15:04:05.000Z07:00")
	}
	line, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("marshal event: %w", err)
	}
	line = append(line, '\n')

	if err := os.MkdirAll(filepath.Dir(w.path), 0o700); err != nil {
		return fmt.Errorf("create log dir: %w", err)
	}

	// The append takes no lock. One write of a few hundred bytes to an O_APPEND fd does
	// not interleave with another writer's on a local filesystem — the offset advance and
	// the write are a unit — which is the same property every concurrent log append relies
	// on. Locking it anyway was actively harmful: with twenty sessions appending on every
	// turn, writers spent their whole budget queueing and their events were dropped.
	file, err := os.OpenFile(w.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("open event log: %w", err)
	}
	if _, err := file.Write(line); err != nil {
		_ = file.Close()
		return fmt.Errorf("write event: %w", err)
	}
	// Size from the descriptor just written to, so the decision is about the file this
	// event actually landed in rather than whatever now answers to the name.
	info, statErr := file.Stat()
	_ = file.Close()
	if statErr != nil || info.Size() < w.maxBytes {
		return nil
	}
	return w.rotate()
}

// rotate shifts the log aside, under a lock.
//
// This is the rare half of a rare/common split: it happens once per maxBytes, where the
// append above happens on every turn of every session. It is also the only part that
// genuinely needs exclusion, because renaming a file other writers are appending to is
// exactly the race the lock exists for.
func (w *Writer) rotate() error {
	lockPath, err := flock.PathFor(w.path)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), lockWait)
	defer cancel()
	lock, err := flock.Acquire(lockPath, ctx.Done())
	if err != nil {
		// Somebody else is rotating. Theirs will do; a missed rotation costs a slightly
		// larger file, and the next append checks again.
		return nil
	}
	defer lock.Release()

	return w.rotateIfLarge()
}

// lockWait bounds how long an append will wait for another writer. Short on purpose: an
// event is worth a moment, never worth delaying a send.
const lockWait = 2 * time.Second

// rotateIfLarge shifts the log aside once it exceeds the cap, dropping the oldest file.
// Called with the lock held.
func (w *Writer) rotateIfLarge() error {
	info, err := os.Stat(w.path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("stat event log: %w", err)
	}
	if info.Size() < w.maxBytes {
		return nil
	}

	// Oldest first, so nothing is overwritten before it has been shifted along.
	oldest := fmt.Sprintf("%s.%d", w.path, w.keep)
	if err := os.Remove(oldest); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("drop oldest log: %w", err)
	}
	for n := w.keep - 1; n >= 1; n-- {
		from := fmt.Sprintf("%s.%d", w.path, n)
		to := fmt.Sprintf("%s.%d", w.path, n+1)
		if err := os.Rename(from, to); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("rotate %s: %w", from, err)
		}
	}
	if err := os.Rename(w.path, w.path+".1"); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("rotate current log: %w", err)
	}
	return nil
}

// Append writes to the default log. The convenience form, for callers with nothing to
// configure.
func Append(e Event) { New("").Append(e) }

// Bool is a helper for the Alive field, which is a pointer so absence is distinguishable
// from false.
func Bool(b bool) *bool { return &b }
