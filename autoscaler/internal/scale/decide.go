package scale

import (
	"fmt"
	"math"
	"time"
)

// Actions recorded in scaling.csv.
const (
	ActionOut   = "out"   // desired count raised
	ActionIn    = "in"    // desired count lowered
	ActionNone  = "none"  // the rules already give the current count
	ActionHold  = "hold"  // a change was due but a rule (band, cooldown, converging) held it, or no signal
	ActionError = "error" // ECS refused the read or the update
)

// Input is everything one pool's decision needs, read during one tick.
type Input struct {
	Now     time.Time
	Current int     // the service's desired count before this tick
	Running int     // tasks running now
	Value   float64 // the signal, per task (see Signal)
	// LastOut and LastChange are when this pool last scaled out, and last changed at all.
	// Zero: never, so no cooldown applies.
	LastOut, LastChange time.Time
}

// Decision is one scaling.csv row's numbers.
type Decision struct {
	Raw     int    // ceil(max(running,1) x value / target)
	Clamped int    // Raw within [Min, Max]
	Desired int    // after hysteresis, converging and cooldown: what the service is set to
	Action  string // out, in, none or hold
	Reason  string
}

// eps keeps float noise out of the ceiling: 12 msgs / 3 tasks x 3 / 4 is 3.0000000000000004.
const eps = 1e-9

// Decide applies the scaling rules, in this order:
//  1. raw = ceil(n x value / target), n = max(running, 1). Signals are per-task averages, so
//     n x value is the pool's total load; with no task running n is 1 (no divide by zero),
//     and a pool at 0 with a backlog still gets at least Min.
//  2. clamp to [Min, Max]. A count outside the limits is always corrected, whatever the
//     signal; the rules below only hold changes inside the limits.
//  3. hysteresis: hold while value is within ±band of the target.
//  4. converging: no scale-in while fewer tasks run than are desired (they are still
//     starting, so the per-task signal undercounts the capacity already asked for).
//  5. cooldown: no scale-out within Out of the last scale-out; no scale-in within In of the
//     last change.
func Decide(in Input, lim Limits, cd Cooldown) Decision {
	n := max(in.Running, 1)
	raw := int(math.Ceil(float64(n)*in.Value/lim.Target - eps))
	raw = max(raw, 0)
	d := Decision{Raw: raw, Clamped: min(max(raw, lim.Min), lim.Max)}
	d.Desired = d.Clamped

	switch {
	case in.Current < lim.Min:
		return d.with(d.Clamped, ActionOut, fmt.Sprintf("current %d below min %d", in.Current, lim.Min))
	case in.Current > lim.Max:
		return d.with(d.Clamped, ActionIn, fmt.Sprintf("current %d above max %d", in.Current, lim.Max))
	case d.Clamped == in.Current:
		return d.with(in.Current, ActionNone, "at desired")
	}

	out := d.Clamped > in.Current
	if cd.Band > 0 && math.Abs(in.Value/lim.Target-1) <= cd.Band {
		return d.with(in.Current, ActionHold, fmt.Sprintf("within band: value/target %.3f inside 1±%g", in.Value/lim.Target, cd.Band))
	}
	if !out && in.Running < in.Current {
		return d.with(in.Current, ActionHold, fmt.Sprintf("converging: %d of %d running, no scale-in", in.Running, in.Current))
	}
	if out && cd.Out > 0 && !in.LastOut.IsZero() && in.Now.Sub(in.LastOut) < cd.Out {
		return d.with(in.Current, ActionHold, fmt.Sprintf("out cooldown: %s since last scale-out, need %s", secs(in.Now.Sub(in.LastOut)), secs(cd.Out)))
	}
	if !out && cd.In > 0 && !in.LastChange.IsZero() && in.Now.Sub(in.LastChange) < cd.In {
		return d.with(in.Current, ActionHold, fmt.Sprintf("in cooldown: %s since last change, need %s", secs(in.Now.Sub(in.LastChange)), secs(cd.In)))
	}
	if out {
		return d.with(d.Clamped, ActionOut, fmt.Sprintf("raw %d", raw))
	}
	return d.with(d.Clamped, ActionIn, fmt.Sprintf("raw %d", raw))
}

func (d Decision) with(desired int, action, reason string) Decision {
	d.Desired, d.Action, d.Reason = desired, action, reason
	return d
}

// secs keeps a tenth of a second, so a hold at 59.997 s does not read "60s, need 60s".
func secs(d time.Duration) string { return fmt.Sprintf("%.1fs", d.Seconds()) }
