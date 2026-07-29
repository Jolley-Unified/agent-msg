// Package guard decides whether a session should be asked to hand off and compact.
//
// The decision used to be three regex-validated integers in a shell script, and it got
// the question wrong. It counted how many times it had asked, and disarmed a session that
// reached the limit — which punishes the session that is *complying*, because writing a
// handoff and compacting takes several turns and the context keeps climbing while it
// happens. Session 1a113cbf was asked three times in eighteen minutes while it was busy
// doing exactly what it had been told to do, and a fourth crossing would have disarmed
// its guard permanently.
//
// The question is not "how many times have I asked" but "is there already a request
// outstanding". That is answerable from state that exists: whether a send is in flight to
// the pane, when the last ask happened, and whether the handoff has been written since.
package guard

import "time"

// Outcomes. Every evaluation produces exactly one, and every one of them is recorded —
// including the boring ones, because "the guard never fired" and "the guard never ran"
// used to look identical from outside.
const (
	OutcomeFired          = "fired"
	OutcomeBelowThreshold = "below-threshold"
	OutcomeStaleSidecar   = "stale-sidecar"
	OutcomeSendInFlight   = "suppressed-send-in-flight"
	OutcomeOutstanding    = "suppressed-request-outstanding"
	OutcomeCompacting     = "suppressed-compaction-pending"
	OutcomeCooldown       = "suppressed-cooldown"

	// Recorded by the command rather than by Decide, but members of the same set: the
	// log is meant to be aggregated by a one-liner, and that only works if every value
	// it can hold is declared in one place.
	OutcomeNoSidecar = "no-sidecar"
	OutcomeDryRun    = "fired-dry-run"
)

// Inputs is everything the decision depends on, gathered by the caller.
//
// A plain struct of facts rather than a live object, so the state machine can be tested
// against a real incident timeline without a filesystem, a tmux server, or a clock.
type Inputs struct {
	Now       time.Time
	Pct       int
	Threshold int

	// SidecarAlive reports whether the percentage came from a process that is still
	// running as this session. A dead sidecar's number describes a session that stopped
	// moving, and firing on it is firing on fiction.
	SidecarAlive bool

	// SendInFlight reports whether a send already owns this pane. The lock is taken
	// before the readiness wait, so it is held for the whole life of a queued send —
	// which makes it a precise "someone is already asking" signal.
	SendInFlight bool

	// LastFired is when this session was last asked; zero if never, or if a completed
	// compaction cleared the state.
	LastFired time.Time

	// HandoffWritten is the handoff document's mtime; zero when there is none. Newer
	// than LastFired means the agent did as it was told and a compaction is coming.
	HandoffWritten time.Time

	Cooldown time.Duration

	// RequestTTL bounds how long an *unanswered* ask suppresses the next one. A session
	// can simply not comply, and without a bound the guard would wait forever for a
	// cycle that is never going to start.
	RequestTTL time.Duration

	// ComplianceTTL bounds the same thing once the handoff exists, and is much longer on
	// purpose. A written handoff is positive evidence that the agent is doing as it was
	// told, and the rest of the cycle — self-compact, the queue behind the current turn,
	// the compaction itself — took twenty minutes in the incident this was built from.
	// Re-asking during that window is what produced the incident.
	ComplianceTTL time.Duration
}

// Decision is the outcome plus why, because a log line that says only "suppressed" sends
// the next person back to the source.
type Decision struct {
	Fire    bool
	Outcome string
	Reason  string
}

// Decide runs the state machine.
func Decide(in Inputs) Decision {
	if in.Pct < in.Threshold {
		return Decision{Outcome: OutcomeBelowThreshold,
			Reason: "context below the handoff threshold"}
	}
	if !in.SidecarAlive {
		return Decision{Outcome: OutcomeStaleSidecar,
			Reason: "the only sidecar for this session belongs to a process that is gone"}
	}
	if in.SendInFlight {
		return Decision{Outcome: OutcomeSendInFlight,
			Reason: "a send already holds this pane; a second would queue behind it"}
	}

	if !in.LastFired.IsZero() {
		waited := in.Now.Sub(in.LastFired)

		// Complying and ignoring look the same to a clock, so they are not judged by
		// one: the handoff appearing is the difference, and it buys a much longer wait.
		// Both are bounded, because a cycle that never completes must not wedge the
		// guard permanently.
		complying := !in.HandoffWritten.IsZero() && in.HandoffWritten.After(in.LastFired)

		switch {
		case complying && waited < in.ComplianceTTL:
			return Decision{Outcome: OutcomeCompacting,
				Reason: "handoff written; waiting for the compaction it was written for"}
		case !complying && waited < in.RequestTTL:
			return Decision{Outcome: OutcomeOutstanding,
				Reason: "already asked; no handoff written yet"}
		case waited < in.Cooldown:
			// A floor under the re-ask rate once the request lifecycle has lapsed: two
			// crossings in quick succession are still two asks.
			return Decision{Outcome: OutcomeCooldown, Reason: "within the cooldown window"}
		}
	}

	return Decision{Fire: true, Outcome: OutcomeFired,
		Reason: "context at or above the handoff threshold"}
}
