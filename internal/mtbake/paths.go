package mtbake

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const bakeRootEnv = "MYNAH_MUSETALK_BAKE_ROOT"

// When containment is enabled, use names relative to a directory handle for
// every catalog mutation. A symlink swapped in after a check must not redirect
// a rename or recursive removal outside that handle.
func (c Config) openCatalog() (*os.Root, string, error) {
	if c.BakeRoot == "" {
		return nil, c.BakesDir, nil
	}
	// Don't bind the host filesystem or interpret a colon as Docker mount
	// syntax. Cleaning away a symlink followed by ".." could also validate a
	// different directory from the path the operator supplied.
	for _, path := range []string{c.BakeRoot, c.BakesDir} {
		if !filepath.IsAbs(path) || path == "/" || strings.Contains(path, ":") ||
			filepath.Clean(path) != strings.TrimRight(path, "/") {
			return nil, "", fmt.Errorf("%s requires a clean, absolute directory other than / without colons: %q", bakeRootEnv, path)
		}
	}
	dir, err := filepath.Rel(c.BakeRoot, c.BakesDir)
	if err != nil {
		return nil, "", fmt.Errorf("catalog %q outside %s", c.BakesDir, bakeRootEnv)
	}
	root, err := os.OpenRoot(c.BakeRoot)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", bakeRootEnv, err)
	}
	if err := checkBakePath(root, dir, true); err != nil {
		root.Close()
		return nil, "", fmt.Errorf("catalog %q under %s: %w", c.BakesDir, bakeRootEnv, err)
	}
	return root, dir, nil
}

// Uploads and extracted frames live on a separate mount. Constrain cleanup
// there to the server-generated paths for this job, even for a stale DB row.
func (c Config) openScratch(job *Job, workName string) (*os.Root, string, error) {
	if err := ValidateName(job.Name); err != nil {
		return nil, "", err
	}
	upload := filepath.Join("uploads", job.Name+videoExt(job.SourceVideo))
	if job.SourceVideo != filepath.Join(c.WorkDir, upload) {
		return nil, "", fmt.Errorf("invalid bake upload path")
	}
	scratch, err := os.OpenRoot(c.WorkDir)
	if err != nil {
		return nil, "", err
	}
	for _, path := range []string{"uploads", upload, workName, filepath.Join(workName, "frames")} {
		if err := checkBakePath(scratch, path, false); err != nil {
			scratch.Close()
			return nil, "", fmt.Errorf("unsafe bake scratch path %q: %w", path, err)
		}
	}
	return scratch, upload, nil
}

// The catalog itself may equal the root. A staging, publication or backup
// entry must be strictly beneath it. Reject leaf symlinks even to a live
// avatar inside the root. Root.Stat follows only contained ancestor links.
func checkBakePath(root *os.Root, path string, catalog bool) error {
	if !filepath.IsLocal(path) || path != filepath.Clean(path) || (!catalog && path == ".") {
		return fmt.Errorf("invalid path under %s: %q", bakeRootEnv, path)
	}
	for p := path; p != "."; p = filepath.Dir(p) {
		info, err := root.Lstat(p)
		if os.IsNotExist(err) {
			continue // try the nearest existing ancestor
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			if p == path && !catalog {
				return fmt.Errorf("refusing symlink %q", path)
			}
			info, err = root.Stat(p)
			if err != nil {
				return err
			}
		}
		if (catalog || p != path) && !info.IsDir() {
			return fmt.Errorf("invalid bake directory %q", p)
		}
		break
	}
	return nil
}

func checkPublication(root *os.Root, stage, dest string) error {
	if root == nil {
		return nil
	}
	for _, path := range []string{stage, dest, dest + ".replaced"} {
		if err := checkBakePath(root, path, false); err != nil {
			return fmt.Errorf("unsafe bake path %q: %w", path, err)
		}
	}
	return nil
}
