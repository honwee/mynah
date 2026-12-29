package training

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Return one scripted row per QueryRow and record the bound parameters.
type testDB struct {
	t              *testing.T
	rows           []pgx.Row
	queries, execs []dbCall
}

type dbCall struct {
	sql  string
	args []any
}

func (c dbCall) check(t *testing.T, fragment string, args ...any) {
	t.Helper()
	compact := func(s string) string { return strings.Join(strings.Fields(s), "") }
	if !strings.Contains(compact(c.sql), compact(fragment)) || !reflect.DeepEqual(c.args, args) {
		t.Errorf("got %q with %#v, want SQL containing %q with %#v", c.sql, c.args, fragment, args)
	}
}

func newTestDB(t *testing.T, rows ...pgx.Row) *testDB {
	return &testDB{t: t, rows: rows}
}

func (db *testDB) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	db.t.Helper()
	i := len(db.queries)
	if i >= len(db.rows) {
		db.t.Fatalf("unexpected QueryRow %q with %v", sql, args)
	}
	db.queries = append(db.queries, dbCall{sql, args})
	return db.rows[i]
}

func (db *testDB) Query(_ context.Context, sql string, _ ...any) (pgx.Rows, error) {
	db.t.Fatalf("unexpected Query %q", sql)
	return nil, nil
}

func (db *testDB) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	db.execs = append(db.execs, dbCall{sql, args})
	return pgconn.CommandTag{}, nil
}

func (db *testDB) checkCalls(wantExecs int) {
	db.t.Helper()
	if len(db.queries) != len(db.rows) || len(db.execs) != wantExecs {
		db.t.Fatalf("got %d QueryRow and %d Exec calls, want %d and %d", len(db.queries), len(db.execs), len(db.rows), wantExecs)
	}
}

type testRow struct {
	values []any
	err    error
}

func row(values ...any) pgx.Row { return testRow{values: values} }

func (r testRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	if len(dest) != len(r.values) {
		return fmt.Errorf("Scan: got %d destinations for %d values", len(dest), len(r.values))
	}
	for i, v := range r.values {
		reflect.ValueOf(dest[i]).Elem().Set(reflect.ValueOf(v))
	}
	return nil
}

func serveJSON(t *testing.T, h http.HandlerFunc, req *http.Request, status int, wantMsg ...string) map[string]any {
	t.Helper()
	w := httptest.NewRecorder()
	h(w, req)
	var resp struct {
		Code *int
		Msg  string
		Data map[string]any
	}
	code := status
	if status == http.StatusOK {
		code = 0
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || w.Code != status || resp.Code == nil || *resp.Code != code {
		t.Fatalf("got HTTP %d %s, want HTTP %d with code %d", w.Code, w.Body, status, code)
	}
	if len(wantMsg) > 0 && resp.Msg != wantMsg[0] {
		t.Errorf("got message %q, want %q", resp.Msg, wantMsg[0])
	}
	for key, v := range resp.Data {
		s, _ := v.(string)
		if key == "source_path" || key == "consent" || key == "worker_job_id" || strings.Contains(s, "private-") {
			t.Errorf("private field returned: %s = %v", key, v)
		}
	}
	return resp.Data
}

func idRequest(method, id string) *http.Request {
	req := httptest.NewRequest(method, "/"+id, nil)
	req.SetPathValue("id", id)
	return req
}

type uploadPart struct {
	name, value, filename string
}

func uploadRequest(t *testing.T, name, consent, filename, video, motionRef string) *http.Request {
	t.Helper()
	var parts []uploadPart
	if filename != "" {
		parts = append(parts, uploadPart{"video", video, filename})
	}
	parts = append(parts, uploadPart{"name", name, ""})
	if consent != "" {
		parts = append(parts, uploadPart{"consent", consent, ""})
	}
	if motionRef != "" {
		parts = append(parts, uploadPart{"motion_ref", motionRef, ""})
	}
	return multipartRequest(t, parts...)
}

func multipartRequest(t *testing.T, parts ...uploadPart) *http.Request {
	t.Helper()
	var b bytes.Buffer
	m := multipart.NewWriter(&b)
	for _, p := range parts {
		if p.filename == "" {
			if err := m.WriteField(p.name, p.value); err != nil {
				t.Fatal(err)
			}
			continue
		}
		part, err := m.CreateFormFile(p.name, p.filename)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(part, p.value); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/", &b)
	req.Header.Set("Content-Type", m.FormDataContentType())
	return req
}

func checkEmptyUploadDir(t *testing.T, dir string) {
	t.Helper()
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Errorf("after rejection, upload directory = %v, %v, want empty", files, err)
	}
}

func checkRejectedUpload(t *testing.T, db *testDB, e *Extension) {
	t.Helper()
	db.checkCalls(0)
	checkEmptyUploadDir(t, e.uploadDir)
	if len(e.proc.wake) != 0 {
		t.Error("processor notified after rejection")
	}
}

func TestCreateValidation(t *testing.T) {
	for _, tc := range []struct {
		label, name, consent, filename, video string
	}{
		{"missing consent", "demo", "", "clip.mp4", "data"},
		{"blank consent", "demo", " \t", "clip.mp4", "data"},
		{"blank name", " \n", "yes", "clip.mp4", "data"},
		{"41 runes", strings.Repeat("舞", 41), "yes", "clip.mp4", "data"},
		{"missing video", "demo", "yes", "", ""},
		{"empty video", "demo", "yes", "clip.mp4", ""},
		{"invalid extension", "demo", "yes", "clip.mp4.txt", "data"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			db := newTestDB(t)
			e := &Extension{uploadDir: t.TempDir(), proc: newProcessor(db, nil, "")}
			req := uploadRequest(t, tc.name, tc.consent, tc.filename, tc.video, "")
			serveJSON(t, e.create(db), req, http.StatusBadRequest)
			checkRejectedUpload(t, db, e)
		})
	}
}

func TestCreateVideoParts(t *testing.T) {
	const duplicate = `duplicate "video" field`
	const tooLarge = "video exceeds 200MB"
	name := uploadPart{"name", "demo", ""}
	consent := uploadPart{"consent", "yes", ""}
	first := uploadPart{"video", "abc", "a.mp4"}
	second := uploadPart{"video", "def", "b.mp4"}
	empty := uploadPart{"video", "", "empty.mp4"}
	large := uploadPart{"video", "12345", "large.mp4"}
	for _, tc := range []struct {
		label  string
		parts  []uploadPart
		status int
		msg    string
	}{
		{"two videos", []uploadPart{name, consent, first, second}, http.StatusBadRequest, duplicate},
		{"empty first", []uploadPart{name, consent, empty, second}, http.StatusBadRequest, duplicate},
		{"empty second", []uploadPart{name, consent, first, empty}, http.StatusBadRequest, duplicate},
		{"metadata between videos", []uploadPart{first, name, consent, second}, http.StatusBadRequest, duplicate},
		{"one byte over", []uploadPart{large, name, consent}, http.StatusRequestEntityTooLarge, tooLarge},
		{"oversized before duplicate", []uploadPart{large, name, consent, second}, http.StatusRequestEntityTooLarge, tooLarge},
	} {
		t.Run(tc.label, func(t *testing.T) {
			db := newTestDB(t)
			e := &Extension{uploadDir: t.TempDir(), proc: newProcessor(db, nil, "")}
			req := multipartRequest(t, tc.parts...)
			serveJSON(t, e.createWithLimit(db, 4), req, tc.status, tc.msg)
			checkRejectedUpload(t, db, e)
		})
	}
}

func TestCreateInsertFailure(t *testing.T) {
	db := newTestDB(t, testRow{err: errors.New("insert failed")})
	e := &Extension{uploadDir: t.TempDir()}
	req := multipartRequest(t,
		uploadPart{"name", "demo", ""},
		uploadPart{"consent", "yes", ""},
		uploadPart{"video", "video", "clip.mp4"},
	)
	serveJSON(t, e.create(db), req, http.StatusInternalServerError)
	db.checkCalls(0)
	db.queries[0].check(t, "INSERT INTO training_jobs", "demo", "yes", "builtin:d9")
	checkEmptyUploadDir(t, e.uploadDir)
}

func TestCreate(t *testing.T) {
	const id int64 = 42
	const video = "\x00\xffvideo"
	for _, tc := range []struct {
		label, name, motionRef, wantRef string
	}{
		{"40 runes and default motion", strings.Repeat("舞", 40), "", "builtin:d9"},
		{"explicit motion", "demo", " asset:9 ", "asset:9"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			dir := t.TempDir()
			source := filepath.Join(dir, "42", "source.mp4")
			db := newTestDB(t, row(id), row(id, tc.name, "queued", source, "", 0, "", "", "yes",
				false, tc.wantRef, time.Time{}, time.Time{}))
			e := &Extension{uploadDir: dir, proc: newProcessor(db, nil, "")}
			req := uploadRequest(t, " "+tc.name+" ", " yes ", "clip.MOV", video, tc.motionRef)
			// The browser sends the video before name and consent. Accept it at the exact limit.
			data := serveJSON(t, e.createWithLimit(db, int64(len(video))), req, http.StatusOK)
			db.checkCalls(1)
			db.queries[0].check(t, "'queued'", tc.name, "yes", tc.wantRef)
			db.execs[0].check(t, "source_path=$2", id, source)
			db.queries[1].check(t, "FROM training_jobs", id)
			if data["id"] != float64(id) || data["status"] != "queued" || data["motion_ref"] != tc.wantRef {
				t.Errorf("created job = %v", data)
			}
			if b, err := os.ReadFile(source); err != nil || string(b) != video {
				t.Errorf("stored video = %q, %v, want %q", b, err, video)
			}
			if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
				t.Errorf("upload directory = %v, %v, want only job directory", files, err)
			}
		})
	}
}

func TestGetJob(t *testing.T) {
	const id int64 = 42
	db := newTestDB(t, row(id, "demo", "done", "/private-source.mp4", "/out", 100, "",
		"private-worker", "private-consent", true, "asset:9", time.Time{}, time.Time{}))
	data := serveJSON(t, (&Extension{}).get(db), idRequest("GET", "42"), http.StatusOK)
	db.checkCalls(0)
	db.queries[0].check(t, "FROM training_jobs", id)
	if data["id"] != float64(id) || data["artifact_path"] != "/out" || data["is_active"] != true {
		t.Errorf("job = %v", data)
	}
}

func TestSetActive(t *testing.T) {
	const id int64 = 42
	for _, tc := range []struct {
		status string
		row    pgx.Row
		code   int
	}{
		{"done", row("done"), http.StatusOK},
		{"queued", row("queued"), http.StatusBadRequest},
		{"running", row("running"), http.StatusBadRequest},
		{"failed", row("failed"), http.StatusBadRequest},
		{"canceled", row("canceled"), http.StatusBadRequest},
		{"missing", testRow{err: pgx.ErrNoRows}, http.StatusNotFound},
	} {
		t.Run(tc.status, func(t *testing.T) {
			db := newTestDB(t, tc.row)
			data := serveJSON(t, (&Extension{}).setActive(db), idRequest("POST", "42"), tc.code)
			if tc.code == http.StatusOK {
				db.checkCalls(1)
				db.execs[0].check(t, "is_active = (id = $1)", id)
				if data["active"] != float64(id) {
					t.Errorf("activation = %v", data)
				}
			} else {
				db.checkCalls(0)
			}
			db.queries[0].check(t, "SELECT status", id)
		})
	}
}

func TestDelete(t *testing.T) {
	const id int64 = 42
	for _, tc := range []struct {
		status, action string
	}{
		{"queued", "canceled"},
		{"running", "canceled"},
		{"done", "deleted"},
		{"failed", "deleted"},
		{"canceled", "deleted"},
	} {
		t.Run(tc.status, func(t *testing.T) {
			db := newTestDB(t, row(tc.status))
			e := &Extension{uploadDir: t.TempDir()}
			dir := filepath.Join(e.uploadDir, "42")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			source := filepath.Join(dir, "source.mp4")
			if err := os.WriteFile(source, []byte("video"), 0o600); err != nil {
				t.Fatal(err)
			}
			data := serveJSON(t, e.del(db), idRequest("DELETE", "42"), http.StatusOK)
			db.checkCalls(1)
			db.queries[0].check(t, "SELECT status", id)
			if data[tc.action] != float64(id) {
				t.Errorf("delete response = %v, want %s = %d", data, tc.action, id)
			}
			if tc.action == "canceled" {
				db.execs[0].check(t, "SET status='canceled'", id)
				if b, err := os.ReadFile(source); err != nil || string(b) != "video" {
					t.Errorf("video after cancellation = %q, %v", b, err)
				}
			} else {
				db.execs[0].check(t, "DELETE FROM training_jobs", id)
				if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("stat upload directory after deletion = %v, want not found", err)
				}
			}
		})
	}
}

func TestResolvePortrait(t *testing.T) {
	t.Run("nil DB", func(t *testing.T) {
		if got := ResolvePortrait(t.Context(), nil, "trained:42"); got != "" {
			t.Errorf("got %q without a database", got)
		}
	})
	for _, id := range []string{"default", "42", "trained:", "trained:abc", "trained:0", "trained:-1", "trained:9223372036854775808"} {
		t.Run(id, func(t *testing.T) {
			db := newTestDB(t)
			if got := ResolvePortrait(t.Context(), db, id); got != "" {
				t.Errorf("got %q for invalid ID %q", got, id)
			}
			db.checkCalls(0)
		})
	}

	artifact, asDir := t.TempDir(), t.TempDir()
	portrait := filepath.Join(artifact, "portrait.jpg")
	if err := os.WriteFile(portrait, []byte("image"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(asDir, "portrait.jpg"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		row  pgx.Row
		want string
	}{
		{"completed", row(artifact, "done"), portrait},
		{"unfinished", row(artifact, "running"), ""},
		{"empty artifact", row("", "done"), ""},
		{"missing portrait", row(t.TempDir(), "done"), ""},
		{"portrait is directory", row(asDir, "done"), ""},
		{"missing job", testRow{err: pgx.ErrNoRows}, ""},
		{"query failure", testRow{err: errors.New("database unavailable")}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newTestDB(t, tc.row)
			got := ResolvePortrait(t.Context(), db, " trained:42 ")
			db.checkCalls(0)
			db.queries[0].check(t, "artifact_path, status", int64(42))
			if got != tc.want {
				t.Errorf("ResolvePortrait = %q, want %q", got, tc.want)
			}
		})
	}
}
