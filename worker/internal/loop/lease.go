package loop

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/AntonMenchaca/distributed-systems-geojson-converter/jobstore"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
)

// Heartbeat lease defaults for LEASE_MODE=heartbeat (knobs.md): 60 s visibility,
// renewed every 20 s (every third of the lease).
const (
	HeartbeatLeaseS int32 = 60
	HeartbeatEveryS       = 20
	heartbeatEvery        = HeartbeatEveryS * time.Second
	// renewCap bounds one heartbeat or visibility call. It sits under the 20 s
	// interval; callTimeout shrinks it again so the call returns while this
	// attempt still has lease left.
	renewCap = 10 * time.Second
)

// errLeaseExpired means the visibility window ran out. No renewal call has to
// fail first: a skipped pause beat, or a call that never returns, leaves the
// deadline where it is and this error fires when the clock reaches it.
var errLeaseExpired = errors.New("lease: expired")

// leaseRetry is a renewal error that leaves the deadline alone. The next tick
// tries again. ErrStaleEpoch, an invalid receipt handle, and a passed deadline
// are not retryable: this attempt no longer owns the message.
type leaseRetry struct{ err error }

func (e leaseRetry) Error() string { return e.err.Error() }
func (e leaseRetry) Unwrap() error { return e.err }

func isLeaseRetry(err error) bool {
	var r leaseRetry
	return errors.As(err, &r)
}

// Lease renews an SQS message's visibility and the job's heartbeat_at while a job runs.
// Only LEASE_MODE=heartbeat starts one; fixed-30s and fixed-12h rely on the receive-time
// visibility alone.
type Lease struct {
	SQS           SQSAPI
	QueueURL      string
	ReceiptHandle string
	LeaseS        int32         // LEASE_S: VisibilityTimeout on each renewal
	Every         time.Duration // HEARTBEAT_EVERY_S
	// Heartbeat stamps jobstore heartbeat_at for this attempt's epoch. Optional.
	Heartbeat func(context.Context) error
	// Beat wraps each renewal (chaos.Guard.Beat). A nil return during pause_s
	// means the beat was skipped, not that visibility was extended.
	Beat func(ctx context.Context, send func(context.Context) error) error
	// Kill stops the job when the lease is lost. Optional.
	Kill func()
	// Tick, when set, replaces the time.Ticker (tests drive renewals explicitly).
	Tick <-chan time.Time
	// Now, when set, is the clock for the deadline. The expiry timer still uses wall time.
	Now func() time.Time

	mu  sync.Mutex
	exp time.Time
}

// Arm sets the deadline to at + LeaseS. at is when SQS hid the message
// (receive time, or the time a renewal was granted).
func (l *Lease) Arm(at time.Time) {
	l.setExp(at.Add(l.leaseFor()))
}

// Expired reports whether now is at or past the deadline.
func (l *Lease) Expired(now time.Time) bool {
	exp := l.expires()
	return !exp.IsZero() && !now.Before(exp)
}

// Run renews until ctx is cancelled, a renewal is lost, or the deadline passes.
// Kill runs in the latter two cases. A skipped beat does not move the deadline,
// so a pause longer than the lease ends the attempt when the clock runs out.
func (l *Lease) Run(ctx context.Context) error {
	if l.expires().IsZero() {
		l.Arm(l.clock())
	}
	ch := l.Tick
	var ticker *time.Ticker
	if ch == nil {
		every := l.Every
		if every <= 0 {
			every = heartbeatEvery
		}
		ticker = time.NewTicker(every)
		defer ticker.Stop()
		ch = ticker.C
	}
	timer := time.NewTimer(time.Until(l.expires()))
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			l.kill()
			return errLeaseExpired
		case <-ch:
			err := l.renew(ctx)
			if err != nil && !isLeaseRetry(err) {
				l.kill()
				return err
			}
			if l.Expired(l.clock()) {
				l.kill()
				return errLeaseExpired
			}
			resetTimer(timer, time.Until(l.expires()))
		}
	}
}

func (l *Lease) kill() {
	if l.Kill != nil {
		l.Kill()
	}
}

func (l *Lease) renew(ctx context.Context) error {
	send := func(ctx context.Context) error {
		// The epoch check comes first. A stale attempt must not hide the
		// message for another lease, and a transient store error must not
		// either: the deadline stays put until visibility is actually extended.
		if l.Heartbeat != nil {
			if err := l.call(ctx, "heartbeat", l.Heartbeat); err != nil {
				return err
			}
		}
		err := l.call(ctx, "ChangeMessageVisibility", func(ctx context.Context) error {
			_, err := l.SQS.ChangeMessageVisibility(ctx, &sqs.ChangeMessageVisibilityInput{
				QueueUrl:          aws.String(l.QueueURL),
				ReceiptHandle:     aws.String(l.ReceiptHandle),
				VisibilityTimeout: l.leaseSeconds(),
			})
			return err
		})
		if err != nil {
			return err
		}
		l.Arm(l.clock())
		return nil
	}
	if l.Beat != nil {
		return l.Beat(ctx, send)
	}
	return send(ctx)
}

func (l *Lease) call(ctx context.Context, op string, fn func(context.Context) error) error {
	callCtx, cancel := context.WithTimeout(ctx, l.callTimeout())
	defer cancel()
	err := fn(callCtx)
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) {
		return err
	}
	if errors.Is(err, jobstore.ErrStaleEpoch) || invalidReceipt(err) {
		return fmt.Errorf("lease: %s: %w", op, err)
	}
	if l.Expired(l.clock()) {
		return errLeaseExpired
	}
	return leaseRetry{fmt.Errorf("lease: %s: %w", op, err)}
}

// callTimeout is shorter than the time still on the lease, and never longer
// than renewCap. A hung call therefore returns before the deadline.
func (l *Lease) callTimeout() time.Duration {
	remaining := l.expires().Sub(l.clock())
	if remaining <= 0 {
		return time.Millisecond
	}
	d := renewCap
	if remaining < d {
		d = remaining / 2
	}
	if d < time.Millisecond {
		d = time.Millisecond
	}
	return d
}

func (l *Lease) leaseSeconds() int32 {
	if l.LeaseS <= 0 {
		return HeartbeatLeaseS
	}
	return l.LeaseS
}

func (l *Lease) leaseFor() time.Duration {
	return time.Duration(l.leaseSeconds()) * time.Second
}

func (l *Lease) clock() time.Time {
	if l.Now != nil {
		return l.Now()
	}
	return time.Now()
}

func (l *Lease) expires() time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.exp
}

func (l *Lease) setExp(t time.Time) {
	l.mu.Lock()
	l.exp = t
	l.mu.Unlock()
}

// invalidReceipt is the SQS response that this receipt handle is no longer the
// one holding the message. Retrying it cannot extend the lease.
func invalidReceipt(err error) bool {
	var api interface{ ErrorCode() string }
	if !errors.As(err, &api) {
		return false
	}
	switch api.ErrorCode() {
	case "ReceiptHandleIsInvalid", "MessageNotInflight":
		return true
	default:
		return false
	}
}

func resetTimer(timer *time.Timer, d time.Duration) {
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
	if d < 0 {
		d = 0
	}
	timer.Reset(d)
}
