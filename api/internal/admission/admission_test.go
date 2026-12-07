package admission

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/AntonMenchaca/distributed-systems-geojson-converter/api/internal/router"
)

type fakeCounter map[string]float64

func (f fakeCounter) QueuedWork(_ context.Context, pool string) (float64, error) { return f[pool], nil }

// est: work 0.06 s/MiB, memory 100 + 0.3 MiB per MiB, disk 2 MiB per MiB, Shapefile out_ratio 0.3.
func est() router.Estimates {
	f := router.FormatEstimate{WorkS: router.Model{0, 0.06}, MemMB: router.Model{100, 0.3}, DiskMB: router.Model{0, 2}, OutRatio: 0.3}
	shp := f
	return router.Estimates{Formats: map[string]router.FormatEstimate{"gpkg": f, "fgdb": f, "shp": shp}}
}

func cfg(mode string) Config {
	return Config{Mode: mode, QueueLayout: "single", PoolLayout: "shared", Workers: 4,
		WorkerMemMB: 4096, WorkerDiskMB: 20 * 1024, TargetWaitS: 600, WorkFactor: 1.8}
}

const gib = int64(1) << 30

func TestValidateRejects3GBShapefileWithoutSplit(t *testing.T) {
	e := est()
	f := e.Formats["shp"]
	f.OutRatio = 1.0 // a 3 GB input predicts a 3 GB Shapefile
	e.Formats["shp"] = f
	a := New(cfg("validate"), e, fakeCounter{})
	d, err := a.Check(context.Background(), "jobs", 3*gib, "shp")
	if err != nil || d.Status != http.StatusUnprocessableEntity || d.Code != "OVER_LIMIT" || !strings.Contains(d.Details, "2 GB") {
		t.Fatalf("got %+v, %v; want 422 OVER_LIMIT naming the 2 GB limit", d, err)
	}
	// The same input to GeoPackage has no 2 GB limit (and fits the worker), so it's accepted.
	if d, _ := a.Check(context.Background(), "jobs", 3*gib, "gpkg"); d.Status != 0 {
		t.Fatalf("gpkg rejected: %+v", d)
	}
}

func TestValidateRejectsJobsOverTheWorkerSize(t *testing.T) {
	a := New(cfg("validate"), est(), fakeCounter{})
	// memory 100 + 0.3 × 20480 MiB ≈ 6244 MiB > 4096
	if d, _ := a.Check(context.Background(), "jobs", 20*gib, "gpkg"); d.Status != 422 || !strings.Contains(d.Details, "memory") {
		t.Fatalf("got %+v, want 422 for memory", d)
	}
	c := cfg("validate")
	c.WorkerMemMB = 1 << 20 // plenty of memory: now disk (2 × 12288 MiB > 20480) decides
	if d, _ := New(c, est(), fakeCounter{}).Check(context.Background(), "jobs", 12*gib, "gpkg"); d.Status != 422 || !strings.Contains(d.Details, "disk") {
		t.Fatalf("got %+v, want 422 for disk", d)
	}
}

func TestBacklogReturns429WithRetryAfter(t *testing.T) {
	// 2000 s of queued work × 1.8 ÷ 4 workers = 900 s predicted wait, 300 s over the target.
	a := New(cfg("backlog"), est(), fakeCounter{"jobs": 2000})
	d, err := a.Check(context.Background(), "jobs", 1<<20, "gpkg")
	if err != nil || d.Status != http.StatusTooManyRequests || d.Code != "BACKLOG" || d.RetryAfterS != 300 {
		t.Fatalf("got %+v, %v; want 429 BACKLOG with Retry-After 300", d, err)
	}
	// 1000 s × 1.8 ÷ 4 = 450 s: under the target, accepted.
	if d, _ := New(cfg("backlog"), est(), fakeCounter{"jobs": 1000}).Check(context.Background(), "jobs", 1<<20, "gpkg"); d.Status != 0 {
		t.Fatalf("accepted job rejected: %+v", d)
	}
}

func TestBacklogStillValidates(t *testing.T) {
	a := New(cfg("backlog"), est(), fakeCounter{})
	if d, _ := a.Check(context.Background(), "jobs", 20*gib, "gpkg"); d.Status != 422 {
		t.Fatalf("got %+v, want the validate check under backlog", d)
	}
}

func TestOffAcceptsEverything(t *testing.T) {
	a := New(cfg("off"), est(), fakeCounter{"jobs": 1e9})
	if d, _ := a.Check(context.Background(), "jobs", 100*gib, "shp"); d.Status != 0 {
		t.Fatalf("off rejected: %+v", d)
	}
}

func TestPoolsPickTheirCounters(t *testing.T) {
	counts := fakeCounter{"jobs": 1, "jobs-small": 100, "jobs-large": 1000}
	shared := cfg("backlog")
	shared.QueueLayout = "by-size"
	// shared pool: both queues' work over the same 4 workers
	if w, _ := New(shared, est(), counts).PredictedWaitS(context.Background(), "jobs-small"); w != 1100*1.8/4 {
		t.Fatalf("shared by-size wait %v, want both counters summed", w)
	}
	split := shared
	split.PoolLayout, split.WorkersSmall, split.WorkersLarge = "split", 2, 2
	if w, _ := New(split, est(), counts).PredictedWaitS(context.Background(), "jobs-small"); w != 100*1.8/2 {
		t.Fatalf("split small wait %v, want only jobs-small over 2 workers", w)
	}
	if w, _ := New(split, est(), counts).PredictedWaitS(context.Background(), "jobs-large"); w != 1000*1.8/2 {
		t.Fatalf("split large wait %v, want only jobs-large over 2 workers", w)
	}
}

func TestFromEnv(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if c, err := FromEnv(env(nil)); err != nil || c.Mode != "off" || c.TargetWaitS != 600 || c.WorkFactor != 1.8 {
		t.Fatalf("defaults %+v, %v", c, err)
	}
	if _, err := FromEnv(env(map[string]string{"ADMISSION": "maybe"})); err == nil {
		t.Fatal("unknown mode accepted")
	}
	if _, err := FromEnv(env(map[string]string{"ADMISSION": "validate"})); err == nil {
		t.Fatal("validate without worker size accepted")
	}
	c, err := FromEnv(env(map[string]string{"ADMISSION": "backlog", "WORKER_COUNT": "4", "WORKER_MEMORY_MB": "4096", "WORKER_DISK_GB": "20"}))
	if err != nil || c.Workers != 4 || c.WorkerDiskMB != 20*1024 {
		t.Fatalf("backlog config %+v, %v", c, err)
	}
}
