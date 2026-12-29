package motion

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"strings"
	"testing"
)

type workerReply struct {
	request string
	code    int
	body    string
	payload map[string]any
}

type fakeWorker struct {
	t       *testing.T
	replies []workerReply
}

func (f *fakeWorker) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Body != nil {
		defer r.Body.Close()
	}
	got := r.Method + " " + r.URL.RequestURI()
	if len(f.replies) == 0 {
		f.t.Fatalf("unexpected worker request %s", got)
	}
	reply := f.replies[0]
	f.replies = f.replies[1:]
	if got != reply.request {
		f.t.Fatalf("worker request = %s, want %s", got, reply.request)
	}
	if reply.payload != nil {
		if ct := r.Header.Get("Content-Type"); ct != "application/json" || r.Body == nil {
			f.t.Fatalf("expected JSON request body, got Content-Type %q", ct)
		}
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || !maps.Equal(payload, reply.payload) {
			f.t.Fatalf("worker payload = %v, %v, want %v", payload, err, reply.payload)
		}
	}
	return &http.Response{StatusCode: reply.code, Body: io.NopCloser(strings.NewReader(reply.body))}, nil
}

func workerClient(t *testing.T, replies ...workerReply) *http.Client {
	t.Helper()
	f := &fakeWorker{t: t, replies: replies}
	t.Cleanup(func() {
		if len(f.replies) != 0 {
			t.Errorf("missing worker request %s", f.replies[0].request)
		}
	})
	return &http.Client{Transport: f}
}

func TestExtractWorker(t *testing.T) {
	asset := Asset{ID: 17, Name: "nod", SourcePath: "/uploads/motion.mp4"}
	submit := workerReply{"POST /extract", 200, `{"job_id":"worker-7"}`, map[string]any{
		"asset_id": float64(asset.ID), "name": asset.Name, "video_path": asset.SourcePath,
	}}
	t.Run("canceled before status", func(t *testing.T) {
		db := newTestDB(t, row("canceled"))
		h := workerClient(t, submit)
		newProcessor(db, h, "https://worker.invalid").extract(t.Context(), &asset)
		db.checkCalls(1)
		db.queries[0].check(t, "SELECT status", asset.ID)
		db.execs[0].check(t, "worker_job_id", asset.ID, "worker-7")
	})

	// Return a terminal status immediately so extract never waits for a poll.
	const stats = `{"custom":{"values":[0.20,true,null]},"count":9007199254740993}`
	for _, tc := range []struct {
		name, body string
		progress   int
		status     string
		result     []any
	}{
		{"done", `{"status":"done","progress":120,"pkl_path":"/out/nod.pkl","n_frames":89,"stats":` + stats + `}`,
			100, "done", []any{asset.ID, "/out/nod.pkl", []byte(stats), 89}},
		{"omitted stats", `{"status":"done","progress":100,"pkl_path":"/out/nod.pkl","n_frames":18}`,
			100, "done", []any{asset.ID, "/out/nod.pkl", []byte("{}"), 18}},
		{"failed", `{"status":"failed","progress":-1,"error":"no face"}`,
			0, "failed", []any{asset.ID, "no face"}},
		{"failed without detail", `{"status":"failed","progress":37}`,
			37, "failed", []any{asset.ID, "extraction failed"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newTestDB(t, row("extracting"))
			h := workerClient(t, submit, workerReply{"GET /extract/status/worker-7", 200, tc.body, nil})
			newProcessor(db, h, "https://worker.invalid").extract(t.Context(), &asset)
			db.checkCalls(3)
			db.queries[0].check(t, "SELECT status", asset.ID)
			db.execs[0].check(t, "worker_job_id", asset.ID, "worker-7")
			db.execs[1].check(t, "SET progress", asset.ID, tc.progress)
			db.execs[2].check(t, "SET status='"+tc.status+"'", tc.result...)
		})
	}
}

func TestSubmitErrors(t *testing.T) {
	for _, tc := range []struct {
		name       string
		code       int
		body, want string
	}{
		{"missing ID", 200, `{}`, "no job_id"},
		{"malformed JSON", 200, `{`, "no job_id"},
		{"non-200", 503, `{"job_id":"ignored","error":"busy"}`, "busy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := workerClient(t, workerReply{"POST /extract", tc.code, tc.body, nil})
			id, err := newProcessor(nil, h, "https://worker.invalid").submit(t.Context(), &Asset{})
			if id != "" || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("submit = %q, %v, want empty ID and error containing %q", id, err, tc.want)
			}
		})
	}
}

func TestStatusErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		code int
		body string
	}{
		{"malformed JSON", 200, `{`},
		{"non-200", 502, `{"status":"done"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := workerClient(t, workerReply{"GET /extract/status/worker-7", tc.code, tc.body, nil})
			st, err := newProcessor(nil, h, "https://worker.invalid").status(t.Context(), "worker-7")
			if st != nil || err == nil {
				t.Fatalf("status = %+v, %v, want nil status and an error", st, err)
			}
		})
	}
}
