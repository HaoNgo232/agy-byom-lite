package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestClearDirContentsKeepsDirAndRemovesChildren(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "plugin")
	nested := filepath.Join(dir, "sub")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "file.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := clearDirContents(dir); err != nil {
		t.Fatalf("clearDirContents: %v", err)
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		t.Fatalf("dir should remain: info=%v err=%v", info, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("expected empty dir, got %d entries (err=%v)", len(entries), err)
	}
	if err := clearDirContents(filepath.Join(dir, "missing")); err != nil {
		t.Fatalf("missing dir should be a no-op: %v", err)
	}
}
