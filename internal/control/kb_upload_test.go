package control

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"mynah/internal/knowledge"
)

type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

type countingReader struct {
	io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.Reader.Read(p)
	c.n += int64(n)
	return n, err
}

// docUploadRequest streams a "file" part and an unrelated "extra" file part,
// both zero-filled. Optionally pad the body after the final multipart boundary.
func docUploadRequest(t *testing.T, fileSize, extraSize, padTo int64) (*http.Request, *countingReader) {
	t.Helper()
	var b bytes.Buffer
	var body []io.Reader
	m := multipart.NewWriter(&b)
	for _, p := range []struct {
		field string
		size  int64
	}{{"file", fileSize}, {"extra", extraSize}} {
		if _, err := m.CreateFormFile(p.field, "doc.txt"); err != nil {
			t.Fatal(err)
		}
		body = append(body, strings.NewReader(b.String()), io.LimitReader(zeros{}, p.size))
		padTo -= int64(b.Len()) + p.size
		b.Reset()
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	body = append(body, &b)
	if padTo > int64(b.Len()) {
		body = append(body, io.LimitReader(zeros{}, padTo-int64(b.Len())))
	}
	counter := &countingReader{Reader: io.MultiReader(body...)}
	req := httptest.NewRequest("POST", "/api/v1/kb/1/documents", counter)
	req.Header.Set("Content-Type", m.FormDataContentType())
	return req, counter
}

func TestParseDocUploadLimitsBody(t *testing.T) {
	const limit = 11 << 20
	for _, tc := range []struct {
		name               string
		file, extra, padTo int64
		wantOK             bool
		wantStatus         int
	}{
		{"file and body at the limit", knowledge.MaxUploadBytes, 0, limit, true, http.StatusOK},
		{"oversized file", 2 * knowledge.MaxUploadBytes, 0, 0, false, http.StatusRequestEntityTooLarge},
		// Small enough to pass the per-file check: only the body cap catches it.
		{"oversized extra part", 1, 2 * knowledge.MaxUploadBytes, 0, false, http.StatusRequestEntityTooLarge},
		{"one byte over in epilogue", 1, knowledge.MaxUploadBytes, limit + 1, false, http.StatusRequestEntityTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			t.Setenv("TMPDIR", tmp)
			req, body := docUploadRequest(t, tc.file, tc.extra, tc.padTo)
			rec := httptest.NewRecorder()
			if got := parseDocUpload(rec, req); got != tc.wantOK || rec.Code != tc.wantStatus {
				t.Fatalf("parseDocUpload = %t, HTTP %d %s, want %t, HTTP %d", got, rec.Code, rec.Body, tc.wantOK, tc.wantStatus)
			}
			wantRead := int64(limit + 1)
			if tc.wantOK {
				req.MultipartForm.RemoveAll()
				wantRead = limit
			}
			if body.n != wantRead {
				t.Errorf("read %d body bytes, want %d", body.n, wantRead)
			}
			if files, err := os.ReadDir(tmp); err != nil || len(files) != 0 {
				t.Errorf("temp directory = %v, %v, want empty", files, err)
			}
		})
	}
}

func TestParseDocUploadMalformedForm(t *testing.T) {
	req := httptest.NewRequest("POST", "/api/v1/kb/1/documents", strings.NewReader("not multipart"))
	rec := httptest.NewRecorder()
	if parseDocUpload(rec, req) || rec.Code != http.StatusBadRequest {
		t.Fatalf("got HTTP %d %s, want HTTP 400", rec.Code, rec.Body)
	}
}
