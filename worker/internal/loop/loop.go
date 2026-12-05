// Package loop is the worker's SQS long-poll loop and per-job pipeline.
package loop

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
)

// SQSAPI is the subset of the SQS client the worker uses.
type SQSAPI interface {
	ReceiveMessage(ctx context.Context, in *sqs.ReceiveMessageInput, opts ...func(*sqs.Options)) (*sqs.ReceiveMessageOutput, error)
	DeleteMessage(ctx context.Context, in *sqs.DeleteMessageInput, opts ...func(*sqs.Options)) (*sqs.DeleteMessageOutput, error)
	ChangeMessageVisibility(ctx context.Context, in *sqs.ChangeMessageVisibilityInput, opts ...func(*sqs.Options)) (*sqs.ChangeMessageVisibilityOutput, error)
}

// Message is one received SQS message. QueueURL is the queue it came from, so the worker
// deletes it there when a worker reads more than one queue (SCHED_POLICY).
// ReceivedAt is when this process took the message. A heartbeat lease expires LeaseS
// after that, unless a renewal pushes the deadline forward.
type Message struct {
	ID            string
	Body          string
	ReceiptHandle string
	QueueURL      string
	ReceivedAt    time.Time
}

type Config struct {
	SQS         SQSAPI
	Policy      Policy // SCHED_POLICY: picks the queue for each receive; nil reads QueueURL only
	QueueURL    string
	Concurrency int     // fixed-<n> when Budget is nil
	Budget      *Budget // WORKER_CONCURRENCY: fixed-<n>, one or mem-budget (budget.go)
	WaitSeconds int32   // long-poll wait; 20 is SQS's maximum
	// VisibilityTimeoutS overrides the queue's visibility for received messages; 0 keeps the
	// queue default (30 s, LEASE_MODE=fixed-30s). LEASE_MODE=fixed-12h sets 43200 here: SQS
	// allows 12 h only at receive time and rejects extending a message past 12 h from receipt.
	VisibilityTimeoutS int32
	// WaitRenewEvery is how often a message held while it waits for budget (mem-budget)
	// has its visibility renewed; 0 means a third of its visibility window.
	WaitRenewEvery time.Duration
	Handle         func(context.Context, Message)
	Logger         *slog.Logger
}

type Loop struct {
	cfg    Config
	budget *Budget
	wg     sync.WaitGroup
}

func New(cfg Config) *Loop {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Policy == nil {
		cfg.Policy = fcfs{cfg.QueueURL}
	}
	if cfg.Budget == nil {
		cfg.Budget = NewFixed(cfg.Concurrency)
	}
	return &Loop{cfg: cfg, budget: cfg.Budget}
}

// Run polls until ctx is cancelled, then waits for running jobs. SHUTDOWN_MODE=ignore: on
// SIGTERM nothing drains; ECS kills the task mid-job after its stop timeout. SHUTDOWN_MODE=drain is not implemented yet.
func (l *Loop) Run(ctx context.Context) {
	for ctx.Err() == nil {
		if err := l.receiveOnce(ctx); err != nil && ctx.Err() == nil {
			l.cfg.Logger.Error("receive failed", "error", err.Error())
			time.Sleep(time.Second)
		}
	}
	l.wg.Wait()
}

// sqsMaxBatch is the most messages one ReceiveMessage call can return.
const sqsMaxBatch = 10

// multiQueueWaitS is the long-poll wait per queue when a worker reads two queues. It stays
// above 0 because a 0 s short poll samples only some SQS servers and can come back empty while
// messages exist, which would send small-first to the large queue too early; and it stays short
// because a 20 s wait on an empty small queue would leave large jobs waiting.
const multiQueueWaitS = 1

// receiveOnce asks SQS for at most as many messages as the budget can start, so the
// worker does not hold a message, and its lease, for work it has no room for.
func (l *Loop) receiveOnce(ctx context.Context) error {
	free := l.budget.Free()
	if free == 0 {
		// Wait for any job to finish, then let the next call recount.
		l.budget.WaitFree(ctx)
		return nil
	}
	// SCHED_POLICY: try the policy's queues in order and take the first that has messages.
	order := l.cfg.Policy.Order()
	wait := l.cfg.WaitSeconds
	if len(order) > 1 {
		wait = multiQueueWaitS
	}
	var out *sqs.ReceiveMessageOutput
	var queue string
	for _, queue = range order {
		var err error
		out, err = l.cfg.SQS.ReceiveMessage(ctx, &sqs.ReceiveMessageInput{
			QueueUrl:            aws.String(queue),
			MaxNumberOfMessages: int32(min(free, sqsMaxBatch)),
			WaitTimeSeconds:     wait,
			VisibilityTimeout:   l.cfg.VisibilityTimeoutS,
		})
		if err != nil {
			return err
		}
		if len(out.Messages) > 0 {
			break
		}
	}
	for _, m := range out.Messages {
		msg := Message{ID: aws.ToString(m.MessageId), Body: aws.ToString(m.Body), ReceiptHandle: aws.ToString(m.ReceiptHandle), QueueURL: queue, ReceivedAt: time.Now()}
		// fixed-<n> and one: never waits, only this goroutine starts jobs and we asked for
		// <= free. mem-budget: the message's size is known only now; if it does not fit
		// next to the running jobs, wait here for them to release enough. If ctx ends
		// first, the message is not started and returns after its visibility timeout.
		need := l.budget.Need(msg.Body)
		if !l.budget.TryStart(need) {
			l.cfg.Logger.Info("waiting for budget", "message_id", msg.ID, "need_mem_mb", need.MemMB, "need_disk_mb", need.DiskMB)
			if !l.waitForBudget(ctx, &msg, need) {
				continue
			}
		}
		l.wg.Add(1)
		go func() {
			defer func() { l.budget.Release(need); l.wg.Done() }()
			l.cfg.Handle(ctx, msg)
		}()
	}
	return nil
}

// defaultVisibilityS is the queue's own visibility timeout (LEASE_MODE=fixed-30s), used when
// the receive did not set one.
const defaultVisibilityS = 30

// waitForBudget holds msg until need fits (mem-budget), renewing its visibility every third
// of its window so it does not reappear and run on another task too. Each renewal moves
// msg.ReceivedAt to when it was sent, so a heartbeat lease armed in Handle starts from a live
// window. The message is never returned to the queue: that would bump its receive count
// toward DLQ_MAX_RECEIVES for a healthy job. It returns false, without starting the job, if
// ctx ends or a renewal fails (the message may already be another task's).
func (l *Loop) waitForBudget(ctx context.Context, msg *Message, need Need) bool {
	window := l.cfg.VisibilityTimeoutS
	if window == 0 {
		window = defaultVisibilityS
	}
	every := l.cfg.WaitRenewEvery
	if every == 0 {
		every = time.Duration(window) * time.Second / 3
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		ch := l.budget.waitChange()
		if l.budget.TryStart(need) {
			return true
		}
		select {
		case <-ch:
		case <-tick.C:
			sent := time.Now()
			_, err := l.cfg.SQS.ChangeMessageVisibility(ctx, &sqs.ChangeMessageVisibilityInput{
				QueueUrl:          aws.String(msg.QueueURL),
				ReceiptHandle:     aws.String(msg.ReceiptHandle),
				VisibilityTimeout: window,
			})
			if err != nil {
				l.cfg.Logger.Error("renewing a message waiting for budget failed; not starting it",
					"message_id", msg.ID, "error", err.Error())
				return false
			}
			msg.ReceivedAt = sent
		case <-ctx.Done():
			return false
		}
	}
}
