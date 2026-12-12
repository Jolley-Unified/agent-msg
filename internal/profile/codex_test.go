package profile

import "testing"

func TestCodexObserve(t *testing.T) {
	const status = "  GPT-6.3-Astra high · ~ · Example"
	const hint = "  ← for agents · ? for shortcuts"
	const idle = "\n› Ask Codex to do anything\n\n" + status + "\n" + hint
	const rule = "────────────────────────"
	for _, tc := range []struct {
		name, frame string
		state       State
		prompt      string
	}{
		{"idle", idle, StateIdle, ""},
		{"busy", "• Working (3m 01s • esc to interrupt)\n  ↳ Tip: example\n" + idle, StateProcessing, ""},
		{"boxed", rule + "\n› Ask Codex to do anything\n" + rule + "\n" + status + "\n" + hint, StateIdle, ""},
		{"wrapped status", rule + "\n› Ask Codex to do anything\n" + rule + "\n  GPT-6.3-Astra xhigh · /private/tmp/mc-park-probe · Context 2% used · weekly\n  43% left · Reply with ok\n  ← for agents · ? for shortcuts                      ⚠ 2 warnings · f2 to view", StateIdle, ""},
		{"draft", "\n› first\n  second\n\n" + status, StateTyping, "first\n  second"},
		{"typed placeholder", "\n› Ask Codex to do anything\n\n" + status, StateTyping, "Ask Codex to do anything"},
		{"menu", "  Select Model and Effort\n› 1. GPT-6.3-Astra\n  enter select · esc back", StateModal, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, obs := NewRegistry().Detect(tc.frame)
			if p == nil || p.Name() != "codex" || obs.State != tc.state || obs.Prompt != tc.prompt {
				t.Fatalf("got %T %+v", p, obs)
			}
		})
	}
	for _, frame := range []string{"› plain shell", idle + "\n  1. Yes\n  enter to confirm", "› old\n\n" + status + "\n$ shell"} {
		if obs, ok := (&Codex{}).Observe(frame); ok && obs.State.AcceptsInput() {
			t.Errorf("unexpected input frame %q", frame)
		}
	}
}

func TestCodexPaste(t *testing.T) {
	p := &Codex{}
	obs, ok := p.Observe("\n› [Pasted Content 2500 chars]\n\n  GPT-6.3-Astra high · ~")
	if !ok || !obs.Contains("a long pasted message") || p.InputMode("a\nb") != InputBracketedPaste {
		t.Fatal("expected a bracketed paste and a visible paste chip")
	}
}
