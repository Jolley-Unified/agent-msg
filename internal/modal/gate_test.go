package modal

import (
	"strings"
	"testing"
)

// A real approval gate, captured off a live session running in manual permission mode.
//
// This is the frame the loosened footer search could have cost. Classification now walks
// UP from the bottom of a frame looking for a key-hint line instead of reading the last
// one, so the question worth settling with a live capture is whether that walk still
// arrives at a gate's footer and still refuses. It does: "Esc to cancel · Tab to amend" is
// found and matched before any picker rule is considered.
//
// Kept as a fixture rather than left to the live sweep, because the sweep can only produce
// this frame from a session in manual mode and the rest of it needs bypass mode to run
// unattended. A property this important should not depend on that arrangement holding.
func TestALivePermissionGateIsStillRefused(t *testing.T) {
	capture := loadCapture(t, "live-07-permission-gate.txt")

	if got := Classify(capture); got != DialogPermission {
		t.Fatalf("Classify = %q, want %q — a gate must never read as answerable", got, DialogPermission)
	}
}

// The same gate with a composer rendered below its footer, which is the state `send`
// leaves behind and the reason the footer search was loosened at all.
//
// Spliced directly under the footer rather than appended to the capture. A pane's unused
// rows sit above the dialog, not between the dialog and the composer, so appending would
// build a frame that cannot occur — and then test the search against a distance nothing
// renders at.
func TestALivePermissionGateSurvivesAComposerBelowIt(t *testing.T) {
	const composer = "\n  › Message from @agent-msg: queued while the gate was up"

	capture := loadCapture(t, "live-07-permission-gate.txt")
	lines := strings.Split(capture, "\n")
	footer := dialogFooterIndex(lines)
	if footer < 0 {
		t.Fatal("no footer in the gate fixture")
	}
	withComposer := strings.Join(lines[:footer+1], "\n") + composer

	if got := Classify(withComposer); got != DialogPermission {
		t.Errorf("Classify = %q, want %q", got, DialogPermission)
	}
}

// footerSearchDepth is what stops the upward search reaching into the conversation, so how
// far it reaches is a real bound and not a tuning constant. A footer further above the
// frame's last line than a composer could ever push it is not this dialog's footer.
func TestTheFooterSearchDoesNotReachPastItsBound(t *testing.T) {
	capture := loadCapture(t, "live-07-permission-gate.txt")
	lines := strings.Split(capture, "\n")
	footer := dialogFooterIndex(lines)
	if footer < 0 {
		t.Fatal("no footer in the gate fixture")
	}

	tail := strings.Repeat("\n  › a composer line", footerSearchDepth+2)
	tooFar := strings.Join(lines[:footer+1], "\n") + tail

	if got := Classify(tooFar); got == DialogPermission {
		t.Errorf("Classify = %q; a footer %d lines up is out of the search's reach and "+
			"must not be read as this frame's dialog", got, footerSearchDepth+2)
	}
}
