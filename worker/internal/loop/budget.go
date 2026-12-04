package loop

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
)

// WORKER_CONCURRENCY (knobs.md) decides how many jobs one task runs at once:
//
//	fixed-<n>   at most n jobs, whatever their size (baseline fixed-4)
//	one         a single job per task (fixed-1 under its own name)
//	mem-budget  a job starts only if its predicted memory and disk fit in what the task
//	            has left; it gives its share back when it ends
//
// The loop asks SQS only for messages it can start (Free), so it does not hold leases for
// work that waits on this task while other tasks are idle.

// Model is a linear model in input MiB: value = a + b × input_mib (config/estimates.json).
type Model [2]float64

func (m Model) At(inputMiB float64) float64 { return m[0] + m[1]*inputMiB }

// FormatModels are one format's memory and disk models from config/estimates.json.
type FormatModels struct {
	MemMB  Model `json:"mem_mb"`
	DiskMB Model `json:"disk_mb"`
}

// Estimates is the part of config/estimates.json the worker reads.
type Estimates struct {
	Version string                  `json:"version"`
	Formats map[string]FormatModels `json:"formats"`
}

// LoadEstimates reads config/estimates.json (ESTIMATES_PATH).
func LoadEstimates(path string) (Estimates, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Estimates{}, fmt.Errorf("estimates: %w", err)
	}
	var est Estimates
	if err := json.Unmarshal(raw, &est); err != nil {
		return Estimates{}, fmt.Errorf("estimates %s: %w", path, err)
	}
	for _, f := range []string{"gpkg", "shp", "fgdb"} {
		if _, ok := est.Formats[f]; !ok {
			return Estimates{}, fmt.Errorf("estimates %s: missing format %q", path, f)
		}
	}
	return est, nil
}

// Need is what one job is predicted to use on the task.
type Need struct {
	MemMB  float64
	DiskMB float64
}

// The task's memory and disk are not all available to jobs. The worker process, the
// container's base image and the OS page cache take some; these reserves leave room for
// them. Rough figures, not fitted: the worker's own RSS is tens of MB, the gdal-full image
// is about 1.5 GB of the task's ephemeral storage.
const (
	ReserveMemMB  = 256
	ReserveDiskMB = 2048
)

// Budget tracks the jobs running on one task. It is safe for concurrent use: the loop
// starts jobs, each job's goroutine releases its own share.
type Budget struct {
	mu      sync.Mutex
	changed chan struct{} // closed and replaced on every Release

	slots int // fixed-<n> / one: the job limit; 0 under mem-budget

	memMB, diskMB float64 // mem-budget: what jobs may use in total
	models        map[string]FormatModels
	minMemMB      float64 // the smallest job any format can be (its intercepts)
	minDiskMB     float64

	running           int
	usedMem, usedDisk float64
}

// ParseConcurrency builds the budget for fixed-<n> or one. mem-budget needs the task's
// limits and the estimates, so it is built with MemBudgetForTask; ParseConcurrency only
// validates it here and returns a nil budget.
func ParseConcurrency(v string) (*Budget, error) {
	switch {
	case v == "one":
		return NewFixed(1), nil
	case v == "mem-budget":
		return nil, nil
	case strings.HasPrefix(v, "fixed-"):
		n, err := strconv.Atoi(strings.TrimPrefix(v, "fixed-"))
		if err != nil || n < 1 {
			return nil, fmt.Errorf("WORKER_CONCURRENCY=%q: want fixed-<n> with n >= 1", v)
		}
		return NewFixed(n), nil
	default:
		return nil, fmt.Errorf("WORKER_CONCURRENCY=%q: want fixed-<n>, one or mem-budget", v)
	}
}

// NewFixed runs at most n jobs at once.
func NewFixed(n int) *Budget {
	return &Budget{slots: n, changed: make(chan struct{})}
}

// NewMemBudget lets jobs use memMB and diskMB in total, with each job's disk predicted by
// its format's model.
func NewMemBudget(memMB, diskMB float64, models map[string]FormatModels) *Budget {
	b := &Budget{memMB: memMB, diskMB: diskMB, models: models, changed: make(chan struct{}),
		minMemMB: math.Inf(1), minDiskMB: math.Inf(1)}
	for _, m := range models {
		b.minMemMB = min(b.minMemMB, m.MemMB[0])
		b.minDiskMB = min(b.minDiskMB, m.DiskMB[0])
	}
	if len(models) == 0 {
		b.minMemMB, b.minDiskMB = 0, 0
	}
	return b
}

// MemBudgetForTask is mem-budget on a task with taskMemMB of memory and taskDiskMB of
// ephemeral disk (Terraform's worker_memory and worker_ephemeral_gb), less the reserves.
func MemBudgetForTask(taskMemMB, taskDiskMB float64, est Estimates) (*Budget, error) {
	mem, disk := taskMemMB-ReserveMemMB, taskDiskMB-ReserveDiskMB
	if mem <= 0 || disk <= 0 {
		return nil, fmt.Errorf("mem-budget: task of %.0f MiB / %.0f MiB leaves nothing after the %d / %d MiB reserves",
			taskMemMB, taskDiskMB, ReserveMemMB, ReserveDiskMB)
	}
	return NewMemBudget(mem, disk, est.Formats), nil
}

// MemBudget reports whether this is WORKER_CONCURRENCY=mem-budget.
func (b *Budget) MemBudget() bool { return b.slots == 0 }

// Limits are the job limits for the startup log: slots, or memory and disk.
func (b *Budget) Limits() (slots int, memMB, diskMB float64) { return b.slots, b.memMB, b.diskMB }

// Need predicts a job's memory and disk from its queue message: memory is the message's
// est_mem_mb, the API's prediction from config/estimates.json; disk is the format's disk_mb
// model at the input's size in MiB. A body that does not parse needs nothing (Handle logs it
// and leaves it on the queue).
func (b *Budget) Need(body string) Need {
	if !b.MemBudget() {
		return Need{}
	}
	var qm QueueMessage
	if err := json.Unmarshal([]byte(body), &qm); err != nil {
		return Need{}
	}
	n := Need{MemMB: qm.EstMemMB}
	if m, ok := b.models[qm.OutputFormat]; ok {
		n.DiskMB = m.DiskMB.At(float64(qm.InputBytes) / (1 << 20))
	}
	return n
}

// Free is how many messages the loop may receive now. fixed-<n> and one: the free slots.
// mem-budget: one message at a time (its size is unknown until it arrives), and only if the
// task is idle or has room for the smallest job any format can be.
func (b *Budget) Free() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.MemBudget() {
		return b.slots - b.running
	}
	if b.running == 0 || (b.memMB-b.usedMem >= b.minMemMB && b.diskMB-b.usedDisk >= b.minDiskMB) {
		return 1
	}
	return 0
}

// TryStart takes n's share if it fits. Under mem-budget a job that does not fit even on an
// idle task starts anyway, alone: refusing it would leave it on the queue forever.
func (b *Budget) TryStart(n Need) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.MemBudget() {
		if b.running >= b.slots {
			return false
		}
		b.running++
		return true
	}
	fits := b.usedMem+n.MemMB <= b.memMB && b.usedDisk+n.DiskMB <= b.diskMB
	if !fits && b.running > 0 {
		return false
	}
	b.running++
	b.usedMem += n.MemMB
	b.usedDisk += n.DiskMB
	return true
}

// Release gives back the share TryStart took for n.
func (b *Budget) Release(n Need) {
	b.mu.Lock()
	b.running--
	if b.MemBudget() {
		b.usedMem -= n.MemMB
		b.usedDisk -= n.DiskMB
		if b.running == 0 { // drop float drift
			b.usedMem, b.usedDisk = 0, 0
		}
	}
	close(b.changed)
	b.changed = make(chan struct{})
	b.mu.Unlock()
}

// waitChange returns a channel that is closed at the next Release.
func (b *Budget) waitChange() <-chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.changed
}

// Start takes n's share, waiting for running jobs to release enough. It returns false
// only if ctx ends first.
func (b *Budget) Start(ctx context.Context, n Need) bool {
	for {
		ch := b.waitChange()
		if b.TryStart(n) {
			return true
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return false
		}
	}
}

// WaitFree blocks until a job ends or ctx ends.
func (b *Budget) WaitFree(ctx context.Context) {
	ch := b.waitChange()
	if b.Free() > 0 {
		return
	}
	select {
	case <-ch:
	case <-ctx.Done():
	}
}
