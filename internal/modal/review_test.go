package modal

import (
	"strings"
	"testing"
)

// The screen a multi-question call shows once every question has been answered:
//
//	←  ☒ Alpha  ☒ Beta  ✔ Submit  →
//	Review your answers
//	 ● Pick alpha?   → A2
//	 ● Pick beta?    → B1
//	Ready to submit your answers?
//	❯ 1. Submit answers
//	  2. Cancel
//
// It looks like a picker and is not one. It draws no rules and no key-hint footer, and the
// session registry reports nothing for it — so both of the independent signals `answer`
// requires say the same thing, which is that this is not a question the agent asked.
//
// That makes the final commit a human's keystroke by construction, not by this tool's
// choice. Relaying every answer and then pressing Submit as well would mean overriding
// both signals at the one screen that exists to show a person what they are about to
// commit — including answers a relay did not make. Confirmed on two runs in separate
// sessions, each read after the frame stopped changing.
func TestTheReviewScreenIsNotAnAnswerablePicker(t *testing.T) {
	capture := loadCapture(t, "live-09-review-screen.txt")

	if !strings.Contains(capture, "Ready to submit your answers?") {
		t.Fatal("fixture is not the review screen")
	}
	if got := Classify(capture); got == DialogQuestion {
		t.Error("Classify read the review screen as an answerable picker; it draws no footer")
	}
	if _, err := Parse(capture); err == nil {
		t.Error("Parse returned a question from a screen with no dialog rules to bound it")
	}
}

// Every question of the call, however, is answerable — and the tab bar is how that is read
// back. This is the state after both questions were relayed.
func TestEveryQuestionReadsAnsweredOnTheReviewScreensTabBar(t *testing.T) {
	capture := loadCapture(t, "live-09-review-screen.txt")

	bar := ""
	for _, line := range strings.Split(capture, "\n") {
		if strings.Contains(line, "☒") || strings.Contains(line, "☐") {
			bar = line
			break
		}
	}
	if bar == "" {
		t.Fatal("no tab bar in the frame")
	}

	tabs := parseTabs(bar)
	if len(tabs) != 2 {
		t.Fatalf("read %d questions %v, want 2; the ✔ Submit button is not a question", len(tabs), tabs)
	}
	for _, tab := range tabs {
		if !tab.Answered {
			t.Errorf("question %q reads as unanswered; the relay answered both", tab.Header)
		}
	}
}
