package scale

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"time"
)

// Services reads and sets an ECS service's desired count (ecs:DescribeServices and
// ecs:UpdateService; ECS_MODE=log fakes both locally).
type Services interface {
	Describe(ctx context.Context, service string) (desired, running int, err error)
	SetDesired(ctx context.Context, service string, n int) error
}

// Recorder takes one scaling.csv row per pool per tick; Flush runs once after every tick.
type Recorder interface {
	Record(r Row) error
	Flush(ctx context.Context) error
}

// Row is one scaling.csv line. Numbers that were not computed (no signal, ECS read failed)
// are empty cells.
type Row struct {
	TS                    time.Time
	Pool, Service, Signal string
	Value, Target         *float64
	Current, Running      *int
	Raw, Clamped, Desired *int
	Action, Reason        string
}

// Columns is scaling.csv's header (docs/results-layout.md).
var Columns = []string{"ts", "pool", "service", "signal", "value", "target", "current", "running",
	"desired_raw", "desired_clamped", "desired", "action", "reason"}

// Cells renders r in Columns order.
func (r Row) Cells() []string {
	f := func(p *float64) string {
		if p == nil {
			return ""
		}
		return strconv.FormatFloat(*p, 'f', -1, 64)
	}
	i := func(p *int) string {
		if p == nil {
			return ""
		}
		return strconv.Itoa(*p)
	}
	return []string{r.TS.UTC().Format("2006-01-02T15:04:05.000Z"), r.Pool, r.Service, r.Signal,
		f(r.Value), f(r.Target), i(r.Current), i(r.Running), i(r.Raw), i(r.Clamped), i(r.Desired),
		r.Action, r.Reason}
}

type poolState struct{ lastOut, lastChange time.Time }

// Controller is the loop: one decision per pool per tick.
type Controller struct {
	Mode     Mode
	Signal   Signal // nil when !Mode.Active()
	Services Services
	Pools    []Pool
	Limits   Limits
	Cooldown Cooldown
	Rec      Recorder
	Now      func() time.Time
	Logger   *slog.Logger

	state map[string]*poolState
}

// Run ticks now and then every interval until ctx ends. fixed and native are no-ops: it
// logs why and returns at once.
func (c *Controller) Run(ctx context.Context, interval time.Duration) error {
	if !c.Mode.Active() {
		c.Logger.Info("nothing to scale", "scaler", string(c.Mode),
			"why", map[Mode]string{ModeFixed: "fixed task counts", ModeNative: "ECS target tracking (Terraform) scales the workers"}[c.Mode])
		return nil
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		c.Tick(ctx)
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

// Tick decides and applies one step for every pool, then flushes the recorder.
func (c *Controller) Tick(ctx context.Context) {
	if c.state == nil {
		c.state = map[string]*poolState{}
	}
	for _, p := range c.Pools {
		row := c.step(ctx, p)
		if err := c.Rec.Record(row); err != nil {
			c.Logger.Error("scaling.csv row not written", "pool", p.Name, "error", err.Error())
		}
		c.Logger.Info("decision", "pool", row.Pool, "signal", row.Signal, "action", row.Action, "reason", row.Reason,
			"cells", row.Cells())
	}
	if err := c.Rec.Flush(ctx); err != nil {
		c.Logger.Error("scaling.csv not flushed", "error", err.Error())
	}
}

func (c *Controller) step(ctx context.Context, p Pool) Row {
	now := c.Now()
	target := c.Limits.Target
	row := Row{TS: now, Pool: p.Name, Service: p.Service, Signal: c.Signal.Name(), Target: &target}
	st := c.state[p.Name]
	if st == nil {
		st = &poolState{}
		c.state[p.Name] = st
	}

	current, running, err := c.Services.Describe(ctx, p.Service)
	if err != nil {
		row.Action, row.Reason = ActionError, fmt.Sprintf("describe service: %v", err)
		return row
	}
	row.Current, row.Running = &current, &running

	value, err := c.Signal.Read(ctx, p, running)
	if err != nil {
		row.Desired = &current
		row.Action, row.Reason = ActionHold, fmt.Sprintf("signal unavailable: %v", err)
		return row
	}
	row.Value = &value

	d := Decide(Input{Now: now, Current: current, Running: running, Value: value,
		LastOut: st.lastOut, LastChange: st.lastChange}, c.Limits, c.Cooldown)
	row.Raw, row.Clamped, row.Desired = &d.Raw, &d.Clamped, &d.Desired
	row.Action, row.Reason = d.Action, d.Reason
	if d.Desired == current {
		return row
	}
	if err := c.Services.SetDesired(ctx, p.Service, d.Desired); err != nil {
		row.Desired = &current
		row.Action, row.Reason = ActionError, fmt.Sprintf("update service to %d (%s): %v", d.Desired, d.Reason, err)
		return row
	}
	st.lastChange = now
	if d.Desired > current {
		st.lastOut = now
	}
	return row
}
