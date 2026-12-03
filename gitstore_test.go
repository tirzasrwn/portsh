package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGitStoreStatusAndAppendGitignore(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	runGit(t, root, "init", "-q")
	store := filepath.Join(root, "curls")

	st, ok := gitStoreStatus(store)
	if !ok {
		t.Fatal("gitStoreStatus in repo = false, want true")
	}
	if st.Ignored {
		t.Error("Ignored = true before .gitignore entry")
	}
	if st.RelPath != "curls" {
		t.Errorf("RelPath = %q, want %q", st.RelPath, "curls")
	}

	if err := appendGitignore(st.TopLevel, st.RelPath); err != nil {
		t.Fatalf("appendGitignore: %v", err)
	}
	if err := appendGitignore(st.TopLevel, st.RelPath); err != nil {
		t.Fatalf("appendGitignore second: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(root, ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(data), "curls/"); n != 1 {
		t.Errorf(".gitignore has %d %q lines, want 1:\n%s", n, "curls/", data)
	}

	st, ok = gitStoreStatus(store)
	if !ok || !st.Ignored {
		t.Errorf("after append: ok=%v Ignored=%v, want true,true", ok, st.Ignored)
	}
}

func TestAppendGitignorePreservesMode(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, ".gitignore")
	if err := os.WriteFile(path, []byte("keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := appendGitignore(root, "curls"); err != nil {
		t.Fatalf("appendGitignore: %v", err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := fi.Mode().Perm(); got != 0o600 {
		t.Errorf("mode = %o, want 600 (an existing .gitignore keeps its mode)", got)
	}
}

func TestGitStoreStatusOutsideRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	if _, ok := gitStoreStatus(filepath.Join(dir, "curls")); ok {
		t.Error("gitStoreStatus outside a repo = true, want false")
	}
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}
