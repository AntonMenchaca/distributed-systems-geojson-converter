// Package scale is the autoscaler's control loop (step 7.2): every tick it reads one signal
// per worker pool, turns it into a desired task count, applies clamp, hysteresis and
// cooldown, sets the pool's ECS service to that count and writes the decision to
// scaling.csv. Everything outside the process (ECS, SQS, DynamoDB, CloudWatch, the clock)
// sits behind an interface, so the rules are tested with fakes.
package scale

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Mode is the SCALER knob (knobs.md).
type Mode string

const (
	ModeFixed       Mode = "fixed"        // no scaling: the autoscaler is not deployed, or idles
	ModeCPU         Mode = "cpu"          // Container Insights CPU % of reserved
	ModeMemory      Mode = "memory"       // Container Insights memory % of reserved
	ModeBacklogMsgs Mode = "backlog-msgs" // (visible + in-flight messages) / running tasks
	ModeBacklogWork Mode = "backlog-work" // queued est_work_s / (running tasks x drain time)
	ModeNative      Mode = "native"       // ECS target tracking, set up by Terraform; the autoscaler idles
)

// ParseMode validates SCALER. Unknown values are a startup error (knobs.md).
func ParseMode(v string) (Mode, error) {
	switch m := Mode(v); m {
	case ModeFixed, ModeCPU, ModeMemory, ModeBacklogMsgs, ModeBacklogWork, ModeNative:
		return m, nil
	}
	return "", fmt.Errorf("SCALER=%q: want fixed, cpu, memory, backlog-msgs, backlog-work or native", v)
}

// Active reports whether this process scales anything in mode m. fixed never scales and
// native is ECS's own target tracking, so the autoscaler only scales the other four.
func (m Mode) Active() bool { return m != ModeFixed && m != ModeNative }

// DefaultTarget is SCALER_TARGET when it is not set: the per-task value the signal is
// steered to. cpu and memory are percent of the task's reservation; backlog-msgs is
// messages per task (WORKER_CONCURRENCY's baseline is 4 slots); backlog-work is a
// fraction of the drain time (1 = every task's share of the queued work takes exactly
// SCALER_DRAIN_S).
func DefaultTarget(m Mode) float64 {
	switch m {
	case ModeCPU:
		return 60
	case ModeMemory:
		return 70
	case ModeBacklogMsgs:
		return 4
	default:
		return 1
	}
}

// Cooldown is the SCALER_COOLDOWN knob: none, or out=<s>,in=<s>,band=<fraction>.
type Cooldown struct {
	Out  time.Duration // after a scale-out, no further scale-out for this long
	In   time.Duration // after any change, no scale-in for this long
	Band float64       // hold while the signal is within ±Band of the target (0 = no band)
}

// ParseCooldown validates SCALER_COOLDOWN. "none" is the zero Cooldown.
func ParseCooldown(v string) (Cooldown, error) {
	if v == "none" {
		return Cooldown{}, nil
	}
	bad := fmt.Errorf("SCALER_COOLDOWN=%q: want none or out=<s>,in=<s>,band=<fraction>", v)
	parts := strings.Split(v, ",")
	if len(parts) != 3 {
		return Cooldown{}, bad
	}
	var c Cooldown
	for i, key := range []string{"out", "in", "band"} {
		k, val, ok := strings.Cut(parts[i], "=")
		if !ok || k != key {
			return Cooldown{}, bad
		}
		f, err := strconv.ParseFloat(val, 64)
		if err != nil || f < 0 {
			return Cooldown{}, bad
		}
		switch key {
		case "out":
			c.Out = time.Duration(f * float64(time.Second))
		case "in":
			c.In = time.Duration(f * float64(time.Second))
		case "band":
			if f >= 1 {
				return Cooldown{}, fmt.Errorf("SCALER_COOLDOWN=%q: band is a fraction below 1", v)
			}
			c.Band = f
		}
	}
	return c, nil
}

// Pool is one worker pool: the ECS service that runs it and the queues it reads. Queue
// names are also the jobstore counter names (jobs, jobs-small, jobs-large), since the API
// adds a job's est_work_s to the counter of the queue it routed the job to.
type Pool struct {
	Name    string   // worker, worker-small, worker-large (Terraform's pool key)
	Service string   // ECS service name, e.g. gc-anton-worker-small
	Queues  []string // jobs; jobs-small+jobs-large for a shared by-size pool
}

// ParsePools reads SCALER_POOLS: comma-separated name:service:queue[+queue...], e.g.
// "worker-small:gc-anton-worker-small:jobs-small,worker-large:gc-anton-worker-large:jobs-large".
// Terraform builds it from POOL_LAYOUT and QUEUE_LAYOUT (wiring, not a knob).
func ParsePools(v string) ([]Pool, error) {
	var pools []Pool
	seen := map[string]bool{}
	for _, spec := range strings.Split(v, ",") {
		spec = strings.TrimSpace(spec)
		if spec == "" {
			continue
		}
		f := strings.Split(spec, ":")
		if len(f) != 3 || f[0] == "" || f[1] == "" || f[2] == "" {
			return nil, fmt.Errorf("SCALER_POOLS entry %q: want name:service:queue[+queue]", spec)
		}
		if seen[f[0]] {
			return nil, fmt.Errorf("SCALER_POOLS: pool %q listed twice", f[0])
		}
		seen[f[0]] = true
		p := Pool{Name: f[0], Service: f[1]}
		for _, q := range strings.Split(f[2], "+") {
			if q == "" {
				return nil, fmt.Errorf("SCALER_POOLS entry %q: empty queue name", spec)
			}
			p.Queues = append(p.Queues, q)
		}
		pools = append(pools, p)
	}
	if len(pools) == 0 {
		return nil, fmt.Errorf("SCALER_POOLS is empty: want name:service:queue[+queue],...")
	}
	return pools, nil
}

// Limits bound and steer the desired count. Shared by every pool.
type Limits struct {
	Min    int     // SCALER_MIN, >= 1: a pool never scales to zero
	Max    int     // SCALER_MAX, >= Min
	Target float64 // SCALER_TARGET, > 0
}

func (l Limits) Validate() error {
	if l.Min < 1 {
		return fmt.Errorf("SCALER_MIN=%d: want >= 1", l.Min)
	}
	if l.Max < l.Min {
		return fmt.Errorf("SCALER_MAX=%d: want >= SCALER_MIN (%d)", l.Max, l.Min)
	}
	if !(l.Target > 0) {
		return fmt.Errorf("SCALER_TARGET=%v: want > 0", l.Target)
	}
	return nil
}
