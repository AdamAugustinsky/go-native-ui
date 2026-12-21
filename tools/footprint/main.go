// Command footprint measures what an app's memory is made of while it is
// used: it builds the app, plays a session in it, and prints phys_footprint
// (Activity Monitor's "Memory") by kind at the start, in use and at rest,
// with the highest it ever was.
//
//	go run ./tools/footprint ./examples/notes            # sessions/notes.txt
//	go run ./tools/footprint -session none -use 20s ./cmd/pilot -- -bench
//	go run ./tools/footprint -C ~/src/zap -session ./demo.txt ./cmd/zapfast -- -demo
//	go run ./tools/footprint -copies 3 -json out.json bin/notes
//
// The app is a package (built stripped, as a development build: a session
// plays through the agent bridge, which release builds leave out) or a
// binary. What follows -- is passed to it. No permission is needed, and a
// locked screen is fine, but the window has the scale of the screen it opens
// on, and fewer drawables than on a screen that is on: the table says its size
// and scale, and numbers for a 2× window need a 2× screen.
//
// A session is a text file of one step a line, in the words of `gnui inspect
// do` (docs/GUIDE.md, "Driving an app through the bridge"):
//
//	# a comment
//	click ListItem "Launch meeting"
//	scroll List "" -400 x 20      20 times, a frame apart
//	repeat 5                      the lines up to end, 5 times
//	sleep 500ms
//	sample scrolled               a column of its own in the table
//	end
//
// The built-in sessions are named after the app (sessions/); -session names
// another or a file, and "none" plays nothing: the app is measured after
// -use, for one that plays a session of its own (-bench).
//
// Every run ends -idle after the session (default 35s, because macOS charges
// a process for drawables it has given back until about 30 s after launch).
// -copies prints the medians of that many copies: at the same time without a
// session (memory, unlike time, does not suffer from company), one after
// another with one, because windows that cover each other draw no frames.
package main

import (
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"gonativeui/internal/inspectwire"
)

//go:embed sessions
var builtin embed.FS

type options struct {
	use, idle, settle, timeout time.Duration
	steps                      []line
	bridge                     bool
	env                        []string
	verbose                    bool
}

func main() {
	dir := flag.String("C", "", "the module to build the package in (default: here)")
	session := flag.String("session", "", `a built-in session, a file, or "none" (default: the built-in one named after the app, if there is one)`)
	copies := flag.Int("copies", 1, "how many copies of the app to measure; the table has their medians")
	tags := flag.String("tags", "", "build tags")
	jsonOut := flag.String("json", "", "also write the runs as JSON to this file")
	scratch := flag.String("scratch", "", "where the binary and the sockets go (default: a new temporary directory, removed at the end)")
	var o options
	flag.DurationVar(&o.settle, "start", 2*time.Second, "how long after the window's first frame the start is sampled")
	flag.DurationVar(&o.use, "use", 0, "keep the app in use this long after the session before that sample (with -session none: how long it plays its own)")
	flag.DurationVar(&o.idle, "idle", 35*time.Second, "how long after the session the idle sample is taken")
	flag.DurationVar(&o.timeout, "timeout", 2*time.Minute, "give up on a session that takes longer")
	flag.BoolVar(&o.verbose, "v", false, "pass the app's output through")
	flag.Func("env", "KEY=VALUE for the app (repeat for more)", func(s string) error { o.env = append(o.env, s); return nil })
	flag.Parse()
	if flag.NArg() == 0 || *copies < 1 {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(o, *dir, *session, *tags, *jsonOut, *scratch, *copies, flag.Arg(0), appArgs(flag.Args()[1:])); err != nil {
		fmt.Fprintln(os.Stderr, "footprint:", err)
		os.Exit(1)
	}
}

func appArgs(a []string) []string {
	if len(a) > 0 && a[0] == "--" {
		return a[1:]
	}
	return a
}

func run(o options, dir, session, tags, jsonOut, scratch string, copies int, target string, args []string) error {
	if scratch == "" {
		d, err := os.MkdirTemp("", "gnui-fp")
		if err != nil {
			return err
		}
		defer os.RemoveAll(d)
		scratch = d
	} else if err := os.MkdirAll(scratch, 0o700); err != nil {
		return err
	}
	name := strings.TrimSuffix(filepath.Base(target), ".exe")
	src, err := findSession(session, name)
	if err != nil {
		return err
	}
	if src != "" {
		if o.steps, err = parseSession(src); err != nil {
			return err
		}
		o.bridge = true
	}
	bin := target
	if st, err := os.Stat(target); err != nil || st.IsDir() || dir != "" {
		if bin, err = filepath.Abs(filepath.Join(scratch, name)); err != nil {
			return err
		}
		cmd := exec.Command("go", "build", "-trimpath", "-ldflags=-s -w", "-tags", tags, "-o", bin, target)
		cmd.Dir, cmd.Stderr = dir, os.Stderr
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("go build %s: %w", target, err)
		}
	}
	if bin, err = filepath.Abs(bin); err != nil {
		return err
	}
	runs := make([]*result, copies)
	errs := make([]error, copies)
	var wg sync.WaitGroup
	for i := range runs {
		one := func() { runs[i], errs[i] = measure(o, bin, args, filepath.Join(scratch, fmt.Sprintf("s%d", i))) }
		if o.bridge {
			one()
			continue
		}
		wg.Go(one)
		time.Sleep(300 * time.Millisecond) // so that the launches do not compete
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return err
	}
	if jsonOut != "" {
		b, err := json.MarshalIndent(runs, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(jsonOut, append(b, '\n'), 0o644); err != nil {
			return err
		}
	}
	printTable(os.Stdout, name, runs)
	return nil
}

// findSession returns the text of the session to play, "" for none.
func findSession(session, app string) (string, error) {
	switch session {
	case "none":
		return "", nil
	case "":
		b, err := builtin.ReadFile("sessions/" + app + ".txt")
		if err != nil {
			return "", nil
		}
		return string(b), nil
	}
	if b, err := builtin.ReadFile("sessions/" + session + ".txt"); err == nil {
		return string(b), nil
	}
	b, err := os.ReadFile(session)
	return string(b), err
}

// measure runs one copy of the app through its session.
func measure(o options, bin string, args []string, sockDir string) (*result, error) {
	cmd := exec.Command(bin, args...)
	cmd.Env = append(os.Environ(), o.env...)
	if o.verbose {
		cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	} else {
		cmd.Stdout = io.Discard
	}
	sock := filepath.Join(sockDir, "b")
	if o.bridge {
		if err := os.MkdirAll(sockDir, 0o700); err != nil {
			return nil, err
		}
		defer os.RemoveAll(sockDir)
		cmd.Env = append(cmd.Env, "GNUI_INSPECT="+sock)
	}
	before := webKitHelpers()
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	defer func() {
		cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-exited:
		case <-time.After(3 * time.Second):
			cmd.Process.Kill()
			<-exited
		}
	}()
	r := &result{pid: cmd.Process.Pid, helpersBefore: before}
	gone := func(err error) error {
		select {
		case e := <-exited:
			exited <- e
			return fmt.Errorf("the app ended during the run (%v)", e)
		default:
			return err
		}
	}
	if o.bridge {
		w, err := waitForWindow(sock, 20*time.Second)
		if err != nil {
			return nil, gone(err)
		}
		r.Window = fmt.Sprintf("%d×%d px at %g×", w.Width, w.Height, w.Scale)
	}
	time.Sleep(o.settle)
	if err := r.sample("start"); err != nil {
		return nil, gone(err)
	}
	if err := play(sock, o.steps, r, time.Now().Add(o.timeout)); err != nil {
		return nil, gone(err)
	}
	time.Sleep(o.use)
	if err := r.sample("in use"); err != nil {
		return nil, gone(err)
	}
	time.Sleep(o.idle)
	if err := r.sample("idle"); err != nil {
		return nil, gone(err)
	}
	return r, r.finish()
}

// waitForWindow waits until a window has drawn a frame.
func waitForWindow(sock string, limit time.Duration) (w inspectwire.Window, err error) {
	try := func() error {
		c, err := inspectwire.Dial(sock, time.Second)
		if err != nil {
			return err
		}
		defer c.Close()
		r, err := c.Call(&inspectwire.Request{Op: inspectwire.OpWindows}, 5*time.Second)
		switch {
		case err != nil:
			return err
		case !r.OK:
			return r.Error
		case len(r.Windows) == 0 || r.Windows[0].Frame == 0:
			return errors.New("no frame drawn")
		}
		w = r.Windows[0]
		return nil
	}
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if err = try(); err == nil {
			return w, nil
		}
	}
	return w, fmt.Errorf("no window after %v: %w", limit, err)
}

// play plays the session's steps and takes the samples it asks for. The steps
// between two samples or sleeps go in one request: a request of its own costs
// each step two more frames, which take most of a second when the display is
// asleep.
func play(sock string, steps []line, r *result, deadline time.Time) error {
	if len(steps) == 0 {
		return nil
	}
	c, err := inspectwire.Dial(sock, time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	for len(steps) > 0 {
		l := steps[0]
		if l.sleep > 0 || l.sample != "" {
			time.Sleep(l.sleep)
			if l.sample != "" {
				if err := r.sample(l.sample); err != nil {
					return err
				}
			}
			steps = steps[1:]
			continue
		}
		left := min(time.Until(deadline), 2*time.Minute) // the bridge takes no longer one
		if left <= 0 {
			return fmt.Errorf("session line %d (%s): out of time (-timeout)", l.n, l.text)
		}
		req := inspectwire.Request{Op: inspectwire.OpDo, TimeoutMs: int(left / time.Millisecond)}
		for _, l := range steps[:min(len(steps), maxBatch)] {
			if l.sleep > 0 || l.sample != "" {
				break
			}
			req.Steps = append(req.Steps, l.step)
		}
		resp, err := c.Call(&req, left+5*time.Second)
		if err != nil {
			return err
		}
		if !resp.OK {
			if i := resp.Error.Step; i != nil && *i < len(req.Steps) {
				l = steps[*i]
			}
			return fmt.Errorf("session line %d (%s): %w", l.n, l.text, resp.Error)
		}
		steps = steps[len(req.Steps):]
	}
	return nil
}

// maxBatch keeps a request well under the bridge's 64 KiB.
const maxBatch = 200
