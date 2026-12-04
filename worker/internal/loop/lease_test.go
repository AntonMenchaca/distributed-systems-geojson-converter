package loop

import (
	"context"
	"errors"
	"os/exec"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AntonMenchaca/distributed-systems-geojson-converter/jobstore"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/smithy-go"
)

// fakeVisSQS records ChangeMessageVisibility calls and can reject them.
type fakeVisSQS struct {
	mu       sync.Mutex
	timeouts []int32
	errAfter int // reject starting at this 0-based call index; -1 never rejects
	calls    int
}

func (f *fakeVisSQS) ReceiveMessage(context.Context, *sqs.ReceiveMessageInput, ...func(*sqs.Options)) (*sqs.ReceiveMessageOutput, error) {
	return &sqs.ReceiveMessageOutput{}, nil
}
func (f *fakeVisSQS) DeleteMessage(context.Context, *sqs.DeleteMessageInput, ...func(*sqs.Options)) (*sqs.DeleteMessageOutput, error) {
	return &sqs.DeleteMessageOutput{}, nil
}
func (f *fakeVisSQS) ChangeMessageVisibility(_ context.Context, in *sqs.ChangeMessageVisibilityInput, _ ...func(*sqs.Options)) (*sqs.ChangeMessageVisibilityOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := f.calls
	f.calls++
	f.timeouts = append(f.timeouts, in.VisibilityTimeout)
	if f.errAfter >= 0 && n >= f.errAfter {
		return nil, &smithy.GenericAPIError{Code: "ReceiptHandleIsInvalid", Message: "receipt handle is not valid"}
	}
	return &sqs.ChangeMessageVisibilityOutput{}, nil
}

func (f *fakeVisSQS) snapshot() (calls int, timeouts []int32) {
	f.mu.Lock()
	defer f.mu.Unlock()
	timeouts = append([]int32(nil), f.timeouts...)
	return f.calls, timeouts
}

// TestHeartbeatRenewsVisibilityEveryThird checks LEASE_MODE=heartbeat: visibility is
// extended to LEASE_S on every HEARTBEAT_EVERY_S tick (lease/3 for the 60s/20s defaults).
func TestHeartbeatRenewsVisibilityEveryThird(t *testing.T) {
	sqsFake := &fakeVisSQS{errAfter: -1}
	ticks := make(chan time.Time)
	var hbCount atomic.Int64
	lease := &Lease{
		SQS:           sqsFake,
		QueueURL:      "q",
		ReceiptHandle: "rh",
		LeaseS:        3, // LEASE_S; every tick renews for this many seconds
		Every:         time.Second,
		Tick:          ticks,
		Heartbeat: func(context.Context) error {
			hbCount.Add(1)
			return nil
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- lease.Run(ctx) }()

	for i := 0; i < 3; i++ {
		ticks <- time.Now()
	}
	cancel()
	if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
		t.Fatalf("Run: %v", err)
	}
	calls, timeouts := sqsFake.snapshot()
	if calls != 3 {
		t.Fatalf("ChangeMessageVisibility calls = %d, want 3 (one per lease/3 tick)", calls)
	}
	for i, to := range timeouts {
		if to != 3 {
			t.Fatalf("renewal %d VisibilityTimeout = %d, want LEASE_S=3", i, to)
		}
	}
	if hbCount.Load() != 3 {
		t.Fatalf("store Heartbeat calls = %d, want 3", hbCount.Load())
	}
}

// TestLostRenewalStopsJob: an invalid receipt handle ends the lease and kills the child.
// Whether Handle then commits is TestHandleLostRenewalDoesNotCommit.
func TestLostRenewalStopsJob(t *testing.T) {
	sqsFake := &fakeVisSQS{errAfter: 0} // first renewal fails
	ticks := make(chan time.Time)
	cmd := sleepCmd(30 * time.Second)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill() }()

	var killed atomic.Bool
	lease := &Lease{
		SQS:           sqsFake,
		QueueURL:      "q",
		ReceiptHandle: "rh",
		LeaseS:        60,
		Every:         time.Second,
		Tick:          ticks,
		Heartbeat:     func(context.Context) error { return nil },
		Kill: func() {
			killed.Store(true)
			_ = cmd.Process.Kill()
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- lease.Run(ctx) }()

	ticks <- time.Now()
	err := <-done
	if err == nil {
		t.Fatal("Run returned nil; want an error after a lost renewal")
	}
	if !killed.Load() {
		t.Fatal("Kill was not called after ChangeMessageVisibility failed")
	}
	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()
	select {
	case <-waitDone:
	case <-time.After(2 * time.Second):
		t.Fatal("child process still running after lost renewal")
	}
}

// A throttle is not a lost lease. The next tick tries again, and visibility is
// not extended by the failed one.
func TestRenewRetriesTransientHeartbeat(t *testing.T) {
	sqsFake := &fakeVisSQS{errAfter: -1}
	ticks := make(chan time.Time)
	first := make(chan struct{})
	var calls atomic.Int32
	var killed atomic.Bool
	lease := &Lease{
		SQS:           sqsFake,
		QueueURL:      "q",
		ReceiptHandle: "rh",
		LeaseS:        60,
		Tick:          ticks,
		Kill:          func() { killed.Store(true) },
		Heartbeat: func(context.Context) error {
			if calls.Add(1) == 1 {
				first <- struct{}{}
				return errors.New("dynamo throttled")
			}
			return nil
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- lease.Run(ctx) }()

	ticks <- time.Now()
	select {
	case <-first:
	case <-time.After(2 * time.Second):
		t.Fatal("heartbeat was not called")
	}
	if n, _ := sqsFake.snapshot(); n != 0 {
		t.Fatalf("ChangeMessageVisibility calls = %d after a failed heartbeat, want 0", n)
	}
	ticks <- time.Now()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if n, _ := sqsFake.snapshot(); n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("retry did not extend visibility")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if killed.Load() {
		t.Fatal("transient heartbeat error killed the lease")
	}
	cancel()
	if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
		t.Fatalf("Run: %v", err)
	}
}

// The epoch has moved on. Do not extend visibility, and stop the attempt.
func TestStaleEpochStopsBeforeVisibility(t *testing.T) {
	sqsFake := &fakeVisSQS{errAfter: -1}
	ticks := make(chan time.Time)
	var killed atomic.Bool
	lease := &Lease{
		SQS:           sqsFake,
		QueueURL:      "q",
		ReceiptHandle: "rh",
		LeaseS:        60,
		Tick:          ticks,
		Kill:          func() { killed.Store(true) },
		Heartbeat:     func(context.Context) error { return jobstore.ErrStaleEpoch },
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- lease.Run(ctx) }()

	ticks <- time.Now()
	select {
	case err := <-done:
		if !errors.Is(err, jobstore.ErrStaleEpoch) {
			t.Fatalf("Run: %v, want ErrStaleEpoch", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not stop on a stale epoch")
	}
	if !killed.Load() {
		t.Fatal("Kill was not called")
	}
	if n, _ := sqsFake.snapshot(); n != 0 {
		t.Fatalf("ChangeMessageVisibility calls = %d, want 0", n)
	}
}

// A skipped beat is not a renewal. The deadline stays at receive time + LeaseS,
// and Run stops when that clock runs out even though every call would succeed.
func TestDeadlineExpiresWithoutAFailedCall(t *testing.T) {
	sqsFake := &fakeVisSQS{errAfter: -1}
	ticks := make(chan time.Time)
	var killed atomic.Bool
	lease := &Lease{
		SQS:           sqsFake,
		QueueURL:      "q",
		ReceiptHandle: "rh",
		LeaseS:        1,
		Tick:          ticks,
		Kill:          func() { killed.Store(true) },
		Beat: func(context.Context, func(context.Context) error) error {
			return nil
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	start := time.Now()
	go func() { done <- lease.Run(ctx) }()

	select {
	case err := <-done:
		if !errors.Is(err, errLeaseExpired) {
			t.Fatalf("Run: %v, want lease expired", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not stop when the lease timed out")
	}
	if !killed.Load() {
		t.Fatal("Kill was not called when the lease timed out")
	}
	if time.Since(start) < 900*time.Millisecond {
		t.Fatalf("stopped after %s, before the 1s lease", time.Since(start))
	}
	if n, _ := sqsFake.snapshot(); n != 0 {
		t.Fatalf("ChangeMessageVisibility calls = %d, want 0", n)
	}
}

// A renewal that SQS accepts moves the deadline to that moment plus LeaseS.
// A skipped beat must not.
func TestSuccessfulRenewalPushesDeadline(t *testing.T) {
	start := time.Now()
	now := start
	var mu sync.Mutex
	sqsFake := &fakeVisSQS{errAfter: -1}
	ticks := make(chan time.Time)
	lease := &Lease{
		SQS:           sqsFake,
		QueueURL:      "q",
		ReceiptHandle: "rh",
		LeaseS:        10,
		Tick:          ticks,
		Heartbeat:     func(context.Context) error { return nil },
		Now: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		},
	}
	lease.Arm(start)
	if lease.Expired(start) {
		t.Fatal("fresh lease is already expired")
	}
	if !lease.Expired(start.Add(10 * time.Second)) {
		t.Fatal("deadline was not receive time + LeaseS")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- lease.Run(ctx) }()

	mu.Lock()
	now = start.Add(4 * time.Second)
	mu.Unlock()
	ticks <- time.Now()

	wait := time.Now().Add(2 * time.Second)
	for lease.Expired(start.Add(13 * time.Second)) {
		if time.Now().After(wait) {
			t.Fatal("renewal did not push the deadline to renewal time + LeaseS")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !lease.Expired(start.Add(14 * time.Second)) {
		t.Fatal("deadline moved past renewal time + LeaseS")
	}
	cancel()
	if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
		t.Fatalf("Run: %v", err)
	}
}

func TestSkippedBeatDoesNotExtendDeadline(t *testing.T) {
	start := time.Now()
	ticks := make(chan time.Time)
	entered := make(chan struct{})
	lease := &Lease{
		SQS:           &fakeVisSQS{errAfter: -1},
		QueueURL:      "q",
		ReceiptHandle: "rh",
		LeaseS:        10,
		Tick:          ticks,
		Beat: func(context.Context, func(context.Context) error) error {
			close(entered)
			return nil
		},
	}
	lease.Arm(start)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- lease.Run(ctx) }()

	ticks <- time.Now()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("beat was not called")
	}
	if !lease.Expired(start.Add(10 * time.Second)) {
		t.Fatal("skipped beat extended the lease")
	}
	cancel()
	if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
		t.Fatalf("Run: %v", err)
	}
}

func sleepCmd(d time.Duration) *exec.Cmd {
	sec := strconv.Itoa(int(d.Seconds()))
	if runtime.GOOS == "windows" {
		return exec.Command("timeout", "/T", sec, "/NOBREAK")
	}
	return exec.Command("sleep", sec)
}
