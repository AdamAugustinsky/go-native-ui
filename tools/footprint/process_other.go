//go:build !darwin

package main

import "errors"

func (r *result) finish() error {
	return errors.New("phys_footprint is macOS's; this tool runs there only")
}

func footprintOf(int) uint64 { return 0 }

func webKitHelpers() map[int]bool { return nil }
