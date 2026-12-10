package scale

import (
	"context"
	"errors"
	"fmt"
)

// Signal is SCALER's measurement of one pool, as a per-task value: Decide multiplies it by
// the running count, so for the backlog signals the running count cancels and the desired
// count is the pool's whole backlog divided by one task's share (the target).
type Signal interface {
	Name() string
	// Read returns the pool's per-task value. running is the pool's running task count;
	// signals divide by max(running, 1), never by zero.
	Read(ctx context.Context, p Pool, running int) (float64, error)
}

// QueueDepth reads one queue's visible plus in-flight messages (ApproximateNumberOfMessages
// + ApproximateNumberOfMessagesNotVisible).
type QueueDepth interface {
	Depth(ctx context.Context, queue string) (int, error)
}

// WorkCounter reads a pool's queued-work counter (jobstore.Store.QueuedWork, step 7.1): the
// est_work_s of every job enqueued there and not yet finished, i.e. queued plus running.
type WorkCounter interface {
	QueuedWork(ctx context.Context, pool string) (float64, error)
}

// Utilization reads a service's recent average utilization in percent of its reservation
// (Container Insights, 1-minute data). metric is "cpu" or "memory".
type Utilization interface {
	Average(ctx context.Context, service, metric string) (float64, error)
}

// ErrNoData is a signal with nothing to report yet (e.g. no Container Insights datapoint in
// the window). The loop holds the pool and records the reason.
var ErrNoData = errors.New("no datapoints")

func perTask(total float64, running int) float64 { return total / float64(max(running, 1)) }

// BacklogMsgs is SCALER=backlog-msgs: messages waiting or in flight on the pool's queues,
// per running task. Target: messages per task.
type BacklogMsgs struct{ Queues QueueDepth }

func (BacklogMsgs) Name() string { return string(ModeBacklogMsgs) }

func (s BacklogMsgs) Read(ctx context.Context, p Pool, running int) (float64, error) {
	total := 0
	for _, q := range p.Queues {
		n, err := s.Queues.Depth(ctx, q)
		if err != nil {
			return 0, fmt.Errorf("queue %s: %w", q, err)
		}
		total += n
	}
	return perTask(float64(total), running), nil
}

// BacklogWork is SCALER=backlog-work: the pool's predicted seconds of queued and running
// work divided by (running tasks x DrainS). Target 1 means each task's share of the backlog
// takes DrainS seconds, so the desired count is ceil(work / (DrainS x target)).
type BacklogWork struct {
	Work   WorkCounter
	DrainS float64
}

func (BacklogWork) Name() string { return string(ModeBacklogWork) }

func (s BacklogWork) Read(ctx context.Context, p Pool, running int) (float64, error) {
	total := 0.0
	for _, q := range p.Queues {
		w, err := s.Work.QueuedWork(ctx, q)
		if err != nil {
			return 0, fmt.Errorf("queued work %s: %w", q, err)
		}
		// A counter can dip below zero by float rounding or a lost add; it is never
		// negative work.
		total += max(w, 0)
	}
	return perTask(total, running) / s.DrainS, nil
}

// Insights is SCALER=cpu or SCALER=memory: the service's average utilization over the last
// minute of Container Insights data. Already a per-task average.
type Insights struct {
	Metric string // cpu or memory
	Source Utilization
}

func (s Insights) Name() string { return s.Metric }

func (s Insights) Read(ctx context.Context, p Pool, _ int) (float64, error) {
	return s.Source.Average(ctx, p.Service, s.Metric)
}
