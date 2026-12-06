// Package jobstore is the only code that writes job records. Every status change goes
// through Store, so "who may write what, under which condition" lives in one place.
// Field names follow schemas/job-record.json.
package jobstore

import (
	"context"
	"errors"
	"time"
)

// CommitMode is the COMMIT_MODE knob (knobs.md).
type CommitMode string

const (
	// CommitBlind writes results unconditionally: the deliberately naive baseline.
	CommitBlind CommitMode = "blind"
	// CommitFenced commits (and fails) only if the attempt's epoch is still current, so a
	// stale attempt gets ErrStaleEpoch instead of overwriting the newest one.
	CommitFenced CommitMode = "fenced"
)

// Status values, as in schemas/job-record.json.
const (
	StatusSubmitted    = "SUBMITTED"
	StatusQueued       = "QUEUED"
	StatusRunning      = "RUNNING"
	StatusSucceeded    = "SUCCEEDED"
	StatusFailed       = "FAILED"
	StatusDeadLettered = "DEAD_LETTERED"
	StatusRejected     = "REJECTED"
)

// Attempt outcomes, as in schemas/job-record.json.
const (
	OutcomeSucceeded = "SUCCEEDED"
	OutcomeFailed    = "FAILED"
	OutcomeError     = "ERROR"
)

var (
	ErrAlreadyDone   = errors.New("jobstore: job already succeeded")
	ErrAlreadyFailed = errors.New("jobstore: job already failed permanently")
	ErrStaleEpoch    = errors.New("jobstore: epoch has moved on")
	ErrNotFound      = errors.New("jobstore: job not found")
	ErrJobExists     = errors.New("jobstore: job_id already exists")
)

type Store interface {
	Create(ctx context.Context, j Job) error                                                // status SUBMITTED; ErrJobExists if job_id exists
	MarkQueued(ctx context.Context, jobID, queue string, at time.Time) error                // status QUEUED, enqueued_at
	Claim(ctx context.Context, jobID, taskID string, at time.Time) (epoch int64, err error) // RUNNING, epoch+1; ErrAlreadyDone if SUCCEEDED, ErrAlreadyFailed if FAILED
	Heartbeat(ctx context.Context, jobID string, epoch int64, at time.Time) error           // ErrStaleEpoch if epoch moved
	Commit(ctx context.Context, jobID string, epoch int64, r Result) error                  // blind: unconditional; fenced: ErrStaleEpoch if epoch moved
	Fail(ctx context.Context, jobID string, epoch int64, code string, permanent bool) error // FAILED if permanent; fenced: ErrStaleEpoch if epoch moved or job SUCCEEDED
	Reject(ctx context.Context, j Job, code string) error                                   // REJECTED at admission
	Get(ctx context.Context, jobID string) (Job, error)

	// AddQueuedWork atomically adds deltaS seconds of predicted work to pool's counter (step
	// 7.1). The API adds a job's est_work_s when it enqueues the job; pool is the queue the
	// router picked (jobs, jobs-small, jobs-large). Workers never call it: Commit and a
	// permanent Fail subtract the job's est_work_s themselves, in the same transaction as the
	// terminal write, and only once per job.
	AddQueuedWork(ctx context.Context, pool string, deltaS float64) error
	// QueuedWork reads pool's counter: the predicted seconds of work enqueued and not yet
	// finished. 0 if nothing was ever enqueued there. Read by backlog admission (5.2) and
	// the backlog-work autoscaler (7.2).
	//
	// It counts running jobs as well as queued ones: a job's work leaves the counter only at
	// its terminal write, not when a worker starts it. It is in est_work_s units (predicted
	// conversion time, config/estimates.json); readers that need whole-job time apply their
	// own factor (about 1.8x on 1-vCPU workers, Phase 4). A pool is a queue name, so under
	// QUEUE_LAYOUT=by-size with a shared worker pool, the pool's backlog is
	// QueuedWork("jobs-small") + QueuedWork("jobs-large").
	QueuedWork(ctx context.Context, pool string) (float64, error)
}

// QueuedWorkKeyPrefix starts the job_id of each pool's counter item in the jobs table
// (queued_work#jobs-small). A job_id is a UUID and never contains '#', so the two can't
// collide; Get refuses these keys, and the counter items have no run_id, so the run_id GSI
// (and so tools/collect.py) never sees them.
const QueuedWorkKeyPrefix = "queued_work#"

// Job is one DynamoDB item in the jobs table.
type Job struct {
	JobID        string `dynamodbav:"job_id"`
	RunID        string `dynamodbav:"run_id"`
	OutputFormat string `dynamodbav:"output_format"`
	SizeClass    string `dynamodbav:"size_class"`
	Queue        string `dynamodbav:"queue,omitempty"`
	InputKey     string `dynamodbav:"input_key"`
	InputBytes   int64  `dynamodbav:"input_bytes"`
	// EstWorkS is the router's predicted work, added to the queue's counter at enqueue and
	// subtracted by the terminal write. WorkReleasedAt marks that subtract, so it happens once.
	EstWorkS       float64   `dynamodbav:"est_work_s,omitempty"`
	WorkReleasedAt time.Time `dynamodbav:"work_released_at"`

	Status string `dynamodbav:"status"`
	Epoch  int64  `dynamodbav:"epoch"`

	SubmittedAt    time.Time `dynamodbav:"submitted_at"`
	EnqueuedAt     time.Time `dynamodbav:"enqueued_at"`
	FirstStartedAt time.Time `dynamodbav:"first_started_at"`
	StartedAt      time.Time `dynamodbav:"started_at"`
	HeartbeatAt    time.Time `dynamodbav:"heartbeat_at"`
	CommittedAt    time.Time `dynamodbav:"committed_at"`
	DownloadMS     int64     `dynamodbav:"download_ms,omitempty"`
	ConvertMS      int64     `dynamodbav:"convert_ms,omitempty"`
	PackageMS      int64     `dynamodbav:"package_ms,omitempty"`
	UploadMS       int64     `dynamodbav:"upload_ms,omitempty"`

	OutputKey    string `dynamodbav:"output_key,omitempty"`
	OutputBytes  int64  `dynamodbav:"output_bytes,omitempty"`
	OutputSHA256 string `dynamodbav:"output_sha256,omitempty"`
	FeatureCount int64  `dynamodbav:"feature_count,omitempty"`
	ErrorCode    string `dynamodbav:"error_code,omitempty"`

	Attempts []Attempt `dynamodbav:"attempts,omitempty"`
}

// Attempt is one claim of a job. attempts[i] always holds epoch i+1, because the epoch
// increment and the append happen in the same UpdateItem.
type Attempt struct {
	Epoch      int64     `dynamodbav:"epoch"`
	TaskID     string    `dynamodbav:"task_id"`
	StartedAt  time.Time `dynamodbav:"started_at"`
	EndedAt    time.Time `dynamodbav:"ended_at"`
	Outcome    string    `dynamodbav:"outcome,omitempty"`
	ErrorCode  string    `dynamodbav:"error_code,omitempty"`
	PeakRSSMB  float64   `dynamodbav:"peak_rss_mb,omitempty"`
	CPUS       float64   `dynamodbav:"cpu_s,omitempty"`
	PeakDiskMB float64   `dynamodbav:"peak_disk_mb,omitempty"`
}

// Result is what a worker commits for a successful attempt.
type Result struct {
	OutputKey    string
	OutputBytes  int64
	OutputSHA256 string
	FeatureCount int64
	DownloadMS   int64
	ConvertMS    int64
	PackageMS    int64
	UploadMS     int64
	PeakRSSMB    float64
	CPUS         float64
	PeakDiskMB   float64
	CommittedAt  time.Time
}
