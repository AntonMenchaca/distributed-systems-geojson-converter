package main

import (
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestFixedAndNativeNeedNothingElse(t *testing.T) {
	for _, m := range []string{"", "fixed", "native"} {
		cfg, err := loadConfig(env(map[string]string{"SCALER": m}))
		if err != nil || cfg.Mode.Active() {
			t.Fatalf("%q: %+v %v", m, cfg, err)
		}
	}
}

func TestBacklogWorkConfig(t *testing.T) {
	cfg, err := loadConfig(env(map[string]string{
		"SCALER": "backlog-work", "SCALER_COOLDOWN": "out=60,in=180,band=0.1", "SCALER_MAX": "8", "SCALER_DRAIN_S": "120",
		"SCALER_POOLS": "worker:gc-anton-worker:jobs", "ECS_CLUSTER": "gc-anton-cluster", "JOBS_TABLE": "gc-anton-jobs",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Limits.Min != 1 || cfg.Limits.Max != 8 || cfg.Limits.Target != 1 || cfg.DrainS != 120 || cfg.Interval != 10*time.Second ||
		cfg.Cooldown.In != 180*time.Second || cfg.ECSMode != "aws" || cfg.CSVPath != "scaling.csv" {
		t.Fatalf("%+v", cfg)
	}
}

func TestBacklogMsgsNeedsEveryPoolQueueURL(t *testing.T) {
	base := map[string]string{"SCALER": "backlog-msgs", "ECS_MODE": "log",
		"SCALER_POOLS": "worker-small:s:jobs-small,worker-large:l:jobs-large", "QUEUE_URL_JOBS_SMALL": "http://q/small"}
	if _, err := loadConfig(env(base)); err == nil || !strings.Contains(err.Error(), "QUEUE_URL_JOBS_LARGE") {
		t.Fatalf("missing large URL: %v", err)
	}
	base["QUEUE_URL_JOBS_LARGE"] = "http://q/large"
	cfg, err := loadConfig(env(base))
	if err != nil || cfg.QueueURLs["jobs-large"] != "http://q/large" || cfg.Limits.Target != 4 || cfg.LogStart != 1 {
		t.Fatalf("%+v %v", cfg, err)
	}
}

func TestBadValuesAreStartupErrors(t *testing.T) {
	ok := map[string]string{"SCALER": "cpu", "SCALER_POOLS": "worker:svc:jobs", "ECS_CLUSTER": "c"}
	if _, err := loadConfig(env(ok)); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{
		"SCALER": "backlog", "SCALER_COOLDOWN": "out=60", "SCALER_MIN": "0", "SCALER_MAX": "x", "SCALER_TARGET": "0",
		"SCALER_DRAIN_S": "-1", "SCALER_INTERVAL_S": "0", "SCALER_POOLS": "bad", "ECS_MODE": "dry", "ECS_CLUSTER": "",
	} {
		m := map[string]string{}
		for a, b := range ok {
			m[a] = b
		}
		m[k] = v
		if _, err := loadConfig(env(m)); err == nil {
			t.Errorf("%s=%q accepted", k, v)
		}
	}
	if _, err := loadConfig(env(map[string]string{"SCALER": "backlog-work", "SCALER_POOLS": "w:s:jobs", "ECS_MODE": "log"})); err == nil {
		t.Error("backlog-work without JOBS_TABLE accepted")
	}
}

func TestCSVKey(t *testing.T) {
	if k := csvKey(time.Date(2026, 12, 5, 10, 1, 2, 0, time.UTC), "ip-10-0-1-5"); k != "scaling/20261205T100102Z-ip-10-0-1-5.csv" {
		t.Fatal(k)
	}
}
