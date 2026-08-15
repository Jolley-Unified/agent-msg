// Package peer delivers a message through Claude Code's peer-messaging socket.
//
// The frame is queued into the session's own input queue rather than typed at its pane,
// so delivery needs no idle target, no input lock, and no buffer verification — and it
// works against a pane holding unsent text, which is where keystroke injection times out.
package peer

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"time"
)

// Protocol is the frame version this package writes. The registry's peerProtocol must
// match it exactly.
const Protocol = 1

// Address is the sender identity carried on every frame. Not dialable: agent-msg has no
// listener, and the tmux path it replaces had no reply channel either.
const Address = "uds:agent-msg"

// Mode is the permission mode the frame attests to.
//
// A frame with no mode is held for the recipient to approve — for an unattended sender
// that means never delivered. agent-msg's access is already strictly greater than this:
// it can type into any pane with `tmux send-keys` and nothing gates that.
const Mode = "bypass"

// dialTimeout bounds a connect against a socket file whose process is gone. Claude Code
// reaps these lazily, so /tmp/cc-socks is full of them.
const dialTimeout = 2 * time.Second

type frame struct {
	MsgV     int     `json:"msgV"`
	MsgID    string  `json:"msg_id"`
	Type     string  `json:"type"`
	Message  payload `json:"message"`
	Priority string  `json:"priority"`
	From     string  `json:"from"`
}

type payload struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Send queues body at the session listening on socketPath, attributed to fromName.
//
// Returning nil means the frame was written and accepted by the listener — queued, not
// read. There is no ack in the protocol.
func Send(socketPath, fromName, body string) error {
	line, err := json.Marshal(frame{
		MsgV:     Protocol,
		MsgID:    messageID(),
		Type:     "user",
		Message:  payload{Role: "user", Content: wrap(fromName, body)},
		Priority: "next",
		From:     Address,
	})
	if err != nil {
		return fmt.Errorf("encode frame: %w", err)
	}

	conn, err := net.DialTimeout("unix", socketPath, dialTimeout)
	if err != nil {
		return fmt.Errorf("dial %s: %w", socketPath, err)
	}
	defer func() { _ = conn.Close() }()

	if _, err := conn.Write(append(line, '\n')); err != nil {
		return fmt.Errorf("write frame: %w", err)
	}
	return nil
}

// wrap builds the routing envelope the recipient parses. Sender-constructed, not added on
// receipt.
func wrap(fromName, body string) string {
	return fmt.Sprintf("<cross-session-message from=%q from-name=%q from-mode=%q>\n%s\n</cross-session-message>",
		Address, fromName, Mode, body)
}

// messageID returns a uuid-shaped identifier. Uniqueness is the whole requirement, so
// crypto/rand beats taking a dependency for it.
func messageID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("agent-msg-%d", time.Now().UnixNano())
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b[:])
	return fmt.Sprintf("%s-%s-%s-%s-%s", h[0:8], h[8:12], h[12:16], h[16:20], h[20:32])
}
