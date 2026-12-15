package logging

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenWritesAndRotates(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, FileName)
	if err := os.WriteFile(path, make([]byte, maxSize+1), 0o600); err != nil {
		t.Fatal(err)
	}

	log, closer, err := Open(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	log.Debug("hello", "k", "v")
	closer.Close()

	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatalf("old log not rotated: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "msg=hello k=v") {
		t.Fatalf("log content: %q", data)
	}
}
