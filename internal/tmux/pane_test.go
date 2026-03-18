package tmux

import (
	"fmt"
	"testing"
)

// MockExecutor records calls and returns preset responses.
type MockExecutor struct {
	Calls    [][]string
	Response string
	Err      error
}

func (m *MockExecutor) Run(args ...string) (string, error) {
	m.Calls = append(m.Calls, args)
	return m.Response, m.Err
}

func TestCapturePaneContent(t *testing.T) {
	mock := &MockExecutor{Response: "some output\nmore output"}
	DefaultExecutor = mock
	defer func() { DefaultExecutor = &RealExecutor{} }()

	got, err := CapturePaneContent("test:0.0")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "some output\nmore output" {
		t.Errorf("got %q, want %q", got, "some output\nmore output")
	}
	if len(mock.Calls) != 1 {
		t.Fatalf("expected 1 call, got %d", len(mock.Calls))
	}
	args := mock.Calls[0]
	if args[0] != "capture-pane" || args[1] != "-p" || args[2] != "-t" || args[3] != "test:0.0" {
		t.Errorf("unexpected args: %v", args)
	}
}

func TestCapturePaneContentError(t *testing.T) {
	mock := &MockExecutor{Err: fmt.Errorf("pane not found")}
	DefaultExecutor = mock
	defer func() { DefaultExecutor = &RealExecutor{} }()

	_, err := CapturePaneContent("bad:0.0")
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestSendKeysLiteral(t *testing.T) {
	mock := &MockExecutor{}
	DefaultExecutor = mock
	defer func() { DefaultExecutor = &RealExecutor{} }()

	err := SendKeys("test:0.0", "hello world", true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	args := mock.Calls[0]
	expected := []string{"send-keys", "-t", "test:0.0", "-l", "hello world"}
	for i, a := range args {
		if a != expected[i] {
			t.Errorf("arg[%d]: got %q, want %q", i, a, expected[i])
		}
	}
}

func TestSendKeysNonLiteral(t *testing.T) {
	mock := &MockExecutor{}
	DefaultExecutor = mock
	defer func() { DefaultExecutor = &RealExecutor{} }()

	err := SendKeys("test:0.0", "Enter", false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	args := mock.Calls[0]
	if len(args) != 4 {
		t.Fatalf("expected 4 args (no -l), got %d: %v", len(args), args)
	}
}

func TestSendKey(t *testing.T) {
	mock := &MockExecutor{}
	DefaultExecutor = mock
	defer func() { DefaultExecutor = &RealExecutor{} }()

	err := SendKey("test:0.0", "Escape")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	args := mock.Calls[0]
	if args[3] != "Escape" {
		t.Errorf("expected Escape key, got %q", args[3])
	}
}

func TestListPanes(t *testing.T) {
	mock := &MockExecutor{
		Response: "sess:0.0\tsess\t0\t0\t120\t40\tclaude\t12345\nsess:0.1\tsess\t0\t1\t120\t40\tzsh\t12346",
	}
	DefaultExecutor = mock
	defer func() { DefaultExecutor = &RealExecutor{} }()

	panes, err := ListPanes()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(panes) != 2 {
		t.Fatalf("expected 2 panes, got %d", len(panes))
	}
	if panes[0].Address != "sess:0.0" {
		t.Errorf("first pane address: got %q, want %q", panes[0].Address, "sess:0.0")
	}
	if panes[1].Command != "zsh" {
		t.Errorf("second pane command: got %q, want %q", panes[1].Command, "zsh")
	}
}

func TestCurrentPane(t *testing.T) {
	mock := &MockExecutor{Response: "agent-msg:0.0"}
	DefaultExecutor = mock
	defer func() { DefaultExecutor = &RealExecutor{} }()

	pane, err := CurrentPane()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if pane != "agent-msg:0.0" {
		t.Errorf("got %q, want %q", pane, "agent-msg:0.0")
	}
}

func TestParsePaneListEmpty(t *testing.T) {
	panes := parsePaneList("")
	if len(panes) != 0 {
		t.Errorf("expected empty, got %d panes", len(panes))
	}
}
