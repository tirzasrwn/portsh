package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type gitStore struct {
	TopLevel string
	RelPath  string
	Ignored  bool
}

// gitStoreStatus reports whether dir is ignored by git. ok is false when git is
// missing, dir is outside a repo, or git errors.
func gitStoreStatus(dir string) (gitStore, bool) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return gitStore{}, false
	}
	if _, err := exec.LookPath("git"); err != nil {
		return gitStore{}, false
	}
	// The store may not exist yet; run git from the nearest existing ancestor.
	runDir := abs
	for {
		if fi, err := os.Stat(runDir); err == nil && fi.IsDir() {
			break
		}
		parent := filepath.Dir(runDir)
		if parent == runDir {
			return gitStore{}, false
		}
		runDir = parent
	}
	out, err := exec.Command("git", "-C", runDir, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return gitStore{}, false
	}
	top := strings.TrimSpace(string(out))
	rel, err := filepath.Rel(top, abs)
	if err != nil {
		return gitStore{}, false
	}
	st := gitStore{TopLevel: top, RelPath: rel}
	err = exec.Command("git", "-C", top, "check-ignore", "-q", "--no-index", "--", rel+"/").Run()
	if err == nil {
		st.Ignored = true
		return st, true
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return st, true
	}
	return gitStore{}, false
}

// appendGitignore adds relPath + "/" to the repo's top-level .gitignore once.
// It writes through a temp file and renames so a crash never truncates the
// existing file, and keeps the current file mode (default 0644).
func appendGitignore(topLevel, relPath string) error {
	line := filepath.ToSlash(relPath) + "/"
	path := filepath.Join(topLevel, ".gitignore")
	content := ""
	mode := os.FileMode(0o644)
	if b, err := os.ReadFile(path); err == nil {
		content = string(b)
		if fi, err := os.Stat(path); err == nil {
			mode = fi.Mode().Perm()
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	for _, l := range strings.Split(content, "\n") {
		if strings.TrimSpace(l) == line {
			return nil
		}
	}
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	content += line + "\n"

	tmp, err := os.CreateTemp(topLevel, ".gitignore.tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	return nil
}
