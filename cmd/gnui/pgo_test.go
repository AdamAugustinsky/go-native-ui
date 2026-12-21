package main

import (
	"os"
	"path/filepath"
	"testing"
)

// A release is compiled with the framework's profile unless the app brings its
// own or GOFLAGS says which.
func TestFrameProfileYieldsToTheAppsOwn(t *testing.T) {
	t.Setenv("GOFLAGS", "")
	c := &Config{dir: t.TempDir(), Main: "cmd/app"}
	if err := os.MkdirAll(c.Path(c.Main), 0o755); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	p, err := frameProfile(c, dir)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(p); err != nil || len(b) == 0 {
		t.Fatalf("the profile: %d bytes, %v", len(b), err)
	}
	t.Setenv("GOFLAGS", "-mod=mod -pgo=off")
	if p, err := frameProfile(c, dir); p != "" || err != nil {
		t.Errorf("with -pgo in GOFLAGS: %q, %v", p, err)
	}
	t.Setenv("GOFLAGS", "")
	if err := os.WriteFile(filepath.Join(c.Path(c.Main), "default.pgo"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if p, err := frameProfile(c, dir); p != "" || err != nil {
		t.Errorf("with a default.pgo: %q, %v", p, err)
	}
}
