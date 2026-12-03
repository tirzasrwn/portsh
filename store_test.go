package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestListServicesSkipsInvalidAndMissing(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"api.curl", "web.curl", "notes.txt", "Bad Name.curl"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "dir.curl"), 0o700); err != nil {
		t.Fatal(err)
	}

	got, err := listServices(dir)
	if err != nil {
		t.Fatalf("listServices: %v", err)
	}
	want := []string{"api", "web"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("listServices = %v, want %v", got, want)
	}

	names, err := listServices(filepath.Join(dir, "missing"))
	if err != nil || len(names) != 0 {
		t.Errorf("listServices(missing) = %v, %v; want empty, nil", names, err)
	}
}

func TestWriteServiceModeAndReplace(t *testing.T) {
	dir := t.TempDir()
	if err := writeService(dir, "api", "first\n"); err != nil {
		t.Fatalf("writeService: %v", err)
	}
	path := filepath.Join(dir, "api.curl")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf("mode = %o, want 600", mode)
	}
	if err := writeService(dir, "api", "second\n"); err != nil {
		t.Fatalf("writeService replace: %v", err)
	}
	got, err := readService(dir, "api")
	if err != nil {
		t.Fatal(err)
	}
	if got != "second\n" {
		t.Errorf("readService = %q, want %q", got, "second\n")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".tmp-") {
			t.Errorf("temp file left behind: %s", e.Name())
		}
	}
}

func TestWriteAndDeleteServiceRejectBadName(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"../evil", "Bad Name", "", "a/b"} {
		if err := writeService(dir, name, "x"); err == nil {
			t.Errorf("writeService(%q) = nil, want error", name)
		}
		if err := deleteService(dir, name); err == nil {
			t.Errorf("deleteService(%q) = nil, want error", name)
		}
	}
}

func TestDeleteServiceRemovesFile(t *testing.T) {
	dir := t.TempDir()
	if err := writeService(dir, "api", "x"); err != nil {
		t.Fatal(err)
	}
	if err := deleteService(dir, "api"); err != nil {
		t.Fatalf("deleteService: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "api.curl")); !os.IsNotExist(err) {
		t.Errorf("file still exists, stat err = %v", err)
	}
}
