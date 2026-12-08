package jobs

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/AntonMenchaca/distributed-systems-geojson-converter/api/internal/admission"
	"github.com/AntonMenchaca/distributed-systems-geojson-converter/jobstore"
	"github.com/gin-gonic/gin"
)

func (f *fakeStore) Reject(_ context.Context, j jobstore.Job, code string) error {
	*f.log = append(*f.log, "reject:"+j.JobID+":"+code)
	f.jobs[j.JobID] = j
	return nil
}

type fixedAdmitter struct{ d admission.Decision }

func (a fixedAdmitter) Check(context.Context, string, int64, string) (admission.Decision, error) {
	return a.d, nil
}

func serverWithAdmitter(t *testing.T, d admission.Decision) (*gin.Engine, *fakeStore, *fakeQueue, *events) {
	t.Helper()
	log := &events{}
	store := &fakeStore{log: log, jobs: map[string]jobstore.Job{}}
	queue := &fakeQueue{log: log}
	h := New(Config{
		Store:   store,
		Queue:   queue,
		Catalog: mapCatalog{"dc": {Key: "datasets/dc.geojson", Bytes: 1_000_000}},
		Est:     loadEstimates(t),
		Layout:  "single",
		Admit:   fixedAdmitter{d},
		Logger:  slog.New(slog.NewJSONHandler(io.Discard, nil)),
	})
	r := gin.New()
	h.Register(r)
	return r, store, queue, log
}

func TestRejectedJobRecorded(t *testing.T) {
	for _, d := range []admission.Decision{
		{Status: http.StatusUnprocessableEntity, Code: "OVER_LIMIT", Message: "over"},
		{Status: http.StatusTooManyRequests, Code: "BACKLOG", Message: "busy", RetryAfterS: 300},
	} {
		r, store, queue, log := serverWithAdmitter(t, d)
		w := do(r, http.MethodPost, "/jobs", dcGPKG)
		if w.Code != d.Status || !strings.Contains(w.Body.String(), d.Code) {
			t.Fatalf("%s: status %d body %s", d.Code, w.Code, w.Body)
		}
		if len(*log) != 1 || !strings.HasPrefix((*log)[0], "reject:") || !strings.HasSuffix((*log)[0], ":"+d.Code) {
			t.Fatalf("%s: calls %v, want only reject (no create, no queued work, no send)", d.Code, *log)
		}
		if len(queue.sent) != 0 || len(store.jobs) != 1 {
			t.Fatalf("%s: sent %d messages, recorded %d jobs", d.Code, len(queue.sent), len(store.jobs))
		}
		for _, j := range store.jobs {
			if j.RunID != "local-x" || j.InputKey != "datasets/dc.geojson" {
				t.Fatalf("%s: rejected record %+v lacks run_id or input", d.Code, j)
			}
		}
		want := ""
		if d.RetryAfterS > 0 {
			want = "300"
		}
		if got := w.Header().Get("Retry-After"); got != want {
			t.Fatalf("%s: Retry-After %q, want %q", d.Code, got, want)
		}
	}
}

func TestAcceptedJobPassesAdmission(t *testing.T) {
	r, _, queue, _ := serverWithAdmitter(t, admission.Decision{})
	if w := do(r, http.MethodPost, "/jobs", dcGPKG); w.Code != http.StatusAccepted || len(queue.sent) != 1 {
		t.Fatalf("status %d, sent %d", w.Code, len(queue.sent))
	}
}
