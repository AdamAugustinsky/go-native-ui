package systemaudio

import (
	"encoding/binary"
	"errors"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestToStereo16(t *testing.T) {
	buf := func() []int16 { return make([]int16, 0, 64) }
	// interleaved stereo
	got := toStereo16(buf(), []float32{0.5, -0.5, 1, -1}, 2, nil, false)
	if want := []int16{16383, -16383, 32767, -32767}; !slices.Equal(got, want) {
		t.Errorf("stereo: %v, want %v", got, want)
	}
	// more channels: the first two; a trailing partial frame is not read
	got = toStereo16(buf(), []float32{0.1, 0.2, 9, 9, 0.3, 0.4, 9, 9, 0.5}, 4, nil, false)
	if want := []int16{3276, 6553, 9830, 13106}; !slices.Equal(got, want) {
		t.Errorf("4 channels: %v, want %v", got, want)
	}
	// mono goes to both sides
	got = toStereo16(buf(), []float32{0.25, -0.25}, 1, nil, false)
	if want := []int16{8191, 8191, -8191, -8191}; !slices.Equal(got, want) {
		t.Errorf("mono: %v, want %v", got, want)
	}
	// planar: the tap's buffer is the right, the one before it the left
	got = toStereo16(buf(), []float32{0.5, 0.5}, 1, []float32{-0.5, -0.5}, true)
	if want := []int16{-16383, 16383, -16383, 16383}; !slices.Equal(got, want) {
		t.Errorf("planar: %v, want %v", got, want)
	}
	// planar without a left buffer: the one channel on both sides
	got = toStereo16(buf(), []float32{0.5}, 1, nil, true)
	if want := []int16{16383, 16383}; !slices.Equal(got, want) {
		t.Errorf("planar alone: %v, want %v", got, want)
	}
	// out of range and NaN
	nan := float32(math.NaN())
	got = toStereo16(buf(), []float32{4, -4, nan, float32(math.Inf(1))}, 2, nil, false)
	if want := []int16{32767, -32767, 0, 32767}; !slices.Equal(got, want) {
		t.Errorf("clamp: %v, want %v", got, want)
	}
	// never past the buffer's capacity
	small := make([]int16, 0, 5)
	got = toStereo16(small, make([]float32, 100), 2, nil, false)
	if len(got) != 4 || cap(got) != 5 {
		t.Errorf("bounded: len %d cap %d, want 4 and 5", len(got), cap(got))
	}
}

func TestLittleEndian(t *testing.T) {
	got := littleEndian(nil, []int16{1, -2, 32767, -32768})
	want := []byte{0x01, 0x00, 0xfe, 0xff, 0xff, 0x7f, 0x00, 0x80}
	if !slices.Equal(got, want) {
		t.Errorf("%x, want %x", got, want)
	}
}

// A device that says 48 kHz and delivers 16 kHz (a headset in a call) is sent
// as 16 kHz.
func TestCadenceIsTheRateDelivered(t *testing.T) {
	run := func(c *cadence, start, step float64, frames int) (int, bool) {
		for i := 0; i <= 110; i++ {
			if r, ok := c.feed(start+float64(i)*step, frames); ok {
				return r, true
			}
		}
		return 0, false
	}
	var c cadence
	if r, ok := run(&c, 0, 0.01, 160); !ok || r != 16000 {
		t.Errorf("16 kHz: %d %v", r, ok)
	}
	// nothing played for a while: the pause is not counted into the next second
	if r, ok := run(&c, 5, 0.0106667, 512); !ok || r != 48000 {
		t.Errorf("48 kHz after a pause: %d %v", r, ok)
	}
	// a rate no device runs at changes nothing
	var d cadence
	if r, ok := run(&d, 0, 0.01, 300); ok {
		t.Errorf("30 kHz is no device's rate, got %d", r)
	}
}

// ---- lifecycle, against a fake system ----

type fakeBackend struct {
	mu      sync.Mutex
	rates   []int // the rate of each capture opened, in turn (last repeats)
	fail    []error
	opened  []*fakeCapture
	refused bool
}

func (b *fakeBackend) supported() bool { return !b.refused }

func (b *fakeBackend) open(f *feeder) (capture, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(b.opened)
	if n < len(b.fail) && b.fail[n] != nil {
		b.opened = append(b.opened, nil)
		return nil, b.fail[n]
	}
	r := b.rates[min(n, len(b.rates)-1)]
	c := &fakeCapture{r: r, f: f}
	b.opened = append(b.opened, c)
	return c, nil
}

func (b *fakeBackend) capture(i int) *fakeCapture {
	b.mu.Lock()
	defer b.mu.Unlock()
	if i >= len(b.opened) {
		return nil
	}
	return b.opened[i]
}

func (b *fakeBackend) opens() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.opened)
}

type fakeCapture struct {
	r      int
	f      *feeder
	isOld  atomic.Bool
	closes atomic.Int32
}

func (c *fakeCapture) rate() int   { return c.r }
func (c *fakeCapture) stale() bool { return c.isOld.Load() }
func (c *fakeCapture) close() {
	c.closes.Add(1)
	c.f.kill()
}

// play feeds frames of a constant value as the audio thread would, in calls
// of 10 ms.
func (c *fakeCapture) play(frames int, v float32) {
	call := max(c.r/100, 1)
	tap := make([]float32, call*2)
	for i := range tap {
		tap[i] = v
	}
	for frames > 0 {
		n := min(call, frames)
		c.f.feed(tap[:n*2], 2, nil)
		frames -= n
	}
}

type block struct {
	pcm            []byte
	rate, channels int
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestStartUnsupported(t *testing.T) {
	_, err := start(&fakeBackend{refused: true}, func([]byte, int, int) {}, nil, time.Hour)
	if !errors.Is(err, ErrUnsupported) || !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("err = %v", err)
	}
	if _, err := start(&fakeBackend{rates: []int{48000}}, nil, nil, time.Hour); err == nil {
		t.Fatal("Start without onPCM should fail")
	}
	want := &StatusError{Op: "AudioHardwareCreateProcessTap", Status: -1}
	if _, err := start(&fakeBackend{rates: []int{48000}, fail: []error{want}}, func([]byte, int, int) {}, nil, time.Hour); err != want {
		t.Fatalf("a refused open: %v", err)
	}
}

func TestDeliversBlocks(t *testing.T) {
	be := &fakeBackend{rates: []int{48000}}
	got := make(chan block, 16)
	s, err := start(be, func(pcm []byte, rate, ch int) {
		got <- block{append([]byte(nil), pcm...), rate, ch}
	}, func(error) { t.Error("onEnd on a stream that did not end") }, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	be.capture(0).play(1920, 0.5) // 40 ms: one block
	b := <-got
	if b.rate != 48000 || b.channels != 2 || len(b.pcm) != 1920*4 {
		t.Fatalf("block: rate %d channels %d bytes %d", b.rate, b.channels, len(b.pcm))
	}
	if v := int16(binary.LittleEndian.Uint16(b.pcm[len(b.pcm)-2:])); v != 16383 {
		t.Errorf("sample %d, want 16383", v)
	}
	if st := s.Stats(); st.Frames != 1920 || st.Peak != 16383 || st.Rate != 48000 {
		t.Errorf("stats %+v", st)
	}
	// less than a block waits for more
	be.capture(0).play(480, 0.1)
	select {
	case b := <-got:
		t.Fatalf("a block of %d bytes before 40 ms", len(b.pcm))
	case <-time.After(30 * time.Millisecond):
	}
}

func TestCloseIsIdempotentAndFinal(t *testing.T) {
	be := &fakeBackend{rates: []int{48000}}
	var calls atomic.Int32
	s, err := start(be, func([]byte, int, int) { calls.Add(1) }, func(error) { t.Error("onEnd after Close") }, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	c := be.capture(0)
	s.Close()
	s.Close()
	var nilStream *Stream
	nilStream.Close()
	if n := c.closes.Load(); n != 1 {
		t.Fatalf("native capture closed %d times", n)
	}
	// a late call of the audio thread reaches nothing
	c.isOld.Store(true)
	c.play(48000, 0.5)
	time.Sleep(20 * time.Millisecond)
	if calls.Load() != 0 || s.Stats().Frames != 0 {
		t.Fatalf("delivered after Close: %d calls, %d frames", calls.Load(), s.Stats().Frames)
	}
	if be.opens() != 1 {
		t.Fatal("a closed stream was built again")
	}
}

func TestCloseInsideCallback(t *testing.T) {
	be := &fakeBackend{rates: []int{48000}}
	done := make(chan struct{})
	var s *Stream
	var ready sync.WaitGroup
	ready.Add(1)
	s, err := start(be, func([]byte, int, int) {
		ready.Wait()
		s.Close()
		close(done)
	}, nil, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	ready.Done()
	be.capture(0).play(1920, 0.5)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close inside onPCM did not return")
	}
	if be.capture(0).closes.Load() != 1 {
		t.Fatal("capture not closed")
	}
}

// The output device changed (a headset went into call mode): the capture is
// built again at the new rate, the old one closed and fed no more.
func TestRebuildsWhenStale(t *testing.T) {
	be := &fakeBackend{rates: []int{48000, 16000}}
	got := make(chan block, 64)
	s, err := start(be, func(pcm []byte, rate, ch int) { got <- block{nil, rate, ch} }, func(err error) { t.Errorf("onEnd: %v", err) }, 2*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	old := be.capture(0)
	old.isOld.Store(true)
	eventually(t, "the rebuild", func() bool { return be.opens() == 2 })
	eventually(t, "the rate", func() bool { return s.Stats().Rebuilds == 1 && s.Stats().Rate == 16000 })
	if old.closes.Load() != 1 {
		t.Fatal("old capture not closed")
	}
	old.play(4800, 0.5) // late calls of the old device
	be.capture(1).play(640, 0.5)
	b := <-got
	if b.rate != 16000 {
		t.Fatalf("block at %d Hz after the rebuild", b.rate)
	}
	if f := s.Stats().Frames; f != 640 {
		t.Fatalf("frames %d: the old device's late calls were counted", f)
	}
}

// The capture cannot be built again: onEnd once, the stream is over.
func TestEndsWhenRebuildFails(t *testing.T) {
	why := &StatusError{Op: "AudioHardwareCreateAggregateDevice", Status: 560227702}
	be := &fakeBackend{rates: []int{48000}, fail: []error{nil, why}}
	ends := make(chan error, 4)
	s, err := start(be, func([]byte, int, int) {}, func(err error) { ends <- err }, 2*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	be.capture(0).isOld.Store(true)
	select {
	case err := <-ends:
		if err != why {
			t.Fatalf("onEnd(%v), want %v", err, why)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no onEnd")
	}
	s.Close() // after the end: nothing more
	time.Sleep(20 * time.Millisecond)
	if len(ends) != 0 || be.opens() != 2 || be.capture(0).closes.Load() != 1 {
		t.Fatalf("after the end: %d more ends, %d opens, %d closes", len(ends), be.opens(), be.capture(0).closes.Load())
	}
}

// An app that does not take its blocks (stuck) costs at most a second of
// sound, dropped from the oldest.
func TestBoundedWhenAppStuck(t *testing.T) {
	be := &fakeBackend{rates: []int{48000}}
	stuck := make(chan struct{})
	entered := make(chan struct{}, 1)
	s, err := start(be, func([]byte, int, int) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-stuck
	}, nil, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	defer close(stuck)
	c := be.capture(0)
	c.play(1920, 0.5)
	<-entered // the app holds the first block
	c.play(48000*5, 0.5)
	s.buf.mu.Lock()
	waiting := len(s.buf.s)
	s.buf.mu.Unlock()
	if waiting > 48000*2 || cap(s.buf.s) != maxSamples {
		t.Fatalf("%d samples waiting (cap %d): the buffer grew", waiting, cap(s.buf.s))
	}
	if st := s.Stats(); st.Dropped == 0 || st.Frames != 1920+48000*5 {
		t.Fatalf("stats %+v", st)
	}
}

// The audio thread's work allocates nothing.
func TestFeedAllocatesNothing(t *testing.T) {
	be := &fakeBackend{rates: []int{48000}}
	s, err := start(be, func([]byte, int, int) {}, nil, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	f := be.capture(0).f
	tap := make([]float32, 512*2)
	if n := testing.AllocsPerRun(200, func() { f.feed(tap, 2, nil) }); n != 0 {
		t.Fatalf("feed allocates %v times per call", n)
	}
}
