package messenger

import (
	"fmt"
	"strings"

	"github.com/joshuajolley/agent-msg/internal/peer"
	"github.com/joshuajolley/agent-msg/internal/session"
)

// fromName identifies agent-msg to the recipient. The routing header already names the
// originating pane; this names the mechanism.
const fromName = "agent-msg"

// trySendPeer delivers over the target's peer socket, reporting whether it settled the
// send. A false return means fall through to the keystroke path.
func (sc *sendContext) trySendPeer() (bool, error) {
	sess, reason := sc.peerTarget()
	if reason != "" {
		if sc.opts.PeerSession != nil {
			return true, refusedf("target %s has no tmux pane (%s)", sc.opts.Target, reason)
		}
		if sc.opts.Transport == TransportPeer {
			return true, refusedf("peer transport unavailable: %s", reason)
		}
		logVerbose(sc.opts.Verbose, "peer transport unavailable (%s), using tmux", reason)
		return false, nil
	}

	sc.result.Transport = TransportPeer
	sc.result.SessionStatus = string(sess.Status)
	sc.formatMessage()
	if sc.opts.DryRun {
		return true, nil
	}

	// No target lock and no readiness wait. The flock guards a shared input buffer that
	// two senders would interleave in; a queued frame has no such buffer, and the queue
	// is what makes the target's state irrelevant.
	if err := peer.Send(sess.MessagingSocketPath, fromName, sc.result.MessageSent); err != nil {
		if sc.opts.PeerSession != nil || sc.opts.Transport == TransportPeer {
			return true, err
		}
		logVerbose(sc.opts.Verbose, "peer send failed (%v), using tmux", err)
		sc.result.Transport = ""
		return false, nil
	}

	logVerbose(sc.opts.Verbose, "queued via %s", sess.MessagingSocketPath)
	return true, nil
}

// peerTarget returns the session to deliver to, or the reason there isn't one.
func (sc *sendContext) peerTarget() (*session.Session, string) {
	if sc.opts.Transport == TransportTmux {
		return nil, "tmux transport requested"
	}
	// A slash command is intercepted by the TUI's input layer, not by the message
	// handler: over the socket "/compact" arrives as inert prose and silently does
	// nothing. Keystrokes are the only path that reaches the interception.
	if strings.HasPrefix(strings.TrimSpace(sc.opts.Message), "/") {
		return nil, "slash command"
	}
	sess := sc.opts.PeerSession
	if sess == nil {
		sess = sc.lookupSession()
	}
	if sess == nil {
		return nil, "no session registry entry"
	}
	if !sess.Peerable() {
		return nil, fmt.Sprintf("session speaks peer protocol %d", sess.PeerProtocol)
	}
	return sess, ""
}
