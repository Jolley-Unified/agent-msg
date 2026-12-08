package format

import "testing"

func TestFormatMessage(t *testing.T) {
	tests := []struct {
		name    string
		source  string
		target  string
		body    string
		respond bool
		want    string
	}{
		{
			name:    "basic message no respond",
			source:  "alice",
			target:  "bob",
			body:    "hello there",
			respond: false,
			want:    "[alice -> bob] hello there",
		},
		{
			name:    "respond flag appends instructions",
			source:  "alice",
			target:  "bob",
			body:    "hello there",
			respond: true,
			want:    "[alice -> bob] hello there\n\n(alice has requested a response. Respond with: `agent-msg -t alice <your response>`)",
		},
		{
			name:    "empty body no respond",
			source:  "alice",
			target:  "bob",
			body:    "",
			respond: false,
			want:    "[alice -> bob] ",
		},
		{
			name:    "empty body with respond",
			source:  "alice",
			target:  "bob",
			body:    "",
			respond: true,
			want:    "[alice -> bob] \n\n(alice has requested a response. Respond with: `agent-msg -t alice <your response>`)",
		},
		{
			name:    "special characters in body",
			source:  "alice",
			target:  "bob",
			body:    "hello & <world> \"quoted\" 'single' `backtick`",
			respond: false,
			want:    "[alice -> bob] hello & <world> \"quoted\" 'single' `backtick`",
		},
		{
			name:    "special characters in body with respond",
			source:  "alice",
			target:  "bob",
			body:    "check: foo=bar&baz=qux",
			respond: true,
			want:    "[alice -> bob] check: foo=bar&baz=qux\n\n(alice has requested a response. Respond with: `agent-msg -t alice <your response>`)",
		},
		{
			name:    "source with hyphens",
			source:  "agent-one",
			target:  "agent-two",
			body:    "ping",
			respond: true,
			want:    "[agent-one -> agent-two] ping\n\n(agent-one has requested a response. Respond with: `agent-msg -t agent-one <your response>`)",
		},
		{
			name:    "multiline body",
			source:  "alice",
			target:  "bob",
			body:    "line one\nline two",
			respond: false,
			want:    "[alice -> bob] line one\nline two",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := FormatMessage(tc.source, tc.target, tc.body, tc.respond)
			if got != tc.want {
				t.Errorf("FormatMessage(%q, %q, %q, %v)\ngot:  %q\nwant: %q",
					tc.source, tc.target, tc.body, tc.respond, got, tc.want)
			}
		})
	}
}

func TestFormatHeader(t *testing.T) {
	tests := []struct {
		source string
		target string
		want   string
	}{
		{"alice", "bob", "[alice -> bob]"},
		{"a", "b", "[a -> b]"},
		{"agent-one", "agent-two", "[agent-one -> agent-two]"},
	}

	for _, tc := range tests {
		got := formatHeader(tc.source, tc.target)
		if got != tc.want {
			t.Errorf("formatHeader(%q, %q) = %q, want %q", tc.source, tc.target, got, tc.want)
		}
	}
}

func TestRespondBlock(t *testing.T) {
	tests := []struct {
		source string
		want   string
	}{
		{
			source: "alice",
			want:   "\n\n(alice has requested a response. Respond with: `agent-msg -t alice <your response>`)",
		},
		{
			source: "agent-one",
			want:   "\n\n(agent-one has requested a response. Respond with: `agent-msg -t agent-one <your response>`)",
		},
		{
			source: "VR Panes",
			want:   "\n\n(VR Panes has requested a response. Respond with: `agent-msg -t \"VR Panes\" <your response>`)",
		},
	}

	for _, tc := range tests {
		got := respondBlock(tc.source)
		if got != tc.want {
			t.Errorf("respondBlock(%q) = %q, want %q", tc.source, got, tc.want)
		}
	}
}
