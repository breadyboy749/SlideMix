package update

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// TestRunVersion builds a tiny program that behaves like `slidemix -version`
// and checks RunVersion against it.
func TestRunVersion(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a program")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	if err := os.WriteFile(src, []byte(`package main

import ("fmt"; "os")

func main() {
	if len(os.Args) == 2 && os.Args[1] == "-version" {
		fmt.Println("slidemix v1.2.4")
		return
	}
	os.Exit(2)
}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "fake")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	cmd := exec.Command("go", "build", "-o", bin, src)
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOFLAGS=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}

	ctx := context.Background()
	if err := RunVersion(ctx, bin, "v1.2.4"); err != nil {
		t.Errorf("matching version: %v", err)
	}
	if err := RunVersion(ctx, bin, "v1.2.5"); err == nil {
		t.Error("wrong version accepted")
	}
	if err := RunVersion(ctx, filepath.Join(dir, "missing"), "v1.2.4"); err == nil {
		t.Error("missing program accepted")
	}
	// A file that isn't a program for this system.
	junk := filepath.Join(dir, "junk")
	if runtime.GOOS == "windows" {
		junk += ".exe"
	}
	os.WriteFile(junk, []byte("not a program"), 0o755)
	if err := RunVersion(ctx, junk, "v1.2.4"); err == nil {
		t.Error("non-program accepted")
	}
}
