// Package systemaudio captures the sound the computer plays, minus this
// app's own (the voices of a call the app is playing, which would come back
// to the others as an echo), as 16-bit PCM for a page or a call that shares
// the screen.
//
//	if systemaudio.Supported() {
//		s, err := systemaudio.Start(func(pcm []byte, rate, channels int) {
//			buf := append([]byte(nil), pcm...) // pcm is reused after the call
//			post(func() { call.sendAudio(buf, rate, channels) })
//		}, func(err error) {
//			post(func() { call.audioEnded(err) })
//		})
//		...
//		s.Close() // the share ends; safe more than once, from any goroutine
//	}
//
// # What the app owns
//
// The package asks for nothing and shows nothing. The app decides when to
// capture (an explicit user action), explains it, and carries the usage
// description (macOS: NSAudioCaptureUsageDescription in Info.plist). macOS
// asks the person once ("System Audio Recording"); a capture without the
// permission does not fail, it gives silence. Stats tells an app that wants
// to hint at that: blocks arriving with Peak still 0 after a few seconds.
//
// # Callbacks
//
// onPCM and onEnd run one at a time on a goroutine of the stream, never on
// the audio thread and never on the main thread. pcm is interleaved signed
// 16-bit little-endian, channels is 2, rate is the rate the samples really
// arrive at; pcm is valid only during the call (copy it to keep it). Blocks
// come about 25 times a second while something plays; the device does not run
// for silence, so then none come.
//
// onEnd runs at most once, when the capture cannot go on (the output device
// changed and the capture could not be built again on the new one); it never
// runs after Close. Close stops the native capture before it returns and may
// be called from inside a callback. A callback the stream had already begun
// to hand over when Close was called may still finish after Close returns;
// none begins later.
//
// # Bounds
//
// The audio thread converts into a fixed buffer of one second at the highest
// rate a device runs at, and never allocates or blocks on the app. When the
// app falls more than a second behind, the old sound is dropped (Stats.Dropped)
// rather than queued.
//
// # What each OS does
//
//   - macOS 14.2 or later, Apple silicon: a Core Audio process tap of every
//     process except this one and the WebKit processes it is responsible for,
//     read through a private aggregate device that holds the default output
//     device (without it the tap gives only zeros) and the tap. The capture
//     runs on the output device's clock, so the rate is the aggregate's, then
//     the rate the samples are measured to arrive at (a Bluetooth headset in
//     hands-free mode delivers 16 or 24 kHz while the tap's format says 48).
//     Every two seconds the stream looks at the default output device, its
//     rate and this app's audio processes, and builds the capture again when
//     any changed.
//   - Other systems: Supported is false and Start returns ErrUnsupported.
package systemaudio

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

var (
	// ErrUnsupported: this system cannot capture its own sound here. It
	// matches errors.ErrUnsupported.
	ErrUnsupported = fmt.Errorf("systemaudio: %w", errors.ErrUnsupported)
	// ErrNoOutput: the computer has no sound output device to capture.
	ErrNoOutput = errors.New("systemaudio: no sound output device")
	// ErrFormat: the system gave the sound in a format this package does
	// not read.
	ErrFormat = errors.New("systemaudio: unsupported capture format")
)

// StatusError is a refusal from the system's audio API.
type StatusError struct {
	Op     string // the call that failed, e.g. "AudioHardwareCreateProcessTap"
	Status int32  // OSStatus on macOS
}

// Error names the call that failed and the status it gave.
func (e *StatusError) Error() string {
	return fmt.Sprintf("systemaudio: %s failed (status %d)", e.Op, e.Status)
}

// Supported reports whether this system can capture its own sound.
func Supported() bool { return osBackend.supported() }

// Stats is what a stream has carried so far.
type Stats struct {
	Rate     int    // the rate blocks are sent at now
	Frames   uint64 // stereo frames captured
	Peak     int    // the loudest sample, of 32767; 0 means only silence so far
	Dropped  uint64 // frames dropped because the app fell a second behind
	Rebuilds int    // times the capture was built again after a device change
}

// Stream is a capture in progress.
type Stream struct {
	onPCM func(pcm []byte, rate, channels int)
	onEnd func(error)
	be    backend

	op     sync.Mutex // serialises the native work: open, stale, close
	cur    capture
	state  atomic.Int32
	endErr error // set before done is closed when state is ended
	done   chan struct{}
	wake   chan struct{}

	buf      pcmBuffer
	rate     atomic.Int32
	frames   atomic.Uint64
	peak     atomic.Int32
	dropped  atomic.Uint64
	rebuilds atomic.Int32

	every time.Duration
}

const (
	running = iota
	closed
	ended
)

// Start begins capturing. It blocks while the system builds the capture
// (tens of milliseconds); calling it off the main thread keeps the UI
// smooth. Each Stream is a capture of its own; the app normally keeps one.
func Start(onPCM func(pcm []byte, rate, channels int), onEnd func(error)) (*Stream, error) {
	return start(osBackend, onPCM, onEnd, watchEvery)
}

// watchEvery is how often a stream looks for a changed output device.
const watchEvery = 2 * time.Second

func start(be backend, onPCM func([]byte, int, int), onEnd func(error), every time.Duration) (*Stream, error) {
	if onPCM == nil {
		return nil, errors.New("systemaudio: Start needs onPCM")
	}
	if !be.supported() {
		return nil, ErrUnsupported
	}
	s := &Stream{onPCM: onPCM, onEnd: onEnd, be: be, done: make(chan struct{}), wake: make(chan struct{}, 1), every: every}
	s.buf.init()
	c, err := be.open(s.newFeeder())
	if err != nil {
		return nil, err
	}
	s.cur = c
	s.rate.Store(int32(c.rate()))
	go s.deliver()
	go s.watch()
	return s, nil
}

// Close stops the capture. It is safe to call more than once, from any
// goroutine, and from inside onPCM or onEnd; after it returns the system no
// longer captures and onEnd will not run.
func (s *Stream) Close() {
	if s == nil {
		return
	}
	s.op.Lock()
	defer s.op.Unlock()
	if !s.state.CompareAndSwap(running, closed) {
		return
	}
	close(s.done)
	if s.cur != nil {
		s.cur.close()
		s.cur = nil
	}
}

// Stats reports what the stream has carried so far.
func (s *Stream) Stats() Stats {
	return Stats{
		Rate:     int(s.rate.Load()),
		Frames:   s.frames.Load(),
		Peak:     int(s.peak.Load()),
		Dropped:  s.dropped.Load(),
		Rebuilds: int(s.rebuilds.Load()),
	}
}

// watch builds the capture again when what it was built on changed, and ends
// the stream when that fails.
func (s *Stream) watch() {
	t := time.NewTicker(s.every)
	defer t.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-t.C:
		}
		s.op.Lock()
		if s.state.Load() != running {
			s.op.Unlock()
			return
		}
		if !s.cur.stale() {
			s.op.Unlock()
			continue
		}
		s.cur.close()
		s.cur = nil
		s.buf.reset() // samples of the old device, at its rate
		c, err := s.be.open(s.newFeeder())
		if err != nil {
			s.endErr = err
			s.state.Store(ended)
			close(s.done)
			s.op.Unlock()
			return
		}
		s.cur = c
		s.rate.Store(int32(c.rate()))
		s.rebuilds.Add(1)
		s.op.Unlock()
	}
}

// deliver hands the captured blocks, and the end, to the app, one call at a
// time.
func (s *Stream) deliver() {
	var samples []int16
	var out []byte
	for {
		select {
		case <-s.done:
			if s.state.Load() == ended && s.onEnd != nil {
				s.onEnd(s.endErr)
			}
			return
		case <-s.wake:
		}
		samples = s.buf.take(samples[:0])
		if len(samples) == 0 || s.state.Load() != running {
			continue
		}
		out = littleEndian(out[:0], samples)
		s.onPCM(out, int(s.rate.Load()), 2)
	}
}

// signal asks the delivering goroutine to send what waits; it never blocks.
func (s *Stream) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// The highest rate a sound device runs at, and so the buffer's size: a second
// of stereo at it.
const (
	maxRate    = 192000
	maxSamples = maxRate * 2
)

// rates are the rates sound devices run at.
var rates = [...]int{8000, 11025, 12000, 16000, 22050, 24000, 32000, 44100, 48000, 88200, 96000, 176400, 192000}

func knownRate(r int) bool {
	for _, k := range rates {
		if k == r {
			return true
		}
	}
	return false
}

// pcmBuffer is where the audio thread leaves interleaved stereo for the
// delivering goroutine. Its memory is allocated once.
type pcmBuffer struct {
	mu sync.Mutex
	s  []int16 // len is what waits
}

func (b *pcmBuffer) init() { b.s = make([]int16, 0, maxSamples) }

func (b *pcmBuffer) reset() {
	b.mu.Lock()
	b.s = b.s[:0]
	b.mu.Unlock()
}

// take appends what waits to dst and empties the buffer.
func (b *pcmBuffer) take(dst []int16) []int16 {
	b.mu.Lock()
	dst = append(dst, b.s...)
	b.s = b.s[:0]
	b.mu.Unlock()
	return dst
}

// feeder is one capture's way into its stream, used by the audio thread.
// After kill it writes nothing more, so a call already under way when the
// capture closes cannot leave samples of an old device behind.
type feeder struct {
	s       *Stream
	dead    bool // under s.buf.mu
	cadence cadence
	started time.Time
	planar  bool
}

func (s *Stream) newFeeder() *feeder { return &feeder{s: s, started: time.Now()} }

// kill stops the feeder writing; the capture calls it when it closes.
func (f *feeder) kill() {
	f.s.buf.mu.Lock()
	f.dead = true
	f.s.buf.mu.Unlock()
}

// feed takes one call of the audio thread: the device's last stream (the
// tap's) and, for planar formats, the one before it (its left channel). It
// allocates nothing and does not wait on the app.
func (f *feeder) feed(tap []float32, channels int, prev []float32) {
	s := f.s
	s.buf.mu.Lock()
	if f.dead {
		s.buf.mu.Unlock()
		return
	}
	rate := int(s.rate.Load())
	// the app fell a second behind (it is stuck): the old sound goes
	if len(s.buf.s) >= rate*2 || len(s.buf.s) >= maxSamples {
		s.dropped.Add(uint64(len(s.buf.s) / 2))
		s.buf.s = s.buf.s[:0]
	}
	before := len(s.buf.s)
	s.buf.s = toStereo16(s.buf.s, tap, channels, prev, f.planar)
	n := len(s.buf.s)
	peak := int32(0)
	for _, v := range s.buf.s[before:] {
		peak = max(peak, abs16(v))
	}
	s.buf.mu.Unlock()

	for {
		old := s.peak.Load()
		if peak <= old || s.peak.CompareAndSwap(old, peak) {
			break
		}
	}
	frames := (n - before) / 2
	s.frames.Add(uint64(frames))
	if r, ok := f.cadence.feed(time.Since(f.started).Seconds(), frames); ok {
		s.rate.Store(int32(r))
		rate = r
	}
	if n >= rate/25*2 { // 40 ms
		s.signal()
	}
}

// toStereo16 appends the frames of one call as interleaved signed 16-bit
// stereo, as far as dst's capacity allows (it never grows dst). tap is the
// tap's stream: interleaved with channels channels, or, when planar, one
// channel (the right, or the only one), with prev the left.
func toStereo16(dst []int16, tap []float32, channels int, prev []float32, planar bool) []int16 {
	room := (cap(dst) - len(dst)) / 2
	if planar || channels < 2 {
		right, left := tap, tap
		if planar && prev != nil {
			left = prev
		}
		n := min(len(left), room)
		for i := range n {
			r := left[i]
			if i < len(right) {
				r = right[i]
			}
			dst = append(dst, to16(left[i]), to16(r))
		}
		return dst
	}
	n := min(len(tap)/channels, room)
	for i := range n {
		dst = append(dst, to16(tap[i*channels]), to16(tap[i*channels+1]))
	}
	return dst
}

func to16(x float32) int16 {
	switch {
	case x != x: // NaN
		return 0
	case x >= 1:
		return 32767
	case x <= -1:
		return -32767
	}
	return int16(x * 32767)
}

func abs16(v int16) int32 {
	a := int32(v)
	if a < 0 {
		return -a
	}
	return a
}

// littleEndian appends samples as signed 16-bit little-endian bytes.
func littleEndian(dst []byte, samples []int16) []byte {
	for _, v := range samples {
		dst = append(dst, byte(v), byte(uint16(v)>>8))
	}
	return dst
}

// cadence is the rate samples really arrive at: the frames of a second of
// calls over the time they took. A device that says one rate and delivers at
// another is believed for what it delivers.
type cadence struct {
	have        bool
	since, last float64 // seconds: when this second began, and the last call
	frames      uint64
}

// feed records a call at `at` seconds that brought frames. Once a second it
// returns the rate of that second, when it is one a device runs at (within
// 3%).
func (c *cadence) feed(at float64, frames int) (int, bool) {
	// the first call, or the device stopped a while (nothing played): that
	// silence is no part of a rate
	if !c.have || at-c.last > 0.2 {
		*c = cadence{have: true, since: at, last: at}
		return 0, false
	}
	c.frames += uint64(frames)
	c.last = at
	if at-c.since < 1 {
		return 0, false
	}
	measured := float64(c.frames) / (at - c.since)
	c.since, c.frames = at, 0
	for _, r := range rates {
		if d := measured/float64(r) - 1; d < 0.03 && d > -0.03 {
			return r, true
		}
	}
	return 0, false
}

// backend is the system's side: the real one per OS, a fake in tests.
type backend interface {
	supported() bool
	// open builds a capture that feeds f until it is closed.
	open(f *feeder) (capture, error)
}

// capture is one built capture.
type capture interface {
	rate() int   // the rate to send at first
	stale() bool // what it was built on changed: build it again
	close()      // stop and destroy it; f is fed no more once it returns
}
