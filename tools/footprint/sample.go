package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
)

// The kinds of memory a footprint is split into, in the table's order.
const (
	goHeap = iota
	goRuntime
	goBinary
	graphics
	malloc
	stacks
	systemData
	other
	numKinds
)

var kindNames = [numKinds]string{
	goHeap:     "Go heap",
	goRuntime:  "Go runtime, untagged",
	goBinary:   "app binary's data",
	graphics:   "graphics",
	malloc:     "malloc",
	stacks:     "thread stacks",
	systemData: "system libraries' data",
	other:      "page tables, other",
}

// region is one region (or one owned, unmapped object) of footprint's JSON.
type region struct {
	Name    string `json:"name"`
	Addr    uint64 `json:"addr"`
	Dirty   uint64 `json:"dirty"`
	Swapped uint64 `json:"swapped"`
}

// goArenas is above the address space where macOS puts ordinary mappings.
// Go's heap arenas are above it: at 0x140_0000_0000, or since Go randomises
// the heap's base anywhere in 47 bits (below this once in 2,000 runs); the
// runtime's own structures are ordinary mappings.
const goArenas = 1 << 36

// kindOf classifies a region; bin is the app's executable.
func kindOf(r *region, bin string) int {
	has := func(p string) bool { return strings.HasPrefix(r.Name, p) }
	switch {
	case has("Untagged") && r.Addr >= goArenas:
		return goHeap
	case has("Untagged"):
		return goRuntime
	case strings.Contains(r.Name, "(graphics)"), has("IOSurface"), has("IOAccelerator"), has("CoreAnimation"):
		return graphics
	case has("Malloc"), has("MALLOC"):
		return malloc
	case has("Stack"):
		return stacks
	case has("__"), has("unused dyld"), has("unused but dirty"):
		if strings.HasSuffix(r.Name, " "+bin) {
			return goBinary
		}
		return systemData
	}
	return other
}

// split is a footprint by kind, in bytes.
type split struct {
	Name    string
	Total   uint64
	Kinds   [numKinds]uint64
	Helpers uint64 // WebKit's processes for this app: not part of Total
}

// result is one copy's samples.
type result struct {
	pid           int
	helpersBefore map[int]bool

	Window  string // the first window's size and scale; "" without the bridge
	Samples []split
	Peak    uint64 // the highest phys_footprint over the process's life
	CPUms   float64
}

// sample adds a column: what the footprint is made of now.
func (r *result) sample(name string) error {
	s, err := splitOf(r.pid)
	if err != nil {
		return fmt.Errorf("sample %q: %w", name, err)
	}
	s.Name = name
	for pid := range webKitHelpers() {
		if !r.helpersBefore[pid] {
			s.Helpers += footprintOf(pid)
		}
	}
	r.Samples = append(r.Samples, s)
	return nil
}

// splitOf runs footprint(1) on pid; without -v it leaves the regions out.
func splitOf(pid int) (s split, err error) {
	f, err := os.CreateTemp("", "gnui-fp-*.json")
	if err != nil {
		return s, err
	}
	f.Close()
	defer os.Remove(f.Name())
	if out, err := exec.Command("/usr/bin/footprint", "-v", "-j", f.Name(), "-p", strconv.Itoa(pid)).CombinedOutput(); err != nil {
		return s, fmt.Errorf("footprint: %w: %s", err, out)
	}
	b, err := os.ReadFile(f.Name())
	if err != nil {
		return s, err
	}
	return parseSplit(b)
}

func parseSplit(b []byte) (s split, err error) {
	var d struct {
		Processes []struct {
			Footprint uint64   `json:"footprint"`
			Regions   []region `json:"regions"`
		} `json:"processes"`
	}
	if err := json.Unmarshal(b, &d); err != nil {
		return s, err
	}
	if len(d.Processes) != 1 {
		return s, fmt.Errorf("footprint reported %d processes, want 1", len(d.Processes))
	}
	p := &d.Processes[0]
	bin := ""
	for i := range p.Regions { // the first __TEXT is the executable's
		if n, ok := strings.CutPrefix(p.Regions[i].Name, "__TEXT "); ok {
			bin = n
			break
		}
	}
	s.Total = p.Footprint
	var sum uint64
	for i := range p.Regions {
		n := p.Regions[i].Dirty + p.Regions[i].Swapped
		s.Kinds[kindOf(&p.Regions[i], bin)] += n
		sum += n
	}
	// The regions make up the footprint; if they do not, the tool's output
	// changed and the table would be wrong without looking it.
	if d := int64(sum) - int64(s.Total); d > int64(s.Total/50) || -d > int64(s.Total/50) {
		return s, fmt.Errorf("the regions add up to %d bytes and phys_footprint is %d", sum, s.Total)
	}
	return s, nil
}

// printTable prints the medians of the runs, in MB of 2^20 bytes as macOS's
// tools count them.
func printTable(w io.Writer, name string, runs []*result) {
	mb := func(f func(*result) uint64) string {
		v := make([]uint64, len(runs))
		for i, r := range runs {
			v[i] = f(r)
		}
		slices.Sort(v)
		s := fmt.Sprintf("%.1f", float64(v[len(v)/2])/(1<<20))
		if len(v) > 1 {
			s += fmt.Sprintf(" [%.1f–%.1f]", float64(v[0])/(1<<20), float64(v[len(v)-1])/(1<<20))
		}
		return s
	}
	cols := runs[0].Samples
	row := func(label string, bold bool, f func(s *split) uint64) {
		fmt.Fprintf(w, "| %s |", label)
		for i := range cols {
			v := mb(func(r *result) uint64 { return f(&r.Samples[i]) })
			if bold {
				v = "**" + v + "**"
			}
			fmt.Fprintf(w, " %s |", v)
		}
		fmt.Fprintln(w)
	}
	fmt.Fprintf(w, "| %s, MB |", name)
	for i := range cols {
		fmt.Fprintf(w, " %s |", cols[i].Name)
	}
	fmt.Fprintf(w, "\n|---|%s\n", strings.Repeat("---:|", len(cols)))
	for k := range numKinds {
		row(kindNames[k], false, func(s *split) uint64 { return s.Kinds[k] })
	}
	row("**phys_footprint**", true, func(s *split) uint64 { return s.Total })
	helpers := false
	for _, r := range runs {
		for i := range r.Samples {
			helpers = helpers || r.Samples[i].Helpers > 0
		}
	}
	if helpers {
		row("WebKit's processes (not in the sum)", false, func(s *split) uint64 { return s.Helpers })
	}
	if runs[0].Window != "" {
		fmt.Fprintf(w, "\nWindow: %s.", runs[0].Window)
	}
	fmt.Fprintf(w, "\nHighest phys_footprint of the run: %s MB. CPU: %.0f ms.", mb(func(r *result) uint64 { return r.Peak }), medianCPU(runs))
	if len(runs) > 1 {
		fmt.Fprintf(w, " Medians of %d copies, with their range.", len(runs))
	}
	fmt.Fprintln(w)
}

func medianCPU(runs []*result) float64 {
	v := make([]float64, len(runs))
	for i, r := range runs {
		v[i] = r.CPUms
	}
	slices.Sort(v)
	return v[len(v)/2]
}
