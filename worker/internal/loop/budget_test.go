package loop

import (
	"context"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/aws-sdk-go-v2/service/sqs/types"
)

// testModels are like config/estimates.json's: value = a + b × input MiB. The smallest
// job any format can be is 200 MB of memory and 10 MB of disk.
var testModels = map[string]FormatModels{
	"gpkg": {MemMB: Model{200, 1}, DiskMB: Model{10, 2}},
	"shp":  {MemMB: Model{250, 1}, DiskMB: Model{12, 2}},
	"fgdb": {MemMB: Model{300, 1}, DiskMB: Model{15, 2}},
}

// Under mem-budget a job starts only when both its predicted memory and its predicted
// disk fit in what the task has left; a finished job gives its share back.
func TestBudgetStartsJobOnlyIfMemAndDiskFit(t *testing.T) {
	b := NewMemBudget(1000, 1000, testModels)

	a := Need{MemMB: 600, DiskMB: 100}
	if !b.TryStart(a) {
		t.Fatal("600 MB / 100 MB refused on an empty 1000 / 1000 task")
	}
	if b.TryStart(Need{MemMB: 300, DiskMB: 950}) {
		t.Fatal("started a job whose disk (950 MB) does not fit in the 900 MB left")
	}
	if b.TryStart(Need{MemMB: 500, DiskMB: 100}) {
		t.Fatal("started a job whose memory (500 MB) does not fit in the 400 MB left")
	}
	d := Need{MemMB: 300, DiskMB: 100}
	if !b.TryStart(d) {
		t.Fatal("300 MB / 100 MB refused with 400 MB / 900 MB left")
	}

	// 100 MB of memory left: less than any format's smallest job (200 MB), so the loop must not
	// receive a message it cannot start.
	if got := b.Free(); got != 0 {
		t.Fatalf("Free() = %d with 100 MB left, want 0 (receive nothing)", got)
	}

	b.Release(a)
	if !b.TryStart(Need{MemMB: 500, DiskMB: 100}) {
		t.Fatal("500 MB refused after the 600 MB job released its share")
	}
	if got := b.Free(); got != 1 {
		t.Fatalf("Free() = %d under mem-budget with room, want 1 (one message at a time)", got)
	}

	// A job bigger than the whole task still runs, alone, or it would never run anywhere.
	empty := NewMemBudget(1000, 1000, testModels)
	if !empty.TryStart(Need{MemMB: 5000, DiskMB: 10}) {
		t.Fatal("an oversized job was refused on an idle task; it must run alone")
	}
	if empty.TryStart(Need{MemMB: 1, DiskMB: 1}) {
		t.Fatal("started a second job next to an oversized one")
	}
}

// The memory a job needs is the est_mem_mb the API put on the queue message; its disk is
// the format's disk_mb model at the input's size in MiB.
func TestBudgetUsesEstMemFromMessage(t *testing.T) {
	b := NewMemBudget(4096, 20480, testModels)
	body := `{"job_id":"j1","run_id":"r","input_key":"k","input_bytes":104857600,"output_format":"gpkg",` +
		`"size_class":"small","est_work_s":5,"est_mem_mb":1234.5,"submitted_at":"2026-12-04T00:00:00Z"}`
	got := b.Need(body)
	if got.MemMB != 1234.5 {
		t.Fatalf("MemMB = %v, want est_mem_mb 1234.5 from the message", got.MemMB)
	}
	if want := 10 + 2*100.0; got.DiskMB != want {
		t.Fatalf("DiskMB = %v, want %v (gpkg disk model at 100 MiB)", got.DiskMB, want)
	}

	// The loop uses that prediction: a message whose est_mem_mb does not fit next to a
	// running job waits; it starts once that job ends.
	full := NewMemBudget(1500, 20480, testModels)
	running := Need{MemMB: 1000, DiskMB: 10}
	if !full.TryStart(running) {
		t.Fatal("setup: first job refused")
	}
	started := make(chan struct{}, 1)
	fake := &oneMsgSQS{body: body}
	l := New(Config{SQS: fake, QueueURL: "q", Budget: full, Handle: func(context.Context, Message) { started <- struct{}{} }})
	done := make(chan error, 1)
	go func() { done <- l.receiveOnce(context.Background()) }()
	select {
	case <-started:
		t.Fatal("started a 1234.5 MB job with 500 MB left")
	case <-time.After(50 * time.Millisecond):
	}
	full.Release(running)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("job did not start after the running job released its memory")
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// WORKER_CONCURRENCY=one runs a single job per task: the loop asks SQS for one message
// and asks for none while that job runs.
func TestOneMeansSingleJob(t *testing.T) {
	b, err := ParseConcurrency("one")
	if err != nil {
		t.Fatal(err)
	}
	if got := b.Free(); got != 1 {
		t.Fatalf("Free() = %d on an idle task, want 1", got)
	}
	if !b.TryStart(Need{MemMB: 1, DiskMB: 1}) {
		t.Fatal("first job refused")
	}
	if got := b.Free(); got != 0 {
		t.Fatalf("Free() = %d with one job running, want 0", got)
	}
	if b.TryStart(Need{MemMB: 1, DiskMB: 1}) {
		t.Fatal("started a second job under WORKER_CONCURRENCY=one")
	}

	fake := &fakeSQS{}
	one, _ := ParseConcurrency("one")
	l := New(Config{SQS: fake, QueueURL: "q", Budget: one, Handle: func(context.Context, Message) {}})
	if err := l.receiveOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fake.maxAsked) != 1 || fake.maxAsked[0] != 1 {
		t.Fatalf("asked SQS for %v messages, want [1]", fake.maxAsked)
	}
}

func TestParseConcurrency(t *testing.T) {
	for _, bad := range []string{"", "fixed-0", "fixed-x", "two", "mem"} {
		if _, err := ParseConcurrency(bad); err == nil {
			t.Errorf("ParseConcurrency(%q) accepted", bad)
		}
	}
	b, err := ParseConcurrency("fixed-3")
	if err != nil || b.Free() != 3 || b.MemBudget() {
		t.Fatalf("fixed-3: free %d, mem-budget %v, err %v", b.Free(), b.MemBudget(), err)
	}
}

// oneMsgSQS returns body once, then nothing.
type oneMsgSQS struct {
	SQSAPI
	body string
	sent bool
}

func (f *oneMsgSQS) ReceiveMessage(context.Context, *sqs.ReceiveMessageInput, ...func(*sqs.Options)) (*sqs.ReceiveMessageOutput, error) {
	if f.sent {
		return &sqs.ReceiveMessageOutput{}, nil
	}
	f.sent = true
	return &sqs.ReceiveMessageOutput{Messages: []types.Message{{MessageId: aws.String("m1"), Body: aws.String(f.body), ReceiptHandle: aws.String("rh")}}}, nil
}
