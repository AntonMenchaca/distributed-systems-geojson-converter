package scale

import (
	"context"
	"encoding/csv"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeServices struct {
	desired, running map[string]int
	describeErr      error
	setErr           error
	sets             []string
}

func (f *fakeServices) Describe(_ context.Context, svc string) (int, int, error) {
	if f.describeErr != nil {
		return 0, 0, f.describeErr
	}
	return f.desired[svc], f.running[svc], nil
}

func (f *fakeServices) SetDesired(_ context.Context, svc string, n int) error {
	if f.setErr != nil {
		return f.setErr
	}
	f.desired[svc] = n
	f.running[svc] = n // tasks start at once in the fake
	f.sets = append(f.sets, svc)
	return nil
}

type fakeDepth map[string]int

func (f fakeDepth) Depth(_ context.Context, q string) (int, error) {
	n, ok := f[q]
	if !ok {
		return 0, errors.New("no such queue")
	}
	return n, nil
}

type fakeWork map[string]float64

func (f fakeWork) QueuedWork(_ context.Context, pool string) (float64, error) { return f[pool], nil }

type fakeUtil struct {
	v   float64
	err error
}

func (f fakeUtil) Average(context.Context, string, string) (float64, error) { return f.v, f.err }

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func rows(t *testing.T, rec *CSVRecorder) []map[string]string {
	t.Helper()
	recs, err := csv.NewReader(strings.NewReader(string(rec.Bytes()))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(recs[0], ",") != strings.Join(Columns, ",") {
		t.Fatalf("header %v", recs[0])
	}
	var out []map[string]string
	for _, r := range recs[1:] {
		m := map[string]string{}
		for i, c := range Columns {
			m[c] = r[i]
		}
		out = append(out, m)
	}
	return out
}

var splitPools = []Pool{
	{Name: "worker-small", Service: "svc-small", Queues: []string{"jobs-small"}},
	{Name: "worker-large", Service: "svc-large", Queues: []string{"jobs-large"}},
}

func TestBacklogMsgsScalesEachPoolOnItsOwnQueue(t *testing.T) {
	svc := &fakeServices{desired: map[string]int{"svc-small": 1, "svc-large": 1}, running: map[string]int{"svc-small": 1, "svc-large": 1}}
	rec := &CSVRecorder{}
	clk := &clock{t0}
	c := &Controller{Mode: ModeBacklogMsgs, Signal: BacklogMsgs{Queues: fakeDepth{"jobs-small": 30, "jobs-large": 3}},
		Services: svc, Pools: splitPools, Limits: Limits{Min: 1, Max: 12, Target: 4}, Rec: rec, Now: clk.now, Logger: quiet()}
	c.Tick(context.Background())
	if svc.desired["svc-small"] != 8 || svc.desired["svc-large"] != 1 {
		t.Fatalf("desired %v, want small 8 (30/4), large 1", svc.desired)
	}
	r := rows(t, rec)
	if len(r) != 2 || r[0]["pool"] != "worker-small" || r[0]["action"] != "out" || r[0]["value"] != "30" || r[0]["desired_raw"] != "8" ||
		r[0]["current"] != "1" || r[0]["running"] != "1" || r[0]["signal"] != "backlog-msgs" || r[0]["target"] != "4" {
		t.Fatalf("rows %v", r)
	}
	if r[1]["action"] != "none" || r[1]["desired"] != "1" {
		t.Fatalf("large row %v", r[1])
	}
	// Next tick: 8 running, same 30 messages -> per task 3.75 -> still 8.
	clk.t = clk.t.Add(10 * time.Second)
	c.Tick(context.Background())
	if r := rows(t, rec); r[2]["value"] != "3.75" || r[2]["action"] != "none" {
		t.Fatalf("second tick %v", r[2])
	}
}

func TestBacklogWorkSumsSharedPoolQueuesOverDrainTime(t *testing.T) {
	svc := &fakeServices{desired: map[string]int{"svc": 2}, running: map[string]int{"svc": 2}}
	rec := &CSVRecorder{}
	pools := []Pool{{Name: "worker", Service: "svc", Queues: []string{"jobs-small", "jobs-large"}}}
	c := &Controller{Mode: ModeBacklogWork, Signal: BacklogWork{Work: fakeWork{"jobs-small": 300, "jobs-large": 900, "jobs": 1e9}, DrainS: 120},
		Services: svc, Pools: pools, Limits: Limits{Min: 1, Max: 12, Target: 1}, Rec: rec, Now: (&clock{t0}).now, Logger: quiet()}
	c.Tick(context.Background())
	// 1200 s of work / (2 tasks x 120 s) = 5 per task -> ceil(2 x 5 / 1) = 10 tasks.
	if svc.desired["svc"] != 10 {
		t.Fatalf("desired %d, want 10", svc.desired["svc"])
	}
	if r := rows(t, rec); r[0]["value"] != "5" || r[0]["signal"] != "backlog-work" {
		t.Fatalf("%v", r)
	}
}

func TestBacklogWorkNegativeCounterIsNoWork(t *testing.T) {
	v, err := BacklogWork{Work: fakeWork{"jobs": -3}, DrainS: 60}.Read(context.Background(), Pool{Queues: []string{"jobs"}}, 2)
	if err != nil || v != 0 {
		t.Fatalf("%v %v", v, err)
	}
}

func TestZeroRunningWithBacklogScalesUp(t *testing.T) {
	svc := &fakeServices{desired: map[string]int{"svc": 0}, running: map[string]int{"svc": 0}}
	rec := &CSVRecorder{}
	c := &Controller{Mode: ModeBacklogWork, Signal: BacklogWork{Work: fakeWork{"jobs": 600}, DrainS: 120},
		Services: svc, Pools: []Pool{{Name: "worker", Service: "svc", Queues: []string{"jobs"}}},
		Limits: Limits{Min: 1, Max: 12, Target: 1}, Rec: rec, Now: (&clock{t0}).now, Logger: quiet()}
	c.Tick(context.Background())
	if svc.desired["svc"] != 5 {
		t.Fatalf("desired %d, want 5 (600 / 120 with running counted as 1)", svc.desired["svc"])
	}
}

func TestMetricUnavailableHolds(t *testing.T) {
	svc := &fakeServices{desired: map[string]int{"svc": 3}, running: map[string]int{"svc": 3}}
	rec := &CSVRecorder{}
	c := &Controller{Mode: ModeCPU, Signal: Insights{Metric: "cpu", Source: fakeUtil{err: ErrNoData}},
		Services: svc, Pools: []Pool{{Name: "worker", Service: "svc", Queues: []string{"jobs"}}},
		Limits: Limits{Min: 1, Max: 12, Target: 60}, Rec: rec, Now: (&clock{t0}).now, Logger: quiet()}
	c.Tick(context.Background())
	r := rows(t, rec)[0]
	if len(svc.sets) != 0 || r["action"] != "hold" || !strings.Contains(r["reason"], "signal unavailable: no datapoints") ||
		r["value"] != "" || r["desired"] != "3" || r["signal"] != "cpu" {
		t.Fatalf("sets %v row %v", svc.sets, r)
	}
}

func TestCPUScalesOnUtilization(t *testing.T) {
	svc := &fakeServices{desired: map[string]int{"svc": 4}, running: map[string]int{"svc": 4}}
	rec := &CSVRecorder{}
	c := &Controller{Mode: ModeCPU, Signal: Insights{Metric: "cpu", Source: fakeUtil{v: 90}},
		Services: svc, Pools: []Pool{{Name: "worker", Service: "svc", Queues: []string{"jobs"}}},
		Limits: Limits{Min: 1, Max: 12, Target: 60}, Rec: rec, Now: (&clock{t0}).now, Logger: quiet()}
	c.Tick(context.Background())
	if svc.desired["svc"] != 6 { // ceil(4 x 90 / 60)
		t.Fatalf("desired %d, want 6", svc.desired["svc"])
	}
}

func TestQueueErrorHolds(t *testing.T) {
	svc := &fakeServices{desired: map[string]int{"svc": 2}, running: map[string]int{"svc": 2}}
	rec := &CSVRecorder{}
	c := &Controller{Mode: ModeBacklogMsgs, Signal: BacklogMsgs{Queues: fakeDepth{}},
		Services: svc, Pools: []Pool{{Name: "worker", Service: "svc", Queues: []string{"jobs"}}},
		Limits: Limits{Min: 1, Max: 12, Target: 4}, Rec: rec, Now: (&clock{t0}).now, Logger: quiet()}
	c.Tick(context.Background())
	if r := rows(t, rec)[0]; r["action"] != "hold" || !strings.Contains(r["reason"], "queue jobs") {
		t.Fatalf("%v", r)
	}
}

func TestECSErrorsAreRecorded(t *testing.T) {
	pools := []Pool{{Name: "worker", Service: "svc", Queues: []string{"jobs"}}}
	sig := BacklogMsgs{Queues: fakeDepth{"jobs": 40}}
	lim := Limits{Min: 1, Max: 12, Target: 4}

	svc := &fakeServices{describeErr: errors.New("throttled")}
	rec := &CSVRecorder{}
	(&Controller{Mode: ModeBacklogMsgs, Signal: sig, Services: svc, Pools: pools, Limits: lim, Rec: rec, Now: (&clock{t0}).now, Logger: quiet()}).Tick(context.Background())
	if r := rows(t, rec)[0]; r["action"] != "error" || r["current"] != "" || !strings.Contains(r["reason"], "throttled") {
		t.Fatalf("describe error row %v", r)
	}

	svc = &fakeServices{desired: map[string]int{"svc": 2}, running: map[string]int{"svc": 2}, setErr: errors.New("AccessDenied")}
	rec = &CSVRecorder{}
	c := &Controller{Mode: ModeBacklogMsgs, Signal: sig, Services: svc, Pools: pools, Limits: lim,
		Cooldown: Cooldown{Out: time.Minute}, Rec: rec, Now: (&clock{t0}).now, Logger: quiet()}
	c.Tick(context.Background())
	if r := rows(t, rec)[0]; r["action"] != "error" || r["desired"] != "2" || r["desired_raw"] != "10" || !strings.Contains(r["reason"], "AccessDenied") {
		t.Fatalf("update error row %v", r)
	}
	// A failed update starts no cooldown: once ECS accepts, the next tick scales.
	svc.setErr = nil
	c.Tick(context.Background())
	if svc.desired["svc"] != 10 {
		t.Fatalf("desired %d after retry, want 10", svc.desired["svc"])
	}
}

func TestCooldownAcrossTicks(t *testing.T) {
	svc := &fakeServices{desired: map[string]int{"svc": 1}, running: map[string]int{"svc": 1}}
	depth := fakeDepth{"jobs": 16}
	clk := &clock{t0}
	rec := &CSVRecorder{}
	c := &Controller{Mode: ModeBacklogMsgs, Signal: BacklogMsgs{Queues: depth}, Services: svc,
		Pools: []Pool{{Name: "worker", Service: "svc", Queues: []string{"jobs"}}}, Limits: Limits{Min: 1, Max: 12, Target: 4},
		Cooldown: Cooldown{Out: 60 * time.Second, In: 180 * time.Second}, Rec: rec, Now: clk.now, Logger: quiet()}
	step := func(d time.Duration, msgs int) {
		clk.t = clk.t.Add(d)
		depth["jobs"] = msgs
		c.Tick(context.Background())
	}
	step(0, 16)              // out to 4
	step(10*time.Second, 40) // wants 10: out cooldown
	step(50*time.Second, 40) // 60 s after the scale-out: out to 10
	step(10*time.Second, 0)  // wants 1: in cooldown (10 s since change)
	step(170*time.Second, 0) // 180 s: in to 1
	var got []string
	for _, r := range rows(t, rec) {
		got = append(got, r["action"]+":"+r["desired"])
	}
	want := "out:4 hold:4 out:10 hold:10 in:1"
	if strings.Join(got, " ") != want {
		t.Fatalf("got %s, want %s", strings.Join(got, " "), want)
	}
}

func TestFixedAndNativeAreNoOps(t *testing.T) {
	for _, m := range []Mode{ModeFixed, ModeNative} {
		svc := &fakeServices{desired: map[string]int{}, running: map[string]int{}}
		rec := &CSVRecorder{}
		c := &Controller{Mode: m, Services: svc, Pools: splitPools, Limits: Limits{Min: 1, Max: 12, Target: 1}, Rec: rec, Now: time.Now, Logger: quiet()}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		if err := c.Run(ctx, time.Millisecond); err != nil {
			t.Fatal(err)
		}
		cancel()
		if len(svc.sets) != 0 || len(rec.Bytes()) != 0 {
			t.Fatalf("%s: sets %v, csv %q", m, svc.sets, rec.Bytes())
		}
	}
}

func TestRunTicksUntilCancelled(t *testing.T) {
	svc := &fakeServices{desired: map[string]int{"svc": 1}, running: map[string]int{"svc": 1}}
	rec := &CSVRecorder{}
	c := &Controller{Mode: ModeBacklogMsgs, Signal: BacklogMsgs{Queues: fakeDepth{"jobs": 0}}, Services: svc,
		Pools: []Pool{{Name: "worker", Service: "svc", Queues: []string{"jobs"}}}, Limits: Limits{Min: 1, Max: 12, Target: 4},
		Rec: rec, Now: time.Now, Logger: quiet()}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := c.Run(ctx, 10*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if n := len(rows(t, rec)); n < 2 {
		t.Fatalf("%d rows after 50 ms at a 10 ms interval", n)
	}
}

func TestCSVRecorderWritesFileAndUploadsWholeFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scaling.csv")
	if err := os.WriteFile(path, []byte("stale\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var uploads [][]byte
	rec := &CSVRecorder{Path: path, Upload: func(_ context.Context, b []byte) error {
		uploads = append(uploads, append([]byte(nil), b...))
		return nil
	}}
	one, two := 1, 2
	for _, n := range []*int{&one, &two} {
		if err := rec.Record(Row{TS: t0, Pool: "worker", Signal: "cpu", Current: n, Action: "none", Reason: "a, b"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := rec.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := rec.Flush(context.Background()); err != nil { // nothing new: no upload
		t.Fatal(err)
	}
	file, _ := os.ReadFile(path)
	if string(file) != string(rec.Bytes()) || len(uploads) != 1 || string(uploads[0]) != string(file) {
		t.Fatalf("file %q uploads %q", file, uploads)
	}
	r := rows(t, rec)
	if len(r) != 2 || r[0]["ts"] != "2026-12-05T10:00:00.000Z" || r[1]["current"] != "2" || r[0]["reason"] != "a, b" || r[0]["value"] != "" {
		t.Fatalf("%v", r)
	}
}
