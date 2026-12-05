// Command autoscaler sets each worker pool's ECS desired count from SCALER's signal (step
// 7.2). It runs as one small task; every SCALER_INTERVAL_S it reads the signal, decides, calls
// ecs:UpdateService and writes the decision to scaling.csv. See internal/scale.
package main

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/AntonMenchaca/distributed-systems-geojson-converter/autoscaler/internal/awsx"
	"github.com/AntonMenchaca/distributed-systems-geojson-converter/autoscaler/internal/scale"
	"github.com/AntonMenchaca/distributed-systems-geojson-converter/jobstore"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
)

// config is everything the autoscaler reads from the environment. Knobs are validated here:
// an unknown value is a startup error, never a silent default (knobs.md).
type config struct {
	Mode     scale.Mode     // SCALER
	Cooldown scale.Cooldown // SCALER_COOLDOWN
	Limits   scale.Limits   // SCALER_MIN, SCALER_MAX, SCALER_TARGET
	DrainS   float64        // SCALER_DRAIN_S (backlog-work)
	Interval time.Duration  // SCALER_INTERVAL_S (wiring; 10 s)
	Pools    []scale.Pool   // SCALER_POOLS (wiring, from Terraform)

	ECSMode   string            // ECS_MODE: aws, or log (local: fake ECS that only logs)
	Cluster   string            // ECS_CLUSTER (ECS_MODE=aws, and cpu/memory)
	LogStart  int               // ECS_LOG_INITIAL: ECS_MODE=log's starting task count
	JobsTable string            // JOBS_TABLE (backlog-work)
	QueueURLs map[string]string // QUEUE_URL_JOBS[_SMALL|_LARGE] by queue name (backlog-msgs)
	Bucket    string            // BUCKET: where scaling/<started>-<host>.csv is copied; "" = local file only
	S3Path    bool              // S3_FORCE_PATH_STYLE (LocalStack)
	CSVPath   string            // SCALING_CSV: the local copy
}

func loadConfig(getenv func(string) string) (config, error) {
	or := func(k, def string) string {
		if v := getenv(k); v != "" {
			return v
		}
		return def
	}
	num := func(k, def string) (float64, error) {
		v := or(k, def)
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return 0, fmt.Errorf("%s=%q: want a number", k, v)
		}
		return f, nil
	}
	whole := func(k, def string) (int, error) {
		v := or(k, def)
		n, err := strconv.Atoi(v)
		if err != nil {
			return 0, fmt.Errorf("%s=%q: want a whole number", k, v)
		}
		return n, nil
	}

	var cfg config
	var err error
	if cfg.Mode, err = scale.ParseMode(or("SCALER", "fixed")); err != nil {
		return config{}, err
	}
	if !cfg.Mode.Active() {
		return cfg, nil // fixed / native: nothing else is read
	}
	if cfg.Cooldown, err = scale.ParseCooldown(or("SCALER_COOLDOWN", "none")); err != nil {
		return config{}, err
	}
	if cfg.Limits.Min, err = whole("SCALER_MIN", "1"); err != nil {
		return config{}, err
	}
	if cfg.Limits.Max, err = whole("SCALER_MAX", "12"); err != nil {
		return config{}, err
	}
	if cfg.Limits.Target, err = num("SCALER_TARGET", strconv.FormatFloat(scale.DefaultTarget(cfg.Mode), 'f', -1, 64)); err != nil {
		return config{}, err
	}
	if err := cfg.Limits.Validate(); err != nil {
		return config{}, err
	}
	if cfg.DrainS, err = num("SCALER_DRAIN_S", "300"); err != nil {
		return config{}, err
	}
	if !(cfg.DrainS > 0) {
		return config{}, fmt.Errorf("SCALER_DRAIN_S=%v: want > 0", cfg.DrainS)
	}
	interval, err := num("SCALER_INTERVAL_S", "10")
	if err != nil {
		return config{}, err
	}
	if !(interval > 0) {
		return config{}, fmt.Errorf("SCALER_INTERVAL_S=%v: want > 0", interval)
	}
	cfg.Interval = time.Duration(interval * float64(time.Second))
	if cfg.Pools, err = scale.ParsePools(getenv("SCALER_POOLS")); err != nil {
		return config{}, err
	}

	cfg.ECSMode = or("ECS_MODE", "aws")
	cfg.Cluster = getenv("ECS_CLUSTER")
	switch cfg.ECSMode {
	case "aws":
		if cfg.Cluster == "" {
			return config{}, fmt.Errorf("ECS_CLUSTER is required with ECS_MODE=aws")
		}
	case "log":
		if cfg.LogStart, err = whole("ECS_LOG_INITIAL", strconv.Itoa(cfg.Limits.Min)); err != nil {
			return config{}, err
		}
	default:
		return config{}, fmt.Errorf("ECS_MODE=%q: want aws or log", cfg.ECSMode)
	}

	switch cfg.Mode {
	case scale.ModeCPU, scale.ModeMemory:
		if cfg.Cluster == "" {
			return config{}, fmt.Errorf("ECS_CLUSTER is required with SCALER=%s (Container Insights dimension)", cfg.Mode)
		}
	case scale.ModeBacklogWork:
		if cfg.JobsTable = getenv("JOBS_TABLE"); cfg.JobsTable == "" {
			return config{}, fmt.Errorf("JOBS_TABLE is required with SCALER=backlog-work")
		}
	case scale.ModeBacklogMsgs:
		cfg.QueueURLs = map[string]string{}
		for _, p := range cfg.Pools {
			for _, q := range p.Queues {
				key := "QUEUE_URL_" + strings.ToUpper(strings.ReplaceAll(q, "-", "_"))
				url := getenv(key)
				if url == "" {
					return config{}, fmt.Errorf("%s is required: pool %s reads queue %s", key, p.Name, q)
				}
				cfg.QueueURLs[q] = url
			}
		}
	}
	cfg.Bucket = getenv("BUCKET")
	cfg.S3Path = getenv("S3_FORCE_PATH_STYLE") == "true"
	cfg.CSVPath = or("SCALING_CSV", "scaling.csv")
	return cfg, nil
}

// csvKey is the S3 key of this process's scaling.csv. One file per autoscaler start (the
// host name keeps two starts in the same second apart), so a restarted task never overwrites
// the rows of the one before; tools/collect.py joins every file under scaling/ and keeps a
// run's time window.
func csvKey(started time.Time, host string) string {
	return "scaling/" + started.UTC().Format("20060102T150405Z") + "-" + host + ".csv"
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	ctl := &scale.Controller{Mode: cfg.Mode, Pools: cfg.Pools, Limits: cfg.Limits, Cooldown: cfg.Cooldown,
		Now: time.Now, Logger: logger}
	if !cfg.Mode.Active() {
		_ = ctl.Run(ctx, time.Second)
		return
	}

	// Credentials, region and (locally) AWS_ENDPOINT_URL[_<SERVICE>] come from the environment.
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		log.Fatalf("loading AWS config: %v", err)
	}
	switch cfg.Mode {
	case scale.ModeCPU, scale.ModeMemory:
		ctl.Signal = scale.Insights{Metric: string(cfg.Mode), Source: awsx.Insights{
			Client: cloudwatch.NewFromConfig(awsCfg), Cluster: cfg.Cluster, Now: time.Now}}
	case scale.ModeBacklogMsgs:
		ctl.Signal = scale.BacklogMsgs{Queues: awsx.SQSDepth{Client: sqs.NewFromConfig(awsCfg), URLs: cfg.QueueURLs}}
	case scale.ModeBacklogWork:
		// The counter is only read, so COMMIT_MODE does not matter here.
		store := jobstore.NewDynamoStore(dynamodb.NewFromConfig(awsCfg), cfg.JobsTable, jobstore.CommitBlind)
		ctl.Signal = scale.BacklogWork{Work: store, DrainS: cfg.DrainS}
	}
	if cfg.ECSMode == "log" {
		ctl.Services = &awsx.LogECS{Initial: cfg.LogStart, Logger: logger}
	} else {
		ctl.Services = awsx.ECS{Client: ecs.NewFromConfig(awsCfg), Cluster: cfg.Cluster}
	}
	rec := &scale.CSVRecorder{Path: cfg.CSVPath}
	key := ""
	if cfg.Bucket != "" {
		host, _ := os.Hostname()
		key = csvKey(time.Now(), cmp.Or(host, "autoscaler"))
		rec.Upload = awsx.Uploader{Client: s3.NewFromConfig(awsCfg, func(o *s3.Options) { o.UsePathStyle = cfg.S3Path }),
			Bucket: cfg.Bucket, Key: key}.Upload
	}
	ctl.Rec = rec

	logger.Info("starting autoscaler", "scaler", string(cfg.Mode), "cooldown", fmt.Sprintf("%+v", cfg.Cooldown),
		"min", cfg.Limits.Min, "max", cfg.Limits.Max, "target", cfg.Limits.Target, "drain_s", cfg.DrainS,
		"interval", cfg.Interval.String(), "pools", fmt.Sprintf("%+v", cfg.Pools), "ecs_mode", cfg.ECSMode,
		"cluster", cfg.Cluster, "scaling_csv", cfg.CSVPath, "s3_key", key)
	_ = ctl.Run(ctx, cfg.Interval)
	// One last copy, in case the final tick's upload was cut short by the stop signal.
	flushCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := rec.Flush(flushCtx); err != nil {
		logger.Error("final scaling.csv upload", "error", err.Error())
	}
}
