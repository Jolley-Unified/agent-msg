package tmux

import "testing"

func TestValidateTarget(t *testing.T) {
	tests := []struct {
		name    string
		target  string
		wantErr bool
	}{
		{"valid session:window.pane", "session:0.0", false},
		{"valid session only", "my-session", false},
		{"empty", "", true},
		{"has space", "bad target", true},
		{"has tab", "bad\ttarget", true},
		{"has newline", "bad\ntarget", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateTarget(tt.target)
			if (err != nil) != tt.wantErr {
				t.Errorf("validateTarget(%q) error = %v, wantErr %v", tt.target, err, tt.wantErr)
			}
		})
	}
}

func TestResolveTarget(t *testing.T) {
	mock := &MockExecutor{}
	DefaultExecutor = mock
	defer func() { DefaultExecutor = &RealExecutor{} }()

	err := ResolveTarget("test:0.0")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(mock.Calls) != 1 {
		t.Fatalf("expected 1 call, got %d", len(mock.Calls))
	}
}
