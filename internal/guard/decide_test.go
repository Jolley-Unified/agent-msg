package guard

import (
	"testing"
	"time"
)

// at is a wall-clock time on the day of the incident, 2026-07-28.
//
// The date is real rather than omitted: a bare "15:04:05" parses to year zero, which is
// *earlier* than Go's zero Time, so an absent handoff would compare as newer than the
// last ask and every suppression test would pass for the wrong reason.
func at(clock string) time.Time {
	t, err := time.Parse("2006-01-02 15:04:05", "2026-07-28 "+clock)
	if err != nil {
		panic(err)
	}
	return t
}

func base(in Inputs) Inputs {
	if in.Threshold == 0 {
		in.Threshold = 33
	}
	if in.Cooldown == 0 {
		in.Cooldown = 5 * time.Minute
	}
	if in.RequestTTL == 0 {
		in.RequestTTL = 15 * time.Minute
	}
	if in.ComplianceTTL == 0 {
		in.ComplianceTTL = time.Hour
	}
	return in
}

// The incident this end-state exists for. On 2026-07-28 session 1a113cbf was asked to
// hand off three times — 15:28:39 at 45%, 15:36:56 at 47%, 15:46:55 at 49% — all before
// any compaction happened. It had written the handoff and called self-compact twice; the
// context kept climbing because compaction had not landed yet. The old guard saw only a
// time-based cooldown, and 453 seconds cleared it.
//
// One ask is correct. The second and third are the defect.
func TestTheThreeFireSequenceBecomesOneAsk(t *testing.T) {
	// The agent complied: it wrote its handoff a minute after being asked.
	handoffWritten := at("15:29:40")

	first := Decide(base(Inputs{Now: at("15:28:39"), Pct: 45, SidecarAlive: true}))
	if !first.Fire {
		t.Fatalf("first crossing should ask: %+v", first)
	}

	second := Decide(base(Inputs{
		Now: at("15:36:56"), Pct: 47, SidecarAlive: true,
		LastFired: at("15:28:39"), HandoffWritten: handoffWritten,
	}))
	if second.Fire {
		t.Errorf("asked again at 15:36:56 while a compaction was already pending: %+v", second)
	}
	if second.Outcome != OutcomeCompacting {
		t.Errorf("outcome = %q, want %q", second.Outcome, OutcomeCompacting)
	}

	third := Decide(base(Inputs{
		Now: at("15:46:55"), Pct: 49, SidecarAlive: true,
		LastFired: at("15:28:39"), HandoffWritten: handoffWritten,
	}))
	if third.Fire {
		t.Errorf("asked a third time at 15:46:55: %+v", third)
	}
}

// The counterpart defect: the old guard disarmed a session that hit its fire ceiling
// while the percentage was still climbing — punishing the session that was complying.
// Nothing here counts asks, so a long compaction cannot exhaust anything.
func TestComplianceIsNeverPunished(t *testing.T) {
	fired := at("15:28:39")
	handoff := at("15:29:40")

	for _, clock := range []string{"15:36:56", "15:46:55", "15:52:00", "15:59:00"} {
		d := Decide(base(Inputs{
			Now: at(clock), Pct: 60, SidecarAlive: true,
			LastFired: fired, HandoffWritten: handoff,
			ComplianceTTL: 4 * time.Hour, // a genuinely long compaction
		}))
		if d.Fire {
			t.Errorf("at %s the guard asked again: %+v", clock, d)
		}
		if d.Outcome == "disarmed" {
			t.Errorf("at %s the guard disarmed itself: %+v", clock, d)
		}
	}
}

// A completed cycle clears the state, and the next threshold crossing is a fresh ask.
func TestFiresAgainAfterACompletedCycle(t *testing.T) {
	d := Decide(base(Inputs{Now: at("16:30:00"), Pct: 40, SidecarAlive: true}))
	if !d.Fire {
		t.Errorf("a cleared guard should ask on the next crossing: %+v", d)
	}
}

// Ignoring the request cannot wedge the guard forever.
func TestReAsksOnceTheRequestHasGoneStale(t *testing.T) {
	d := Decide(base(Inputs{
		Now: at("16:00:00"), Pct: 50, SidecarAlive: true,
		LastFired:  at("15:28:39"), // 31 minutes, no handoff ever written
		RequestTTL: 15 * time.Minute,
	}))
	if !d.Fire {
		t.Errorf("an abandoned request should be re-asked: %+v", d)
	}
}

func TestSuppressedWhileASendHoldsThePane(t *testing.T) {
	d := Decide(base(Inputs{Now: at("15:30:00"), Pct: 44, SidecarAlive: true, SendInFlight: true}))
	if d.Fire || d.Outcome != OutcomeSendInFlight {
		t.Errorf("got %+v, want suppression while a send owns the pane", d)
	}
}

func TestDoesNotFireOnAStaleSidecar(t *testing.T) {
	d := Decide(base(Inputs{Now: at("15:30:00"), Pct: 44, SidecarAlive: false}))
	if d.Fire || d.Outcome != OutcomeStaleSidecar {
		t.Errorf("got %+v, want a refusal to fire on a dead process's number", d)
	}
}

func TestBelowThresholdIsRecordedNotSilent(t *testing.T) {
	d := Decide(base(Inputs{Now: at("15:30:00"), Pct: 12, SidecarAlive: true}))
	if d.Fire {
		t.Fatalf("fired below the threshold: %+v", d)
	}
	if d.Outcome != OutcomeBelowThreshold || d.Reason == "" {
		t.Errorf("got %+v, want a named outcome with a reason", d)
	}
}

// The cooldown still applies between two genuinely separate cycles.
func TestCooldownFloorBetweenCycles(t *testing.T) {
	d := Decide(base(Inputs{
		Now: at("15:30:00"), Pct: 44, SidecarAlive: true,
		LastFired:  at("15:28:39"),
		RequestTTL: 30 * time.Second, // request already stale, so the floor decides
		Cooldown:   5 * time.Minute,
	}))
	if d.Fire || d.Outcome != OutcomeCooldown {
		t.Errorf("got %+v, want the cooldown floor to hold", d)
	}
}

// Every path out is named and explained — the log is the product here, so an unnamed
// outcome or a missing reason is a defect in the thing being built.
func TestEveryDecisionIsNamedAndExplained(t *testing.T) {
	cases := []Inputs{
		{Pct: 12, SidecarAlive: true},
		{Pct: 44, SidecarAlive: false},
		{Pct: 44, SidecarAlive: true, SendInFlight: true},
		{Pct: 44, SidecarAlive: true, LastFired: at("15:28:39"), Now: at("15:30:00")},
		{Pct: 44, SidecarAlive: true, LastFired: at("15:28:39"), Now: at("15:30:00"),
			HandoffWritten: at("15:29:00")},
		{Pct: 44, SidecarAlive: true},
	}
	for i, in := range cases {
		if in.Now.IsZero() {
			in.Now = at("15:30:00")
		}
		d := Decide(base(in))
		if d.Outcome == "" || d.Reason == "" {
			t.Errorf("case %d produced an unnamed decision: %+v", i, d)
		}
	}
}

// The window this branch owns — past the cooldown, inside the request TTL, no handoff —
// had no test, so the branch could be deleted and the suite stayed green while the guard
// asked a second time ten minutes in. That is the incident family this package exists for.
func TestAnUnansweredRequestSuppressesPastTheCooldown(t *testing.T) {
	d := Decide(base(Inputs{
		Now: at("15:38:39"), Pct: 47, SidecarAlive: true,
		LastFired: at("15:28:39"), // 10m: past the 5m cooldown, inside the 15m TTL
	}))
	if d.Fire {
		t.Fatalf("re-asked 10 minutes in with no handoff written: %+v", d)
	}
	if d.Outcome != OutcomeOutstanding {
		t.Errorf("outcome = %q, want %q", d.Outcome, OutcomeOutstanding)
	}
}

// "Both are bounded, because a cycle that never completes must not wedge the guard
// permanently" — the compliance bound had no test, so dropping it left the suite green
// while a session that wrote a handoff and never compacted was suppressed forever.
func TestReAsksWhenTheComplianceWindowExpires(t *testing.T) {
	d := Decide(base(Inputs{
		Now: at("17:00:00"), Pct: 55, SidecarAlive: true,
		LastFired: at("15:28:39"), HandoffWritten: at("15:29:40"), // 91m against a 1h TTL
	}))
	if !d.Fire {
		t.Fatalf("a compaction that never happened wedged the guard: %+v", d)
	}
}

// The boundary itself: `<` versus `<=` is a one-character mutation that silently stops the
// guard firing at exactly the configured threshold.
func TestFiresAtExactlyTheThreshold(t *testing.T) {
	if d := Decide(base(Inputs{Now: at("15:30:00"), Pct: 33, SidecarAlive: true})); !d.Fire {
		t.Errorf("did not fire at exactly the threshold: %+v", d)
	}
	if d := Decide(base(Inputs{Now: at("15:30:00"), Pct: 32, SidecarAlive: true})); d.Fire {
		t.Errorf("fired one below the threshold: %+v", d)
	}
}
