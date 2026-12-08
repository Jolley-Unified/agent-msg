package target

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/joshuajolley/agent-msg/internal/session"
	"github.com/joshuajolley/agent-msg/internal/tmux"
)

const (
	claudeIdleFrame = "────────────────────────────────────────\n❯\n────────────────────────────────────────\n  5h:13%(4h0m) | ctx:6%"
	agyIdleFrame    = "────────────────────────────────────────\n>\n────────────────────────────────────────"
	shellFrame      = "josh@mac ~ % ls\nREADME.md"
)

func writeTestStore(t *testing.T, entries []map[string]any) *session.Store {
	t.Helper()
	dir := t.TempDir()
	// Use our own PID for the first entry or override alive check? Store.ByPID checks
	// session.Alive(pid) which uses kill(pid, 0) — so for hermetic tests with multiple
	// distinct PIDs we plant our own PID (alive) or skip liveness? Wait: Store.All checks
	// alive(sess.PID), and os.Getpid() is guaranteed alive, as is os.Getppid()!
	// Even better, write files under real alive PIDs (pid 1, os.Getppid(), os.Getpid()).
	for _, entry := range entries {
		pid := entry["pid"].(int)
		data, err := json.Marshal(entry)
		if err != nil {
			t.Fatalf("marshal session: %v", err)
		}
		path := filepath.Join(dir, fmt.Sprintf("%d.json", pid))
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatalf("write session %d: %v", pid, err)
		}
	}
	return session.NewStore(dir)
}

func TestDiscoverDeduplicatesTmuxAndStandaloneSessions(t *testing.T) {
	tmuxPID := os.Getpid()
	desktopPID := os.Getppid()
	nonPeerablePID := 1 // launchd / init is always alive (kill 0 returns EPERM -> Alive=true)

	store := writeTestStore(t, []map[string]any{
		{
			"pid":                 tmuxPID,
			"sessionId":           "sess-tmux",
			"entrypoint":          "cli",
			"name":                "mc-custom-role-navigation/01",
			"status":              "idle",
			"peerProtocol":        1,
			"messagingSocketPath": "/tmp/live-tmux.sock",
		},
		{
			"pid":                 desktopPID,
			"sessionId":           "sess-desktop",
			"entrypoint":          "claude-desktop",
			"name":                "Orchestration",
			"status":              "idle",
			"peerProtocol":        1,
			"messagingSocketPath": "/tmp/live-desktop.sock",
		},
		{
			"pid":          nonPeerablePID,
			"sessionId":    "sess-nopeer",
			"entrypoint":   "claude-desktop",
			"name":         "No Socket",
			"status":       "idle",
			"peerProtocol": 0,
		},
	})

	disc := Discover(DiscoverOptions{
		Store: store,
		ListPanes: func() ([]tmux.PaneInfo, error) {
			return []tmux.PaneInfo{
				{Address: "mc-custom-role-navigation:0.0", PID: fmt.Sprintf("%d", tmuxPID)},
				{Address: "agy-setup:0.0", PID: "999991"},
				{Address: "main:0.0", PID: "999992"},
			}, nil
		},
		CapturePane: func(addr string) (string, error) {
			switch addr {
			case "mc-custom-role-navigation:0.0":
				return claudeIdleFrame, nil
			case "agy-setup:0.0":
				return agyIdleFrame, nil
			default:
				return shellFrame, nil
			}
		},
		SocketExists: func(path string) bool {
			return path == "/tmp/live-desktop.sock" || path == "/tmp/live-tmux.sock"
		},
	})

	if disc.TmuxErr != nil {
		t.Fatalf("unexpected TmuxErr: %v", disc.TmuxErr)
	}
	if len(disc.Targets) != 4 {
		t.Fatalf("got %d targets (%+v), want 4 (3 panes + 1 standalone desktop)", len(disc.Targets), disc.Targets)
	}

	desktop := disc.Targets[3]
	if desktop.Kind != KindSession || desktop.Address != fmt.Sprintf("pid:%d", desktopPID) || desktop.TUI != "claude-desktop" || desktop.Name != "Orchestration" {
		t.Errorf("unexpected standalone desktop target: %+v", desktop)
	}

	valid := ValidOnly(disc.Targets)
	if len(valid) != 3 {
		t.Fatalf("ValidOnly returned %d targets, want 3 (omitting main:0.0 unknown shell)", len(valid))
	}
	for _, vt := range valid {
		if vt.Address == "main:0.0" {
			t.Error("ValidOnly included unknown shell pane main:0.0")
		}
	}
}

func TestDiscoverReturnsStandaloneSessionsWhenTmuxUnavailable(t *testing.T) {
	desktopPID := os.Getpid()
	store := writeTestStore(t, []map[string]any{
		{
			"pid":                 desktopPID,
			"sessionId":           "sess-desktop",
			"entrypoint":          "claude-desktop",
			"name":                "Shippy",
			"status":              "busy",
			"peerProtocol":        1,
			"messagingSocketPath": "/tmp/live-shippy.sock",
		},
	})

	disc := Discover(DiscoverOptions{
		Store:        store,
		ListPanes:    func() ([]tmux.PaneInfo, error) { return nil, errors.New("no server running") },
		SocketExists: func(path string) bool { return path == "/tmp/live-shippy.sock" },
	})

	if disc.TmuxErr == nil {
		t.Fatal("expected TmuxErr to be preserved")
	}
	if len(disc.Targets) != 1 || disc.Targets[0].Name != "Shippy" {
		t.Fatalf("expected standalone Shippy session despite tmux error, got %+v", disc.Targets)
	}
}

func TestSuggestFindsCloseMatches(t *testing.T) {
	fleet := []Target{
		{Kind: KindPane, Address: "agy-setup:0.0", TUI: "agy", Pane: "idle", Valid: true},
		{Kind: KindPane, Address: "agy-setup:0.1", TUI: "agy", Pane: "processing", Valid: true},
		{Kind: KindPane, Address: "agy-setup:0.2", TUI: "agy", Pane: "idle", Valid: true},
		{Kind: KindPane, Address: "login-issue:0.0", TUI: "claude-code", Pane: "idle", Valid: true},
		{Kind: KindPane, Address: "mc-custom-role-navigation:0.0", TUI: "claude-code", Pane: "idle", Valid: true},
		{Kind: KindPane, Address: "mc-org-settings-nav-permissions-2:0.0", TUI: "claude-code", Pane: "idle", Valid: true},
		{Kind: KindPane, Address: "mc-payer-management-nav-permissions:0.0", TUI: "claude-code", Pane: "idle", Valid: true},
		{Kind: KindPane, Address: "mc-stuck-careplan-reloading-spinner:0.0", TUI: "claude-code", Pane: "idle", Valid: true},
		{Kind: KindPane, Address: "transcript:0.0", TUI: "claude-code", Pane: "idle", Valid: true},
		{Kind: KindPane, Address: "main:0.0", TUI: "unknown", Pane: "-", Valid: false},
		{Kind: KindSession, Address: "pid:27764", TUI: "claude-desktop", Session: "idle", Name: "Orchestration", Valid: true},
		{Kind: KindSession, Address: "pid:99477", TUI: "claude-desktop", Session: "busy", Name: "Shippy", Valid: true},
	}

	t.Run("multi-word typo with plural mismatch", func(t *testing.T) {
		got := Suggest("custom-roles-navigation", fleet)
		if len(got) == 0 || got[0].Address != "mc-custom-role-navigation:0.0" {
			t.Fatalf("Suggest(custom-roles-navigation) = %+v, want mc-custom-role-navigation:0.0 first", got)
		}
		if len(got) != 1 {
			t.Errorf("expected only mc-custom-role-navigation:0.0, got %d matches: %+v", len(got), got)
		}
	})

	t.Run("substring keeps all matching targets without top-N cap", func(t *testing.T) {
		got := Suggest("nav-permissions", fleet)
		if len(got) != 2 {
			t.Fatalf("Suggest(nav-permissions) returned %d targets (%+v), want both nav-permissions panes", len(got), got)
		}
	})

	t.Run("typo on session prefix suggests all panes in that session", func(t *testing.T) {
		got := Suggest("agy-setpu:0.9", fleet)
		if len(got) != 3 {
			t.Fatalf("Suggest(agy-setpu:0.9) returned %d targets (%+v), want all 3 agy-setup panes", len(got), got)
		}
	})

	t.Run("typo on Claude Desktop session name", func(t *testing.T) {
		got := Suggest("orchestraiton", fleet)
		if len(got) == 0 || got[0].Address != "pid:27764" {
			t.Fatalf("Suggest(orchestraiton) = %+v, want pid:27764 (Orchestration)", got)
		}
		got = Suggest("shipy", fleet)
		if len(got) == 0 || got[0].Address != "pid:99477" {
			t.Fatalf("Suggest(shipy) = %+v, want pid:99477 (Shippy)", got)
		}
	})

	t.Run("unknown shell panes are never suggested", func(t *testing.T) {
		if got := Suggest("main:0.0", fleet); len(got) != 0 {
			t.Errorf("Suggest(main:0.0) = %+v, want none for invalid shell pane", got)
		}
	})

	t.Run("unrelated query yields empty list", func(t *testing.T) {
		if got := Suggest("zzzz-nonexistent", fleet); len(got) != 0 {
			t.Errorf("Suggest(zzzz-nonexistent) = %+v, want none", got)
		}
	})
}

func TestResolveFastPathAndStandaloneDesktopAndSuggestions(t *testing.T) {
	desktopPID := os.Getpid()
	store := writeTestStore(t, []map[string]any{
		{
			"pid":                 desktopPID,
			"sessionId":           "uuid-orch",
			"entrypoint":          "claude-desktop",
			"name":                "VR Panes",
			"status":              "idle",
			"peerProtocol":        1,
			"messagingSocketPath": "/tmp/vr.sock",
		},
	})

	t.Run("valid tmux pane takes fast path without calling Discover", func(t *testing.T) {
		res, err := Resolve(ResolveRequest{
			Target:  "agy-setup:0.0",
			Store:   store,
			PanePID: func(string) (int, error) { return 17111, nil },
			DiscoverOpts: DiscoverOptions{
				ListPanes: func() ([]tmux.PaneInfo, error) {
					t.Fatal("Discover should not run on valid tmux fast path")
					return nil, nil
				},
			},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Pane != "agy-setup:0.0" || res.PeerSession != nil {
			t.Errorf("got %+v, want tmux pane agy-setup:0.0", res)
		}
	})

	t.Run("standalone desktop session resolves by name, pid:N, --pid, and --session-id", func(t *testing.T) {
		noPane := func(int) (string, error) { return "", errors.New("no pane") }
		noTmuxTarget := func(string) (int, error) { return 0, errors.New("not found") }

		for _, req := range []ResolveRequest{
			{Target: "vr panes", Store: store, PanePID: noTmuxTarget, PaneForPID: noPane},
			{Target: fmt.Sprintf("pid:%d", desktopPID), Store: store, PanePID: noTmuxTarget, PaneForPID: noPane},
			{PID: desktopPID, Store: store, PaneForPID: noPane},
			{SessionID: "uuid-orch", Store: store, PaneForPID: noPane},
		} {
			res, err := Resolve(req)
			if err != nil {
				t.Fatalf("Resolve(%+v) failed: %v", req, err)
			}
			if res.Pane != "" || res.PeerSession == nil || res.PeerSession.PID != desktopPID || res.Label != "VR Panes" {
				t.Errorf("Resolve(%+v) = %+v, want standalone VR Panes session", req, res)
			}
		}
	})

	t.Run("RequirePane refuses standalone desktop session", func(t *testing.T) {
		_, err := Resolve(ResolveRequest{
			Target:      "VR Panes",
			RequirePane: true,
			Store:       store,
			PanePID:     func(string) (int, error) { return 0, errors.New("not found") },
			PaneForPID:  func(int) (string, error) { return "", errors.New("no tmux pane") },
		})
		if err == nil {
			t.Fatal("expected error when RequirePane=true on standalone desktop session")
		}
	})

	t.Run("missing target returns NotFoundError with Did you mean suggestions", func(t *testing.T) {
		_, err := Resolve(ResolveRequest{
			Target:  "custom-roles-navigation",
			Store:   store,
			PanePID: func(string) (int, error) { return 0, errors.New("can't find session") },
			DiscoverOpts: DiscoverOptions{
				Store: store,
				ListPanes: func() ([]tmux.PaneInfo, error) {
					return []tmux.PaneInfo{{Address: "mc-custom-role-navigation:0.0", PID: "999999"}}, nil
				},
				CapturePane:  func(string) (string, error) { return claudeIdleFrame, nil },
				SocketExists: func(string) bool { return true },
			},
		})
		var nf *NotFoundError
		if !errors.As(err, &nf) {
			t.Fatalf("expected *NotFoundError, got %T: %v", err, err)
		}
		if !strings.Contains(err.Error(), "Did you mean:") || !strings.Contains(err.Error(), "mc-custom-role-navigation:0.0") {
			t.Errorf("unexpected error message:\n%s", err.Error())
		}
	})

	t.Run("tmux unavailable reports tmux error instead of claiming not found", func(t *testing.T) {
		_, err := Resolve(ResolveRequest{
			Target:  "agy-setup:0.0",
			Store:   store,
			PanePID: func(string) (int, error) { return 0, errors.New("no server running") },
			DiscoverOpts: DiscoverOptions{
				Store:        store,
				ListPanes:    func() ([]tmux.PaneInfo, error) { return nil, errors.New("no server running") },
				SocketExists: func(string) bool { return true },
			},
		})
		if err == nil || !strings.Contains(err.Error(), "tmux unavailable") {
			t.Errorf("expected tmux unavailable error, got %v", err)
		}
	})
}
