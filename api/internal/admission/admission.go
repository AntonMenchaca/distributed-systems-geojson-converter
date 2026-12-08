// Package admission is step 5.2's ADMISSION knob (knobs.md): it decides, before a job is
// recorded and queued, whether to accept it.
//
//	off       accept everything (baseline)
//	validate  422 for a job that can't succeed: a Shapefile predicted over 2 GB, or a job
//	          predicted to need more memory or disk than one worker task has
//	backlog   the validate checks, plus 429 with Retry-After when the job's predicted wait
//	          passes the target (10 minutes)
//
// Predicted wait = queued work ÷ pool capacity. Queued work is the 7.1 counter
// (jobstore.QueuedWork), in predicted conversion seconds (est_work_s). Capacity is the
// pool's workers divided by WorkFactor: a whole job (download + convert + package + upload)
// took ~1.8× est_work_s on 1-vCPU workers in Phase 4 (REPORT.md, the p4 revision).
package admission

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strconv"

	"github.com/AntonMenchaca/distributed-systems-geojson-converter/api/internal/router"
)

// Modes are the allowed ADMISSION values.
var Modes = map[string]bool{"off": true, "validate": true, "backlog": true}

// ShpLimitBytes is the Shapefile format limit: each .shp and .dbf file must stay under 2 GB.
const ShpLimitBytes = 2<<30 - 1

// Defaults for the two settings measured or chosen in the plan.
const (
	DefaultTargetWaitS = 600 // 5.2: "when predicted wait passes the 10 min target"
	DefaultWorkFactor  = 1.8 // Phase 4: whole job ÷ est_work_s on 1-vCPU workers
)

// Counter reads a pool's queued work (jobstore.Store has it from step 7.1).
type Counter interface {
	QueuedWork(ctx context.Context, pool string) (float64, error)
}

// Config is the API's view of the workers. All of it is wiring set by Terraform or Compose,
// except Mode (the ADMISSION knob).
type Config struct {
	Mode         string  // ADMISSION
	QueueLayout  string  // QUEUE_LAYOUT: single or by-size
	PoolLayout   string  // POOL_LAYOUT: shared or split
	Workers      int     // WORKER_COUNT: tasks in the shared pool
	WorkersSmall int     // WORKER_COUNT_SMALL: under POOL_LAYOUT=split
	WorkersLarge int     // WORKER_COUNT_LARGE: under POOL_LAYOUT=split
	WorkerMemMB  float64 // WORKER_MEMORY_MB: one worker task's memory
	WorkerDiskMB float64 // WORKER_DISK_GB × 1024: one worker task's disk
	TargetWaitS  float64 // ADMISSION_TARGET_WAIT_S
	WorkFactor   float64 // ADMISSION_WORK_FACTOR
}

// FromEnv reads Config. Unknown or missing values that the mode needs are a startup error.
func FromEnv(getenv func(string) string) (Config, error) {
	or := func(k, def string) string {
		if v := getenv(k); v != "" {
			return v
		}
		return def
	}
	num := func(k, def string) (float64, error) {
		v, err := strconv.ParseFloat(or(k, def), 64)
		if err != nil || v < 0 {
			return 0, fmt.Errorf("%s=%q: want a number >= 0", k, or(k, def))
		}
		return v, nil
	}
	c := Config{Mode: or("ADMISSION", "off"), QueueLayout: or("QUEUE_LAYOUT", "single"), PoolLayout: or("POOL_LAYOUT", "shared")}
	if !Modes[c.Mode] {
		return Config{}, fmt.Errorf("ADMISSION=%q: want off, validate or backlog", c.Mode)
	}
	defaults := map[string]string{
		"ADMISSION_TARGET_WAIT_S": strconv.Itoa(DefaultTargetWaitS),
		"ADMISSION_WORK_FACTOR":   strconv.FormatFloat(DefaultWorkFactor, 'f', -1, 64),
	}
	var workers, small, large, mem, diskGB float64
	for k, p := range map[string]*float64{
		"WORKER_COUNT": &workers, "WORKER_COUNT_SMALL": &small, "WORKER_COUNT_LARGE": &large,
		"WORKER_MEMORY_MB": &mem, "WORKER_DISK_GB": &diskGB,
		"ADMISSION_TARGET_WAIT_S": &c.TargetWaitS, "ADMISSION_WORK_FACTOR": &c.WorkFactor,
	} {
		def := defaults[k]
		if def == "" {
			def = "0"
		}
		v, err := num(k, def)
		if err != nil {
			return Config{}, err
		}
		*p = v
	}
	c.Workers, c.WorkersSmall, c.WorkersLarge = int(workers), int(small), int(large)
	c.WorkerMemMB, c.WorkerDiskMB = mem, diskGB*1024
	if c.Mode == "off" {
		return c, nil
	}
	if c.WorkerMemMB <= 0 || c.WorkerDiskMB <= 0 {
		return Config{}, fmt.Errorf("ADMISSION=%s needs WORKER_MEMORY_MB and WORKER_DISK_GB", c.Mode)
	}
	if c.Mode == "backlog" {
		if c.WorkFactor <= 0 || c.TargetWaitS <= 0 {
			return Config{}, fmt.Errorf("ADMISSION=backlog needs ADMISSION_WORK_FACTOR and ADMISSION_TARGET_WAIT_S above 0")
		}
		if c.PoolLayout == "split" && (c.WorkersSmall < 1 || c.WorkersLarge < 1) {
			return Config{}, fmt.Errorf("ADMISSION=backlog with POOL_LAYOUT=split needs WORKER_COUNT_SMALL and WORKER_COUNT_LARGE")
		}
		if c.PoolLayout != "split" && c.Workers < 1 {
			return Config{}, fmt.Errorf("ADMISSION=backlog needs WORKER_COUNT")
		}
	}
	return c, nil
}

// Decision is the outcome for one job. Status 0 means accept.
type Decision struct {
	Status      int // 0, 422 or 429
	Code        string
	Message     string
	Details     string
	RetryAfterS int // set with 429
}

type Admitter struct {
	cfg     Config
	est     router.Estimates
	counter Counter
}

func New(cfg Config, est router.Estimates, counter Counter) *Admitter {
	return &Admitter{cfg: cfg, est: est, counter: counter}
}

// Check decides for a job routed to queue. It never writes anything.
func (a *Admitter) Check(ctx context.Context, queue string, inputBytes int64, format string) (Decision, error) {
	if a.cfg.Mode == "off" {
		return Decision{}, nil
	}
	if d := a.validate(inputBytes, format); d.Status != 0 {
		return d, nil
	}
	if a.cfg.Mode != "backlog" {
		return Decision{}, nil
	}
	return a.backlog(ctx, queue)
}

func overLimit(details string) Decision {
	return Decision{Status: http.StatusUnprocessableEntity, Code: "OVER_LIMIT", Message: "The job is over a format or size limit", Details: details}
}

func (a *Admitter) validate(inputBytes int64, format string) Decision {
	fe, ok := a.est.Formats[format]
	if !ok {
		return Decision{}
	}
	mib := float64(inputBytes) / (1 << 20)
	if format == "shp" {
		// out_ratio is fitted on the zipped output, so this is a lower bound on the
		// unzipped .shp/.dbf sizes; SHP_LIMIT_MODE=split-2gb is not built yet.
		if out := float64(inputBytes) * fe.OutRatio; out > ShpLimitBytes {
			return overLimit(fmt.Sprintf("predicted Shapefile output %.2f GB is over the 2 GB limit (SHP_LIMIT_MODE=split-2gb is not built)", out/(1<<30)))
		}
	}
	if mem := fe.MemMB.At(mib); mem > a.cfg.WorkerMemMB {
		return overLimit(fmt.Sprintf("predicted memory %.0f MiB is over the worker's %.0f MiB", mem, a.cfg.WorkerMemMB))
	}
	if disk := fe.DiskMB.At(mib); disk > a.cfg.WorkerDiskMB {
		return overLimit(fmt.Sprintf("predicted disk %.0f MiB is over the worker's %.0f MiB", disk, a.cfg.WorkerDiskMB))
	}
	return Decision{}
}

// pool returns the counters and the workers that serve a job sent to queue.
func (a *Admitter) pool(queue string) ([]string, int) {
	switch {
	case a.cfg.QueueLayout != "by-size":
		return []string{"jobs"}, a.cfg.Workers
	case a.cfg.PoolLayout == "split" && queue == "jobs-small":
		return []string{"jobs-small"}, a.cfg.WorkersSmall
	case a.cfg.PoolLayout == "split":
		return []string{"jobs-large"}, a.cfg.WorkersLarge
	default: // by-size, shared pool: the same workers drain both queues
		return []string{"jobs-small", "jobs-large"}, a.cfg.Workers
	}
}

// PredictedWaitS is queued work ÷ pool capacity, in wall seconds.
func (a *Admitter) PredictedWaitS(ctx context.Context, queue string) (float64, error) {
	counters, workers := a.pool(queue)
	var queued float64
	for _, c := range counters {
		w, err := a.counter.QueuedWork(ctx, c)
		if err != nil {
			return 0, err
		}
		queued += w
	}
	if workers < 1 {
		return 0, fmt.Errorf("admission: no workers configured for queue %s", queue)
	}
	return math.Max(queued, 0) * a.cfg.WorkFactor / float64(workers), nil
}

func (a *Admitter) backlog(ctx context.Context, queue string) (Decision, error) {
	wait, err := a.PredictedWaitS(ctx, queue)
	if err != nil {
		return Decision{}, err
	}
	if wait <= a.cfg.TargetWaitS {
		return Decision{}, nil
	}
	retry := int(math.Ceil(wait - a.cfg.TargetWaitS))
	return Decision{
		Status: http.StatusTooManyRequests, Code: "BACKLOG", RetryAfterS: max(retry, 1),
		Message: "The predicted wait is over the target; retry later",
		Details: fmt.Sprintf("predicted wait %.0f s is over the %.0f s target", wait, a.cfg.TargetWaitS),
	}, nil
}
