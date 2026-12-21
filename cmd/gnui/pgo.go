package main

import (
	_ "embed"
	"os"
	"path/filepath"
	"strings"
)

// framesProfile is a CPU profile of the framework's own frames (tools/pgo.sh).
// The compiler inlines and lays out what it names as hot. Trained without
// Rex's window benchmarks, it took 2 to 4 % of the instructions and 3 to 6 % of
// the cycles off each of them, for 50 KB of executable.
//
// The file is not default.pgo: Go would apply that to gnui itself.
//
//go:embed frames.pgo
var framesProfile []byte

// frameProfile writes the profile a release of c is compiled with into dir and
// returns its path, or "" for an app that chose for itself: with a default.pgo
// in its main package, which go build finds, or with -pgo in $GOFLAGS.
func frameProfile(c *Config, dir string) (string, error) {
	if strings.Contains(os.Getenv("GOFLAGS"), "-pgo") {
		return "", nil
	}
	if _, err := os.Stat(filepath.Join(c.Path(c.Main), "default.pgo")); err == nil {
		return "", nil
	}
	p := filepath.Join(dir, "frames.pgo")
	return p, os.WriteFile(p, framesProfile, 0o644)
}
