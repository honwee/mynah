package mtbake

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mynah/core"
	"mynah/internal/supervisor"

	"github.com/jackc/pgx/v5/pgconn"
)

// The name becomes BOTH a filesystem path component and a catalog id, so
// anything that could escape the bakes directory has to be refused here — this
// is the only validation between an HTTP form field and a bind-mounted path.
func TestValidateNameRejectsPathEscapes(t *testing.T) {
	for _, bad := range []string{
		"", "a", "../evil", "a/b", "a\\b", ".hidden", "-lead", "1digit",
		"UPPER", "with space", "semi;colon", "dollar$sign",
		"thisnameiswaytoolongtobeavalidavatardirectoryname",
	} {
		if err := ValidateName(bad); err == nil {
			t.Errorf("ValidateName(%q) accepted a name it must refuse", bad)
		}
	}
	for _, good := range []string{"leiya_mt", "lxgray", "a1", "x-y_z9"} {
		if err := ValidateName(good); err != nil {
			t.Errorf("ValidateName(%q) = %v, want accepted", good, err)
		}
	}
}

func stageOutput(t *testing.T, dir string, frames int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "full_imgs"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < frames; i++ {
		p := filepath.Join(dir, "full_imgs", string(rune('a'+i))+".png")
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPublishReplacesAnExistingAvatar(t *testing.T) {
	root := t.TempDir()
	dest := filepath.Join(root, "leiya")
	stageOutput(t, dest, 1) // the avatar already in production
	stage := filepath.Join(root, ".staging-7")
	stageOutput(t, stage, 3) // the rebake

	n, err := publish(nil, stage, dest)
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if n != 3 {
		t.Errorf("reported %d frames, want 3", n)
	}
	got, _ := filepath.Glob(filepath.Join(dest, "full_imgs", "*.png"))
	if len(got) != 3 {
		t.Errorf("destination has %d frames, want the 3 new ones", len(got))
	}
	// The staging dir must be consumed, not left behind: it lives INSIDE the
	// bakes dir, and a leftover would accumulate a full frame library per bake.
	if _, err := os.Stat(stage); !os.IsNotExist(err) {
		t.Error("staging directory survived publish")
	}
	if _, err := os.Stat(dest + ".replaced"); !os.IsNotExist(err) {
		t.Error("the replaced-avatar backup was not cleaned up")
	}
}

// An empty bake must not replace a working avatar. This is the failure mode
// that matters: the bake script can exit 0 having detected no faces, and
// silently swapping a live appearance for an empty directory would take a
// channel down.
func TestPublishRefusesEmptyOutputAndKeepsTheOldAvatar(t *testing.T) {
	root := t.TempDir()
	dest := filepath.Join(root, "leiya")
	stageOutput(t, dest, 2)
	stage := filepath.Join(root, ".staging-8")
	if err := os.MkdirAll(filepath.Join(stage, "full_imgs"), 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := publish(nil, stage, dest); err == nil {
		t.Fatal("publish accepted an empty bake")
	}
	got, _ := filepath.Glob(filepath.Join(dest, "full_imgs", "*.png"))
	if len(got) != 2 {
		t.Errorf("the existing avatar has %d frames, want its original 2", len(got))
	}
}

// Baking into a name that does not exist yet is the common case.
func TestPublishCreatesANewAvatar(t *testing.T) {
	root := t.TempDir()
	stage := filepath.Join(root, ".staging-9")
	stageOutput(t, stage, 2)
	if _, err := publish(nil, stage, filepath.Join(root, "brand_new")); err != nil {
		t.Fatalf("publish: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "brand_new", "full_imgs")); err != nil {
		t.Errorf("new avatar not in place: %v", err)
	}
}

// A failed bake's message has to reach the console, because the alternative is
// the operator ssh-ing in to read container logs — the thing this pipeline
// exists to avoid.
func TestDescribeSurfacesTheLastOutputLine(t *testing.T) {
	got := describe(nil, 1, "loading models\nTraceback...\nRuntimeError: CUDA out of memory")
	if want := "退出码 1：RuntimeError: CUDA out of memory"; got != want {
		t.Errorf("describe = %q, want %q", got, want)
	}
	if got := describe(nil, 137, ""); got != "退出码 137" {
		t.Errorf("describe with no output = %q", got)
	}
}

// The usable bbox_shift window is per-clip and printed exactly once, mixed into
// the bake's output. Getting this pattern wrong silently costs the operator the
// only guidance they have for a re-bake, so pin the real line verbatim.
func TestBBoxRangeIsParsedFromTheBakeOutput(t *testing.T) {
	for _, tc := range []struct{ line, want string }{
		{"bbox_shift adjust range: [-12~17], current: 0", "-12~17"},
		{"bbox_shift adjust range: [-3~4], current: -5", "-3~4"},
		// Upstream prints the lower bound with an explicit sign; a clip whose
		// landmarks give a negative upper bound must still parse.
		{"bbox_shift adjust range: [-20~-2], current: 0", "-20~-2"},
	} {
		m := bboxRangeRE.FindStringSubmatch(tc.line)
		if m == nil {
			t.Errorf("no match for %q", tc.line)
			continue
		}
		if m[1] != tc.want {
			t.Errorf("parsed %q from %q, want %q", m[1], tc.line, tc.want)
		}
	}
	// Progress lines and tracebacks share the stream; neither may match.
	for _, other := range []string{"PROGRESS 45", "250 input frames", ""} {
		if bboxRangeRE.MatchString(other) {
			t.Errorf("bboxRangeRE matched unrelated line %q", other)
		}
	}
}

func TestBakeRootCatalog(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "bakes")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{
		"outside": "..", "broken": "missing", "alias": ".",
	} {
		if err := os.Symlink(target, filepath.Join(root, link)); err != nil {
			t.Fatal(err)
		}
	}
	cfg := Config{WorkDir: t.TempDir(), RepoDir: "repo", ModelsDir: "models", WorkersDir: "workers"}
	for _, tc := range []struct {
		root, dir string
		ok        bool
	}{
		{"", base, true},
		{"relative", root, false},
		{"/", root, false},
		{root + "/", root, true},
		{root, root, true},
		{root, filepath.Join(root, "nested", "missing"), true},
		{root, filepath.Join(root, "alias", "new"), true},
		{root, root + "-other", false},
		{root, filepath.Join(root, "outside", "missing"), false},
		{root, filepath.Join(root, "broken", "missing"), false},
		{root, root + "/outside/../catalog", false},
	} {
		cfg.BakeRoot, cfg.BakesDir = tc.root, tc.dir
		if err := cfg.Ready(); (err == nil) != tc.ok {
			t.Errorf("root %q catalog %q: Ready = %v, want ok=%v", tc.root, tc.dir, err, tc.ok)
		}
	}
}

func TestPublishChecksEveryPathBeforeMutation(t *testing.T) {
	const stage, dest = ".staging-7", "leiya"
	for _, tc := range []struct{ path, target string }{
		{stage, "../outside"}, {dest, "../outside"}, {dest + ".replaced", "../outside"},
		{dest, "."}, {stage, "missing"}, {stage, dest}, {dest + ".replaced", "../missing"},
		{filepath.Join(stage, "full_imgs"), "../.."},
	} {
		t.Run(tc.path+"-"+tc.target, func(t *testing.T) {
			base := t.TempDir()
			catalog := filepath.Join(base, "bakes")
			stageOutput(t, filepath.Join(base, "outside"), 1)
			for _, path := range []string{stage, dest, dest + ".replaced"} {
				if path != tc.path {
					stageOutput(t, filepath.Join(catalog, path), 1)
				}
			}
			link := filepath.Join(catalog, tc.path)
			if tc.path == filepath.Join(stage, "full_imgs") {
				if err := os.RemoveAll(link); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(base, "outside.png"), nil, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Symlink(tc.target, link); err != nil {
				t.Fatal(err)
			}
			root, err := os.OpenRoot(catalog)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			if _, err := publish(root, stage, dest); err == nil {
				t.Fatal("published despite unsafe path")
			}
			if _, err := os.Readlink(link); err != nil {
				t.Errorf("unsafe symlink was mutated: %v", err)
			}
			for _, path := range []string{stage, dest, dest + ".replaced", "../outside"} {
				if _, err := os.Lstat(filepath.Join(catalog, path)); err != nil {
					t.Errorf("removed %q before rejecting publication: %v", path, err)
				}
			}
		})
	}
}

func TestPublishRootAndRecovery(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, path := range []string{".", "sub/..", "../sibling", dir} {
		if err := checkPublication(root, ".staging-8", path); err == nil {
			t.Errorf("accepted destination %q", path)
		}
	}
	// Moving dest aside also moves this deliberately nested stage, forcing
	// the second rename to fail. The original avatar must be put back.
	stageOutput(t, filepath.Join(dir, "leiya"), 1)
	stageOutput(t, filepath.Join(dir, "leiya", ".stage"), 2)
	if _, err := publish(root, "leiya/.stage", "leiya"); err == nil {
		t.Fatal("expected second rename to fail")
	}
	if _, err := root.Stat("leiya/full_imgs/a.png"); err != nil {
		t.Fatalf("original avatar was not restored: %v", err)
	}
}

type fakeBake struct {
	core.DBConn
	run     func(supervisor.RunSpec) int
	failure string
}

func (f *fakeBake) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if strings.Contains(sql, "status='failed'") {
		f.failure = args[1].(string)
	}
	return pgconn.NewCommandTag("UPDATE 1"), nil
}

func (f *fakeBake) RunOnce(_ context.Context, spec supervisor.RunSpec, _ func(string)) (int, error) {
	return f.run(spec), nil
}

func TestRunnerBakeRoot(t *testing.T) {
	for _, scenario := range []string{"disabled", "enabled", "invalid name", "invalid upload", "unsafe backup", "swapped stage"} {
		t.Run(scenario, func(t *testing.T) {
			base := t.TempDir()
			cfg := Config{BakeRoot: base, BakesDir: filepath.Join(base, "bakes[1]"), WorkDir: t.TempDir()}
			if scenario == "disabled" {
				cfg.BakeRoot, cfg.BakesDir = "", base
			}
			dest := filepath.Join(cfg.BakesDir, "leiya")
			stage := filepath.Join(cfg.BakesDir, ".staging-7")
			stageOutput(t, dest, 1)
			uploads := filepath.Join(cfg.WorkDir, "uploads")
			if err := os.Mkdir(uploads, 0o755); err != nil {
				t.Fatal(err)
			}
			job := &Job{ID: 7, Name: "leiya", SourceVideo: filepath.Join(uploads, "leiya.mp4")}
			if scenario == "invalid upload" {
				job.SourceVideo = filepath.Join(t.TempDir(), "leiya.mp4")
			}
			if err := os.WriteFile(job.SourceVideo, nil, 0o644); err != nil {
				t.Fatal(err)
			}
			if scenario == "invalid name" {
				job.Name = "../escape"
			}
			if scenario == "unsafe backup" {
				if err := os.Symlink(t.TempDir(), dest+".replaced"); err != nil {
					t.Fatal(err)
				}
			}
			fake := &fakeBake{run: func(spec supervisor.RunSpec) int {
				if scenario == "invalid name" || scenario == "invalid upload" || scenario == "unsafe backup" {
					t.Fatal("container started despite unsafe paths")
				}
				if len(spec.Entrypoint) != 0 {
					if err := os.WriteFile(filepath.Join(spec.WorkingDir, "frames", "0.png"), nil, 0o644); err != nil {
						t.Fatal(err)
					}
					return 0
				}
				var env string
				for _, v := range spec.Env {
					if strings.HasPrefix(v, bakeRootEnv+"=") {
						env = v
					}
				}
				if (cfg.BakeRoot == "" && env != "") || (cfg.BakeRoot != "" && env != bakeRootEnv+"="+base) {
					t.Errorf("unexpected bake environment %v", spec.Env)
				}
				if idx := slices.Index(spec.Cmd, "--out"); idx < 0 || spec.Cmd[idx+1] != stage {
					t.Errorf("unexpected bake command %v", spec.Cmd)
				}
				if !slices.Contains(spec.Binds, base+":"+base) {
					t.Errorf("missing output mount in %v", spec.Binds)
				}
				if scenario == "swapped stage" {
					if err := os.Symlink(t.TempDir(), stage); err != nil {
						t.Fatal(err)
					}
					return 1
				}
				stageOutput(t, stage, 2)
				return 0
			}}
			NewRunner(fake, fake, cfg, nil).bake(t.Context(), job)
			success := scenario == "enabled" || scenario == "disabled"
			if success != (fake.failure == "") {
				t.Fatalf("unexpected job failure state %q", fake.failure)
			}
			if success {
				if _, err := os.Stat(filepath.Join(dest, "full_imgs", "b.png")); err != nil {
					t.Fatalf("new avatar missing: %v", err)
				}
			}
			if scenario == "swapped stage" {
				if _, err := os.Readlink(stage); err != nil {
					t.Fatalf("deferred cleanup touched unsafe staging link: %v", err)
				}
			}
			if scenario == "invalid upload" || scenario == "invalid name" {
				if _, err := os.Stat(job.SourceVideo); err != nil {
					t.Fatalf("removed untrusted input: %v", err)
				}
				return
			}
			for _, path := range []string{job.SourceVideo, filepath.Join(cfg.WorkDir, "job-7")} {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Errorf("scratch survived cleanup: %s", path)
				}
			}
		})
	}
}

func bakeUploadRequest(t *testing.T, videoSize int) (*http.Request, *bytes.Buffer) {
	t.Helper()
	var body bytes.Buffer
	body.Grow(videoSize + 1024)
	m := multipart.NewWriter(&body)
	// Omit the name so a missing cap reaches validation instead of the database.
	part, err := m.CreateFormFile("video", "clip.mp4")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(make([]byte, videoSize)); err != nil {
		t.Fatal(err)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/api/v1/avatars/bake-mt", &body)
	req.Header.Set("Content-Type", m.FormDataContentType())
	return req, &body
}

func TestCreateRejectsOversizedBody(t *testing.T) {
	const limit = 1 << 10
	cfg := Config{WorkDir: t.TempDir(), BakesDir: t.TempDir(), RepoDir: "repo", ModelsDir: "models", WorkersDir: "workers"}
	h := NewHandlers(nil, NewRunner(nil, nil, cfg, nil))
	for _, tc := range []struct {
		name      string
		videoSize int
	}{
		{"video", 64 * limit},
		{"epilogue", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, body := bakeUploadRequest(t, tc.videoSize)
			if body.Len() < limit {
				body.Write(make([]byte, limit+1-body.Len()))
			}
			req.ContentLength = -1
			size := body.Len()
			rec := httptest.NewRecorder()
			h.createWithLimit(rec, req, limit)

			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "request body too large") {
				t.Fatalf("got HTTP %d %s, want HTTP 400 for an oversized body", rec.Code, rec.Body)
			}
			if read := size - body.Len(); read != limit+1 {
				t.Errorf("read %d body bytes, want %d", read, limit+1)
			}
			if _, err := os.Stat(filepath.Join(cfg.WorkDir, "uploads")); !os.IsNotExist(err) {
				t.Errorf("upload directory was created for a rejected video: %v", err)
			}
		})
	}
}

func TestCreateCleansUpOnQueryError(t *testing.T) {
	cfg := Config{WorkDir: t.TempDir(), BakesDir: t.TempDir(), RepoDir: "repo", ModelsDir: "models", WorkersDir: "workers"}
	h := NewHandlers(nil, NewRunner(nil, nil, cfg, nil))
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	req, _ := bakeUploadRequest(t, 32<<20+1)
	req.URL.RawQuery = "bad=%zz"
	rec := httptest.NewRecorder()
	h.createWithLimit(rec, req, req.ContentLength)
	if rec.Code != http.StatusBadRequest || req.MultipartForm == nil || !strings.Contains(rec.Body.String(), "invalid URL escape") {
		t.Fatalf("got HTTP %d %s, want HTTP 400 after parsing the form", rec.Code, rec.Body)
	}
	if files, err := os.ReadDir(tmp); err != nil || len(files) != 0 {
		t.Errorf("temp directory = %v, %v, want empty", files, err)
	}
}
