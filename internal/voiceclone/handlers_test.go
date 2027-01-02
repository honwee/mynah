package voiceclone

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func testBase() string { return "https://tts.invalid" }

type ttsReply struct {
	request, contentType, body string
	check                      func(*http.Request)
}

type fakeTTS struct {
	t       *testing.T
	replies []ttsReply
}

func (f *fakeTTS) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Body != nil {
		defer r.Body.Close()
	}
	got := r.Method + " " + r.URL.RequestURI()
	if len(f.replies) == 0 {
		f.t.Fatalf("unexpected upstream request %s", got)
	}
	reply := f.replies[0]
	f.replies = f.replies[1:]
	if got != reply.request {
		f.t.Fatalf("upstream request = %s, want %s", got, reply.request)
	}
	if reply.check != nil {
		reply.check(r)
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {reply.contentType}},
		Body:       io.NopCloser(strings.NewReader(reply.body)),
	}, nil
}

func testExtension(t *testing.T, replies ...ttsReply) *Extension {
	f := &fakeTTS{t: t, replies: replies}
	t.Cleanup(func() {
		if len(f.replies) > 0 {
			t.Errorf("missing upstream request %s", f.replies[0].request)
		}
	})
	return &Extension{http: &http.Client{Transport: f}, ffmpeg: ""}
}

func serveJSON(t *testing.T, handler http.HandlerFunc, req *http.Request, status int) map[string]string {
	t.Helper()
	w := httptest.NewRecorder()
	handler(w, req)
	var resp struct {
		Code *int
		Data map[string]string
	}
	code := status
	if status == http.StatusOK {
		code = 0
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || w.Code != status || resp.Code == nil || *resp.Code != code {
		t.Fatalf("got HTTP %d %s, want HTTP %d with code %d", w.Code, w.Body, status, code)
	}
	return resp.Data
}

type uploadClip struct {
	filename, data string
}

func uploadRequest(t *testing.T, name, consent string, clips ...string) *http.Request {
	t.Helper()
	named := make([]uploadClip, len(clips))
	for i, clip := range clips {
		named[i] = uploadClip{"clip.ogg", clip}
	}
	return namedUploadRequest(t, name, consent, named...)
}

func namedUploadRequest(t *testing.T, name, consent string, clips ...uploadClip) *http.Request {
	t.Helper()
	var b bytes.Buffer
	m := multipart.NewWriter(&b)
	writeField := func(key, value string) {
		if err := m.WriteField(key, value); err != nil {
			t.Fatal(err)
		}
	}
	writeField("name", name)
	if consent != "" {
		writeField("consent", consent)
	}
	writeField("ref_text", " hello ")
	writeField("speaker_description", " calm ")
	writeField("extra", "ignored")
	for _, clip := range clips {
		part, err := m.CreateFormFile("audio_sample", clip.filename)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(part, clip.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/api/v1/tts/voices", &b)
	req.Header.Set("Content-Type", m.FormDataContentType())
	return req
}

func TestUploadValidation(t *testing.T) {
	for _, tc := range []struct {
		label, name, consent string
		clips                []string
	}{
		{"missing consent", "demo", "", []string{"a"}},
		{"blank consent", "demo", "  ", []string{"a"}},
		{"invalid slug", "../demo", "yes", []string{"a"}},
		{"too short", "a", "yes", []string{"a"}},
		{"too long", strings.Repeat("a", 41), "yes", []string{"a"}},
		{"missing clip", "demo", "yes", nil},
		{"empty clip", "demo", "yes", []string{""}},
		{"too many clips", "demo", "yes", []string{"a", "b", "c", "d", "e", "f"}},
	} {
		t.Run(tc.label, func(t *testing.T) {
			req := uploadRequest(t, tc.name, tc.consent, tc.clips...)
			serveJSON(t, testExtension(t).upload(testBase), req, http.StatusBadRequest)
		})
	}
}

func checkForwardedClip(t *testing.T, r *http.Request, want uploadClip) {
	t.Helper()
	file, header, err := r.FormFile("audio_sample")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if n := len(r.MultipartForm.File["audio_sample"]) + len(r.MultipartForm.Value["audio_sample"]); n != 1 {
		t.Fatalf("forwarded %d audio_sample parts, want 1", n)
	}
	data, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	if header.Filename != want.filename || string(data) != want.data {
		t.Fatalf("forwarded audio = %q %q, want %q %q", header.Filename, data, want.filename, want.data)
	}
}

func TestUploadFallbackUsesFirstNonEmptyClip(t *testing.T) {
	empty := uploadClip{"empty.wav", ""}
	ogg := uploadClip{"recording.ogg", "OggS\x00\xff"}
	mp3 := uploadClip{"other.mp3", "ID3\x01"}
	flac := uploadClip{"first.flac", "fLaC\x00"}
	for _, tc := range []struct {
		label string
		clips []uploadClip
		want  uploadClip
	}{
		{"empty first", []uploadClip{empty, ogg}, ogg},
		{"empty first with multiple clips", []uploadClip{empty, ogg, mp3}, ogg},
		{"empty last", []uploadClip{flac, empty}, flac},
	} {
		t.Run(tc.label, func(t *testing.T) {
			check := func(r *http.Request) { checkForwardedClip(t, r, tc.want) }
			e := testExtension(t, ttsReply{"POST /v1/audio/voices", "application/json", `{"success":true}`, check})
			req := namedUploadRequest(t, "demo", "yes", tc.clips...)
			serveJSON(t, e.upload(testBase), req, http.StatusOK)
		})
	}
}

func TestUploadAllClipsEmpty(t *testing.T) {
	req := namedUploadRequest(t, "demo", "yes", uploadClip{"empty.wav", ""}, uploadClip{"empty.ogg", ""})
	serveJSON(t, testExtension(t).upload(testBase), req, http.StatusBadRequest)
}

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

type sizedPart struct {
	field string
	size  int64
}

// sizedRequest streams zero-filled parts after valid name and consent
// fields. The counter reports how much of the body was consumed.
func sizedRequest(t *testing.T, parts ...sizedPart) (*http.Request, *countingReader) {
	t.Helper()
	var b bytes.Buffer
	var body []io.Reader
	m := multipart.NewWriter(&b)
	for key, value := range map[string]string{"name": "demo", "consent": "yes"} {
		if err := m.WriteField(key, value); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range parts {
		var err error
		if p.field == "ref_text" {
			_, err = m.CreateFormField(p.field)
		} else {
			_, err = m.CreateFormFile(p.field, "clip.ogg")
		}
		if err != nil {
			t.Fatal(err)
		}
		body = append(body, strings.NewReader(b.String()), io.LimitReader(zeros{}, p.size))
		b.Reset()
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	counter := &countingReader{Reader: io.MultiReader(append(body, &b)...)}
	req := httptest.NewRequest("POST", "/api/v1/tts/voices", counter)
	req.Header.Set("Content-Type", m.FormDataContentType())
	return req, counter
}

// transcribe refuses to run without ffmpeg and ASR. Neither is reachable here.
func transcribeExtension(t *testing.T) *Extension {
	e := testExtension(t)
	e.ffmpeg, e.asrHTTP = "/nonexistent/ffmpeg", "https://asr.invalid"
	return e
}

func checkNoTempFiles(t *testing.T, tmp string) {
	t.Helper()
	if files, err := os.ReadDir(tmp); err != nil || len(files) != 0 {
		t.Errorf("temp directory = %v, %v, want empty", files, err)
	}
}

func TestOversizedBodyRejected(t *testing.T) {
	for _, tc := range []struct {
		label   string
		handler func(*testing.T) http.HandlerFunc
		maxBody int64
	}{
		{"transcribe", func(t *testing.T) http.HandlerFunc { return transcribeExtension(t).transcribe() }, 21 << 20},
		{"upload", func(t *testing.T) http.HandlerFunc { return testExtension(t).upload(testBase) }, 101 << 20},
	} {
		t.Run(tc.label+"/extra part", func(t *testing.T) {
			tmp := t.TempDir()
			t.Setenv("TMPDIR", tmp)
			// The clip itself is valid, so only the body cap catches the extra part.
			req, body := sizedRequest(t, sizedPart{"audio_sample", 1}, sizedPart{"extra", tc.maxBody + 1<<20})
			serveJSON(t, tc.handler(t), req, http.StatusRequestEntityTooLarge)
			if body.n != tc.maxBody+1 {
				t.Errorf("read %d body bytes, want %d", body.n, tc.maxBody+1)
			}
			checkNoTempFiles(t, tmp)
		})
		t.Run(tc.label+"/clip one byte over", func(t *testing.T) {
			tmp := t.TempDir()
			t.Setenv("TMPDIR", tmp)
			// Parsing succeeds and spools the clip before per-file validation.
			req, _ := sizedRequest(t, sizedPart{"audio_sample", maxUploadBytes + 1})
			serveJSON(t, tc.handler(t), req, http.StatusRequestEntityTooLarge)
			checkNoTempFiles(t, tmp)
		})
		t.Run(tc.label+"/epilogue one byte over", func(t *testing.T) {
			req := uploadRequest(t, "demo", "yes", "clip")
			extra := io.LimitReader(zeros{}, tc.maxBody+1-req.ContentLength)
			req.Body = io.NopCloser(io.MultiReader(req.Body, extra))
			req.ContentLength = -1
			serveJSON(t, tc.handler(t), req, http.StatusRequestEntityTooLarge)
		})
	}
}

func TestUploadOversizedTextField(t *testing.T) {
	// The parser's non-file budget is exhausted before the 101 MiB body cap.
	req, _ := sizedRequest(t, sizedPart{"audio_sample", 1}, sizedPart{"ref_text", 102 << 20})
	serveJSON(t, testExtension(t).upload(testBase), req, http.StatusRequestEntityTooLarge)
}

// Clips at the documented limits must still fit under the body cap.
func TestUploadAcceptsMaxClips(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	parts := make([]sizedPart, maxClips)
	for i := range parts {
		parts[i] = sizedPart{"audio_sample", maxUploadBytes}
	}
	req, _ := sizedRequest(t, parts...)
	e := testExtension(t, ttsReply{"POST /v1/audio/voices", "application/json", `{"success":true}`, nil})
	serveJSON(t, e.upload(testBase), req, http.StatusOK)
	checkNoTempFiles(t, tmp)
}

func TestTranscribeAcceptsMaxClip(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	req, _ := sizedRequest(t, sizedPart{"audio_sample", maxUploadBytes})
	w := httptest.NewRecorder()
	transcribeExtension(t).transcribe()(w, req)
	// Reaching the decoder means the upload passed every size check.
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "could not decode audio") {
		t.Fatalf("got HTTP %d %s, want a decode failure", w.Code, w.Body)
	}
}

func TestUploadForwardsValidatedFields(t *testing.T) {
	const clip = "\x00\xffsample"
	check := func(r *http.Request) {
		checkForwardedClip(t, r, uploadClip{"clip.ogg", clip})
		for key, want := range map[string]string{
			"name": "demo-1", "consent": "yes", "ref_text": "hello", "speaker_description": "calm", "extra": "",
		} {
			if got := r.FormValue(key); got != want {
				t.Errorf("%s = %q, want %q", key, got, want)
			}
		}
	}
	e := testExtension(t, ttsReply{"POST /v1/audio/voices", "application/json", `{"success":true}`, check})
	req := uploadRequest(t, " demo-1 ", " yes ", clip)
	if data := serveJSON(t, e.upload(testBase), req, http.StatusOK); data["name"] != "demo-1" {
		t.Errorf("upload data = %v", data)
	}
}

func TestDeleteOnlyUploadedVoices(t *testing.T) {
	for _, tc := range []struct {
		label, list string
		status      int
	}{
		{"built in", `{"voices":["demo"],"uploaded_voices":["other"]}`, http.StatusForbidden},
		{"strings", `{"uploaded_voices":["other","demo"]}`, http.StatusOK},
		{"objects", `{"uploaded_voices":[{"name":"demo"}]}`, http.StatusOK},
	} {
		t.Run(tc.label, func(t *testing.T) {
			replies := []ttsReply{{"GET /v1/audio/voices", "application/json", tc.list, nil}}
			if tc.status == http.StatusOK {
				replies = append(replies, ttsReply{"DELETE /v1/audio/voices/demo", "application/json", "{}", nil})
			}
			req := httptest.NewRequest("DELETE", "/api/v1/tts/voices/demo", nil)
			req.SetPathValue("name", "demo")
			data := serveJSON(t, testExtension(t, replies...).delete(testBase), req, tc.status)
			if tc.status == http.StatusOK && data["deleted"] != "demo" {
				t.Errorf("deletion data = %v", data)
			}
		})
	}
}

func TestUploadAndPreviewJSONResponses(t *testing.T) {
	for _, tc := range []struct {
		label, body     string
		upload, preview int
	}{
		{"client error", `{"error":{"code":422,"message":"invalid sample"}}`, 400, 400},
		{"service error", `{"error":{"code":503,"message":"unavailable"}}`, 502, 502},
		{"unsuccessful", `{"success":false}`, 502, 502},
		{"success without audio", `{"success":true}`, 200, 502},
	} {
		t.Run(tc.label, func(t *testing.T) {
			e := testExtension(t,
				ttsReply{"POST /v1/audio/voices", "application/json", tc.body, nil},
				ttsReply{"POST /v1/audio/speech", "application/json", tc.body, nil},
			)
			serveJSON(t, e.upload(testBase), uploadRequest(t, "demo", "yes", "a"), tc.upload)
			req := httptest.NewRequest("POST", "/api/v1/tts/voices/preview", strings.NewReader(`{"text":"hi","voice":"demo"}`))
			serveJSON(t, e.preview(testBase), req, tc.preview)
		})
	}
}

func TestPreviewSpeedAndSeed(t *testing.T) {
	for _, tc := range []struct {
		label, input string
		speed, seed  float64
	}{
		{"defaults", `{"text":"hi","voice":"demo"}`, 1, 42},
		{"lower bound", `{"text":"hi","voice":"demo","speed":0.1}`, 0.5, 42},
		{"upper bound", `{"text":"hi","voice":"demo","speed":3}`, 2, 42},
		{"explicit", `{"text":"hi","voice":"demo","speed":1.25,"seed":0}`, 1.25, 0},
	} {
		t.Run(tc.label, func(t *testing.T) {
			check := func(r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				if body["speed"] != tc.speed || body["seed"] != tc.seed || body["response_format"] != "wav" {
					t.Errorf("speech request = %v, want speed %v, seed %v and wav", body, tc.speed, tc.seed)
				}
			}
			e := testExtension(t, ttsReply{"POST /v1/audio/speech", "audio/wav", "sample", check})
			req := httptest.NewRequest("POST", "/api/v1/tts/voices/preview", strings.NewReader(tc.input))
			w := httptest.NewRecorder()
			e.preview(testBase)(w, req)
			if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "audio/wav" || w.Body.String() != "sample" {
				t.Errorf("preview = HTTP %d %v %q", w.Code, w.Header(), w.Body)
			}
		})
	}
}
