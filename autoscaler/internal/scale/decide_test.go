package scale

import (
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)

func TestDecide(t *testing.T) {
	lim := Limits{Min: 1, Max: 12, Target: 4}
	cd := Cooldown{Out: 60 * time.Second, In: 180 * time.Second, Band: 0.1}
	cases := []struct {
		name                  string
		in                    Input
		lim                   Limits
		cd                    Cooldown
		raw, clamped, desired int
		action, reason        string
	}{
		// 1. raw = ceil(n x value / target)
		{name: "ceil rounds up", in: Input{Current: 2, Running: 2, Value: 9.0 / 2}, lim: lim,
			raw: 3, clamped: 3, desired: 3, action: ActionOut},
		{name: "exact multiple is not rounded up by float noise", in: Input{Current: 3, Running: 3, Value: 0.1}, lim: Limits{Min: 1, Max: 12, Target: 0.1},
			raw: 3, clamped: 3, desired: 3, action: ActionNone, reason: "at desired"},
		{name: "zero running counts as one task", in: Input{Current: 1, Running: 0, Value: 10}, lim: lim,
			raw: 3, clamped: 3, desired: 3, action: ActionOut},
		{name: "empty backlog scales in to min", in: Input{Current: 5, Running: 5, Value: 0}, lim: lim,
			raw: 0, clamped: 1, desired: 1, action: ActionIn},
		// 2. clamp
		{name: "raw above max is clamped", in: Input{Current: 4, Running: 4, Value: 100}, lim: lim,
			raw: 100, clamped: 12, desired: 12, action: ActionOut},
		{name: "service at zero is raised to min even with no load", in: Input{Current: 0, Running: 0, Value: 0}, lim: lim,
			raw: 0, clamped: 1, desired: 1, action: ActionOut, reason: "below min"},
		{name: "service at zero with a backlog goes straight to the clamped count", in: Input{Current: 0, Running: 0, Value: 20}, lim: lim,
			raw: 5, clamped: 5, desired: 5, action: ActionOut, reason: "below min"},
		{name: "over max is corrected despite cooldown", in: Input{Now: t0, Current: 20, Running: 20, Value: 4, LastChange: t0}, lim: lim, cd: cd,
			raw: 20, clamped: 12, desired: 12, action: ActionIn, reason: "above max"},
		// 3. hysteresis band
		{name: "inside band holds a scale-out", in: Input{Current: 4, Running: 4, Value: 4.3}, lim: lim, cd: cd,
			raw: 5, clamped: 5, desired: 4, action: ActionHold, reason: "within band"},
		{name: "inside band holds a scale-in", in: Input{Current: 12, Running: 12, Value: 3.65}, lim: lim, cd: cd,
			raw: 11, clamped: 11, desired: 12, action: ActionHold, reason: "within band"},
		{name: "band edge holds", in: Input{Current: 12, Running: 12, Value: 3.6}, lim: lim, cd: cd,
			raw: 11, clamped: 11, desired: 12, action: ActionHold, reason: "within band"},
		{name: "just outside band scales in", in: Input{Current: 12, Running: 12, Value: 3.5}, lim: lim, cd: cd,
			raw: 11, clamped: 11, desired: 11, action: ActionIn},
		{name: "outside band scales", in: Input{Current: 4, Running: 4, Value: 4.5}, lim: lim, cd: cd,
			raw: 5, clamped: 5, desired: 5, action: ActionOut},
		{name: "no band without cooldown setting", in: Input{Current: 4, Running: 4, Value: 4.3}, lim: lim,
			raw: 5, clamped: 5, desired: 5, action: ActionOut},
		// 4. converging
		{name: "no scale-in while tasks are starting", in: Input{Current: 6, Running: 2, Value: 1}, lim: lim,
			raw: 1, clamped: 1, desired: 6, action: ActionHold, reason: "converging"},
		{name: "scale-out while tasks are starting", in: Input{Current: 6, Running: 2, Value: 20}, lim: lim,
			raw: 10, clamped: 10, desired: 10, action: ActionOut},
		// 5. cooldown
		{name: "out cooldown holds a second scale-out", in: Input{Now: t0.Add(30 * time.Second), Current: 4, Running: 4, Value: 8, LastOut: t0, LastChange: t0}, lim: lim, cd: cd,
			raw: 8, clamped: 8, desired: 4, action: ActionHold, reason: "out cooldown"},
		{name: "out cooldown expires", in: Input{Now: t0.Add(60 * time.Second), Current: 4, Running: 4, Value: 8, LastOut: t0, LastChange: t0}, lim: lim, cd: cd,
			raw: 8, clamped: 8, desired: 8, action: ActionOut},
		{name: "in cooldown holds a scale-in after a scale-out", in: Input{Now: t0.Add(100 * time.Second), Current: 8, Running: 8, Value: 1, LastOut: t0, LastChange: t0}, lim: lim, cd: cd,
			raw: 2, clamped: 2, desired: 8, action: ActionHold, reason: "in cooldown"},
		{name: "in cooldown expires", in: Input{Now: t0.Add(180 * time.Second), Current: 8, Running: 8, Value: 1, LastOut: t0, LastChange: t0}, lim: lim, cd: cd,
			raw: 2, clamped: 2, desired: 2, action: ActionIn},
		{name: "in cooldown does not hold a scale-out", in: Input{Now: t0.Add(100 * time.Second), Current: 2, Running: 2, Value: 8, LastOut: t0.Add(-time.Hour), LastChange: t0}, lim: lim, cd: cd,
			raw: 4, clamped: 4, desired: 4, action: ActionOut},
		{name: "never scaled: no cooldown", in: Input{Now: t0, Current: 2, Running: 2, Value: 8}, lim: lim, cd: cd,
			raw: 4, clamped: 4, desired: 4, action: ActionOut},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := Decide(c.in, c.lim, c.cd)
			if d.Raw != c.raw || d.Clamped != c.clamped || d.Desired != c.desired || d.Action != c.action {
				t.Fatalf("got raw %d clamped %d desired %d %s (%s), want %d %d %d %s",
					d.Raw, d.Clamped, d.Desired, d.Action, d.Reason, c.raw, c.clamped, c.desired, c.action)
			}
			if !strings.Contains(d.Reason, c.reason) {
				t.Fatalf("reason %q, want it to contain %q", d.Reason, c.reason)
			}
		})
	}
}

func TestParseCooldown(t *testing.T) {
	c, err := ParseCooldown("out=60,in=180,band=0.15")
	if err != nil || c.Out != time.Minute || c.In != 3*time.Minute || c.Band != 0.15 {
		t.Fatalf("got %+v, %v", c, err)
	}
	if c, err := ParseCooldown("none"); err != nil || c != (Cooldown{}) {
		t.Fatalf("none: %+v, %v", c, err)
	}
	for _, bad := range []string{"", "out=60", "in=1,out=1,band=0", "out=60,in=180,band=1", "out=-1,in=1,band=0", "out=x,in=1,band=0"} {
		if _, err := ParseCooldown(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestParseMode(t *testing.T) {
	for _, m := range []string{"fixed", "cpu", "memory", "backlog-msgs", "backlog-work", "native"} {
		if _, err := ParseMode(m); err != nil {
			t.Errorf("%s: %v", m, err)
		}
	}
	if _, err := ParseMode("backlog"); err == nil {
		t.Error("unknown mode accepted")
	}
	if ModeFixed.Active() || ModeNative.Active() || !ModeBacklogWork.Active() {
		t.Error("Active: only cpu, memory and the backlog modes scale")
	}
}

func TestParsePools(t *testing.T) {
	p, err := ParsePools("worker-small:gc-anton-worker-small:jobs-small, worker:gc-anton-worker:jobs-small+jobs-large")
	if err != nil {
		t.Fatal(err)
	}
	if len(p) != 2 || p[0].Service != "gc-anton-worker-small" || len(p[1].Queues) != 2 || p[1].Queues[1] != "jobs-large" {
		t.Fatalf("%+v", p)
	}
	for _, bad := range []string{"", "worker:svc", "worker::jobs", "a:s:q,a:s:q", "a:s:q+"} {
		if _, err := ParsePools(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestLimitsValidate(t *testing.T) {
	if err := (Limits{Min: 1, Max: 12, Target: 1}).Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Limits{{Min: 0, Max: 1, Target: 1}, {Min: 3, Max: 2, Target: 1}, {Min: 1, Max: 1, Target: 0}} {
		if bad.Validate() == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}
