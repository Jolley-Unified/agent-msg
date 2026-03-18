package profile

import "testing"

var cc = &ClaudeCode{}

const idlePane = `⏺ Now both the source and cache are fixed.

✻ Baked for 41s

──────────────────────────────────────────────────────────────────────────
❯
──────────────────────────────────────────────────────────────────────────
  5h:13%(2h40m) wk:33%(1d16h) | ctx:6%
  ⏵⏵ bypass permissions on (shift+tab to cycle)`

const typingPane = `  One more question about the approach.

──────────────────────────────────────────────────────────────────────────
❯ I was typing something here
──────────────────────────────────────────────────────────────────────────
  5h:13%(4h0m) wk:39%(4h0m) | ctx:26%
  ⏵⏵ bypass permissions on (shift+tab to cycle)`

const multilineTypingPane = `  Some agent output above.

──────────────────────────────────────────────────────────────────────────
❯ > Previous quoted text from the agent

  Currently I'm typing a long response that wraps
  to multiple lines in the prompt area
──────────────────────────────────────────────────────────────────────────
  5h:13%(4h0m) wk:39%(4h0m) | ctx:26%
  ⏵⏵ bypass permissions on (shift+tab to cycle)`

const processingPane = `⏺ Bash(tmux capture-pane -p ...)
  ⎿  Running…

──────────────────────────────────────────────────────────────────────────
❯
──────────────────────────────────────────────────────────────────────────
  5h:14%(3h58m) wk:39%(3h58m) | ctx:7%
  ⏵⏵ bypass permissions on · Research tmux APIs (running)`

const approvalPane = `⏺ I want to run this command.

──────────────────────────────────────────────────────────────────────────
  Allow Bash(rm -rf /tmp/test)?
  (y) Yes  (n) No  (a) Always allow  (d) Always deny
──────────────────────────────────────────────────────────────────────────
  5h:13%(4h0m) wk:39%(4h0m) | ctx:12%
  ⏵ default permissions (shift+tab to cycle)`

const nonCCPane = `joshuajolley@Joshuas-MacBook-Pro ~ % ls
Desktop  Documents  Downloads
joshuajolley@Joshuas-MacBook-Pro ~ %`

func TestDetectTUI(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		expect bool
	}{
		{"idle CC pane", idlePane, true},
		{"typing CC pane", typingPane, true},
		{"processing CC pane", processingPane, true},
		{"approval CC pane", approvalPane, true},
		{"plain shell", nonCCPane, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := cc.DetectTUI(tt.input)
			if got != tt.expect {
				t.Errorf("DetectTUI = %v, want %v", got, tt.expect)
			}
		})
	}
}

func TestDetectState(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		expect State
	}{
		{"idle", idlePane, StateIdle},
		{"typing", typingPane, StateTyping},
		{"multiline typing", multilineTypingPane, StateTyping},
		{"processing", processingPane, StateProcessing},
		{"approval", approvalPane, StateApproval},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := cc.DetectState(tt.input)
			if got != tt.expect {
				t.Errorf("DetectState = %v, want %v", got, tt.expect)
			}
		})
	}
}

func TestParsePromptContent(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		expect string
	}{
		{"idle (empty)", idlePane, ""},
		{"single line", typingPane, "I was typing something here"},
		{"multiline", multilineTypingPane, "> Previous quoted text from the agent\nCurrently I'm typing a long response that wraps\nto multiple lines in the prompt area"},
		{"approval (no prompt)", approvalPane, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := cc.ParsePromptContent(tt.input)
			if got != tt.expect {
				t.Errorf("ParsePromptContent = %q, want %q", got, tt.expect)
			}
		})
	}
}

func TestExtractPromptArea(t *testing.T) {
	area := extractPromptArea(idlePane)
	if area == "" {
		t.Error("extractPromptArea returned empty for idle pane")
	}
}

func TestRegistryDetect(t *testing.T) {
	reg := NewRegistry()
	p := reg.Detect(idlePane)
	if p == nil {
		t.Fatal("expected to detect a profile")
	}
	if p.Name() != "claude-code" {
		t.Errorf("detected %q, want %q", p.Name(), "claude-code")
	}

	p = reg.Detect(nonCCPane)
	if p != nil {
		t.Errorf("expected nil for non-CC pane, got %q", p.Name())
	}
}
