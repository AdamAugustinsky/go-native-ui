//go:build darwin

package systemaudio

import (
	"math"
	"os"
	"slices"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"

	"gonativeui/internal/cf"
	"gonativeui/internal/ffi"
)

// macOS: a Core Audio process tap (14.2+) read through a private aggregate
// device, all through internal/cf and internal/ffi, no cgo.
//
// The aggregate holds the default output device and, beside it, the tap. The
// output device has to be there: an aggregate of the tap alone runs (its I/O
// proc is called, nothing fails) and every sample is zero. With it, the
// aggregate runs on the output device's clock while the tap's format goes on
// saying 48 kHz, so the rate sent is the aggregate's, then the measured one
// (cadence), and the capture is built again when the output device or its
// rate changes.
//
// The I/O proc is one ffi callback for the process. Core Audio calls it on
// its real-time thread with a registry id (never a Go pointer) as client
// data; it converts into the stream's fixed buffer and signals a channel
// without blocking. A capture leaves the registry and stops its feeder before
// it destroys anything, so a late or in-flight call reaches nothing.
//
// Open, stale and close run on whatever goroutine calls them (Start, the
// watcher, Close) with a frame of internal/cf of their own; Core Audio's
// object API and these Foundation objects are thread-safe.

type osDarwin struct{}

var osBackend backend = osDarwin{}

func fourcc(s string) uint32 {
	return uint32(s[0])<<24 | uint32(s[1])<<16 | uint32(s[2])<<8 | uint32(s[3])
}

var (
	selGlobal      = fourcc("glob")
	selProcessList = fourcc("prs#")
	selProcessPID  = fourcc("ppid")
	selProcessBID  = fourcc("pbid")
	selDefaultOut  = fourcc("dOut")
	selDeviceUID   = fourcc("uid ")
	selNominalRate = fourcc("nsrt")
	selTapFormat   = fourcc("tfmt")
	fmtLinearPCM   = fourcc("lpcm")
)

const (
	systemObject = 1 // kAudioObjectSystemObject
	flagFloat    = 1 // kAudioFormatFlagIsFloat
	flagPlanar   = 1 << 5
	maxBuffers   = 64 // more buffers than any device has: a corrupt list
	tapName      = "System sound (shared)"
)

var ca struct {
	once sync.Once
	ok   bool

	getSize, get                   uintptr
	createTap, destroyTap          uintptr
	createAgg, destroyAgg          uintptr
	createProc, destroyProc        uintptr
	start, stop                    uintptr
	responsible                    uintptr // libsystem, outside the public headers; may be 0
	clsTap, clsNumber, clsUUID     uintptr
	selAlloc, selInitExcl, selRel  uintptr
	selNumber, selUUID, selUUIDStr uintptr
	selSetUUID, selSetName         uintptr
	selSetPrivate, selSetMute      uintptr
	yes, no                        uintptr
	ioProc                         uintptr
}

func load() bool {
	ca.once.Do(func() {
		if cf.Init() != nil {
			return
		}
		lib, err := cf.Framework("CoreAudio")
		if err != nil {
			return
		}
		bad := false
		sym := func(name string) uintptr {
			p := cf.Sym(lib, name)
			bad = bad || p == 0
			return p
		}
		ca.getSize, ca.get = sym("AudioObjectGetPropertyDataSize"), sym("AudioObjectGetPropertyData")
		ca.createTap, ca.destroyTap = sym("AudioHardwareCreateProcessTap"), sym("AudioHardwareDestroyProcessTap")
		ca.createAgg, ca.destroyAgg = sym("AudioHardwareCreateAggregateDevice"), sym("AudioHardwareDestroyAggregateDevice")
		ca.createProc, ca.destroyProc = sym("AudioDeviceCreateIOProcID"), sym("AudioDeviceDestroyIOProcID")
		ca.start, ca.stop = sym("AudioDeviceStart"), sym("AudioDeviceStop")
		fr := cf.Acquire()
		defer cf.Release(fr)
		ca.clsTap = cf.Cls(fr, "CATapDescription") // macOS 14.2
		ca.clsNumber, ca.clsUUID = cf.Cls(fr, "NSNumber"), cf.Cls(fr, "NSUUID")
		ca.yes, ca.no = cf.Const(cf.CoreFoundation(), "kCFBooleanTrue"), cf.Const(cf.CoreFoundation(), "kCFBooleanFalse")
		if bad || ca.clsTap == 0 || ca.clsNumber == 0 || ca.clsUUID == 0 || ca.yes == 0 || ca.no == 0 {
			return
		}
		for _, s := range []struct {
			p    *uintptr
			name string
		}{
			{&ca.selAlloc, "alloc"}, {&ca.selInitExcl, "initStereoGlobalTapButExcludeProcesses:"},
			{&ca.selRel, "release"}, {&ca.selNumber, "numberWithUnsignedInt:"}, {&ca.selUUID, "UUID"},
			{&ca.selUUIDStr, "UUIDString"}, {&ca.selSetUUID, "setUUID:"}, {&ca.selSetName, "setName:"},
			{&ca.selSetPrivate, "setPrivate:"}, {&ca.selSetMute, "setMuteBehavior:"},
		} {
			*s.p = cf.Sel(fr, s.name)
		}
		if sys, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_NOW|purego.RTLD_GLOBAL); err == nil {
			ca.responsible = cf.Sym(sys, "responsibility_get_pid_responsible_for_pid")
		}
		ca.ioProc = ffi.NewCallback(onIO)
		ca.ok = true
	})
	return ca.ok
}

func (osDarwin) supported() bool { return load() }

// scratch is heap memory for the out parameters of one property call: a
// pooled object, so it is never on a goroutine stack (see internal/ffi).
type scratch struct {
	addr struct{ selector, scope, element uint32 }
	size uint32
	_    uint32
	out  [8]uint64 // up to an AudioStreamBasicDescription (40 bytes)
	ids  []uint32
}

var scratches = sync.Pool{New: func() any { return new(scratch) }}

// property reads a fixed-size global property of obj into sc.out; it
// reports whether exactly size bytes came.
func property(fr *ffi.Frame, sc *scratch, obj, selector uint32, size uint32) bool {
	sc.addr.selector, sc.addr.scope, sc.addr.element = selector, selGlobal, 0
	sc.out = [8]uint64{}
	sc.size = size
	st := int32(fr.Reset().Arg32(obj).ArgPtr(unsafe.Pointer(&sc.addr)).Arg32(0).Arg(0).
		ArgPtr(unsafe.Pointer(&sc.size)).ArgPtr(unsafe.Pointer(&sc.out[0])).Call(ca.get).R0())
	return st == 0 && sc.size == size
}

func readU32(fr *ffi.Frame, sc *scratch, obj, selector uint32) (uint32, bool) {
	if !property(fr, sc, obj, selector, 4) {
		return 0, false
	}
	return *(*uint32)(unsafe.Pointer(&sc.out[0])), true
}

func readF64(fr *ffi.Frame, sc *scratch, obj, selector uint32) (float64, bool) {
	if !property(fr, sc, obj, selector, 8) {
		return 0, false
	}
	return math.Float64frombits(sc.out[0]), true
}

// readCFString reads a CFString property; the caller owns (CFRelease) it.
func readCFString(fr *ffi.Frame, sc *scratch, obj, selector uint32) uintptr {
	if !property(fr, sc, obj, selector, 8) {
		return 0
	}
	return uintptr(sc.out[0])
}

// ownProcesses are the audio objects of this app: itself and the WebKit
// processes it is responsible for (its web views', which play the call),
// sorted. With no way to tell whose a WebKit process is, all of them are
// left out: another app's web view goes unheard, which beats an echo.
func ownProcesses(fr *ffi.Frame) []uint32 {
	sc := scratches.Get().(*scratch)
	defer scratches.Put(sc)
	sc.addr.selector, sc.addr.scope, sc.addr.element = selProcessList, selGlobal, 0
	sc.size = 0
	if fr.Reset().Arg32(systemObject).ArgPtr(unsafe.Pointer(&sc.addr)).Arg32(0).Arg(0).
		ArgPtr(unsafe.Pointer(&sc.size)).Call(ca.getSize).R0() != 0 || sc.size < 4 {
		return nil
	}
	sc.ids = make([]uint32, sc.size/4)
	if int32(fr.Reset().Arg32(systemObject).ArgPtr(unsafe.Pointer(&sc.addr)).Arg32(0).Arg(0).
		ArgPtr(unsafe.Pointer(&sc.size)).ArgPtr(unsafe.Pointer(&sc.ids[0])).Call(ca.get).R0()) != 0 {
		sc.ids = nil
		return nil
	}
	ids := sc.ids[:min(len(sc.ids), int(sc.size/4))]
	sc.ids = nil
	me := int32(os.Getpid())
	var own []uint32
	for _, id := range ids {
		v, ok := readU32(fr, sc, id, selProcessPID)
		if !ok {
			continue
		}
		pid := int32(v)
		if pid == me {
			own = append(own, id)
			continue
		}
		bid := readCFString(fr, sc, id, selProcessBID)
		webkit := strings.HasPrefix(cf.GoString(fr, bid), "com.apple.WebKit")
		cf.CFRelease(fr, bid)
		if webkit && (ca.responsible == 0 || int32(fr.Call1(ca.responsible, uintptr(pid))) == me) {
			own = append(own, id)
		}
	}
	slices.Sort(own)
	return own
}

// The captures the I/O proc can reach, by the id Core Audio gives back.
var registry struct {
	mu   sync.RWMutex
	next uintptr
	m    map[uintptr]*darwinCapture
}

type darwinCapture struct {
	id         uintptr
	f          *feeder
	tap        uint32
	device     uint32
	procID     uintptr
	output     uint32
	outputRate float64
	excluded   []uint32
	firstRate  int
	planar     bool
}

func (c *darwinCapture) rate() int { return c.firstRate }

func (osDarwin) open(f *feeder) (capture, error) {
	if !load() {
		return nil, ErrUnsupported
	}
	fr := cf.Acquire()
	defer cf.Release(fr)
	pop := cf.Pool(fr)
	defer pop()
	sc := scratches.Get().(*scratch)
	defer scratches.Put(sc)

	output, ok := readU32(fr, sc, systemObject, selDefaultOut)
	if !ok || output == 0 {
		return nil, ErrNoOutput
	}
	outputUID := readCFString(fr, sc, output, selDeviceUID)
	if outputUID == 0 {
		return nil, ErrNoOutput
	}
	defer cf.CFRelease(fr, outputUID)
	outputRate, _ := readF64(fr, sc, output, selNominalRate)
	excluded := ownProcesses(fr)

	// The tap: every process but ours, stereo, private, unmuted (the person
	// goes on hearing their computer).
	nums := make([]uintptr, len(excluded))
	for i, id := range excluded {
		nums[i] = cf.Msg(fr, ca.clsNumber, ca.selNumber, uintptr(id))
	}
	procs := cf.Array(fr, nums...)
	defer cf.CFRelease(fr, procs)
	desc := cf.Msg(fr, cf.Msg(fr, ca.clsTap, ca.selAlloc), ca.selInitExcl, procs)
	if desc == 0 {
		return nil, &StatusError{Op: "CATapDescription", Status: -1}
	}
	defer cf.Msg(fr, desc, ca.selRel)
	tapUUID := cf.Msg(fr, ca.clsUUID, ca.selUUID)
	tapUID := cf.Msg(fr, tapUUID, ca.selUUIDStr)
	name := cf.String(fr, tapName)
	defer cf.CFRelease(fr, name)
	cf.Msg(fr, desc, ca.selSetUUID, tapUUID)
	cf.Msg(fr, desc, ca.selSetName, name)
	cf.Msg(fr, desc, ca.selSetPrivate, 1)
	cf.Msg(fr, desc, ca.selSetMute, 0) // CATapUnmuted

	c := &darwinCapture{f: f, output: output, outputRate: outputRate, excluded: excluded}
	sc.out[0] = 0
	if st := int32(fr.Reset().Arg(desc).ArgPtr(unsafe.Pointer(&sc.out[0])).Call(ca.createTap).R0()); st != 0 || uint32(sc.out[0]) == 0 {
		return nil, &StatusError{Op: "AudioHardwareCreateProcessTap", Status: st}
	}
	c.tap = uint32(sc.out[0])
	if !property(fr, sc, c.tap, selTapFormat, 40) {
		c.destroy(fr)
		return nil, ErrFormat
	}
	formatRate := math.Float64frombits(sc.out[0])
	formatID, flags := uint32(sc.out[1]), uint32(sc.out[1]>>32)
	// AudioStreamBasicDescription in words: rate; id, flags; bytes per
	// packet, frames per packet; bytes per frame, channels; bits, reserved.
	bits := uint32(sc.out[4])
	if formatID != fmtLinearPCM || flags&flagFloat == 0 || bits != 32 || formatRate < 8000 || formatRate > maxRate {
		c.destroy(fr)
		return nil, ErrFormat
	}
	c.planar = flags&flagPlanar != 0

	// The aggregate: the output device leads (its clock, and without it the
	// tap gives only zeros); the tap follows, with drift correction.
	devUID := cf.Msg(fr, cf.Msg(fr, ca.clsUUID, ca.selUUID), ca.selUUIDStr)
	sub := dict(fr, "uid", outputUID)
	defer cf.CFRelease(fr, sub)
	subTap := dict(fr, "uid", tapUID, "drift", ca.yes)
	defer cf.CFRelease(fr, subTap)
	subs, taps := cf.Array(fr, sub), cf.Array(fr, subTap)
	defer cf.CFRelease(fr, subs)
	defer cf.CFRelease(fr, taps)
	agg := dict(fr, "name", name, "uid", devUID, "master", outputUID, "private", ca.yes,
		"stacked", ca.no, "tapautostart", ca.yes, "subdevices", subs, "taps", taps)
	defer cf.CFRelease(fr, agg)
	sc.out[0] = 0
	if st := int32(fr.Reset().Arg(agg).ArgPtr(unsafe.Pointer(&sc.out[0])).Call(ca.createAgg).R0()); st != 0 || uint32(sc.out[0]) == 0 {
		c.destroy(fr)
		return nil, &StatusError{Op: "AudioHardwareCreateAggregateDevice", Status: st}
	}
	c.device = uint32(sc.out[0])

	// The aggregate runs at its leading device's rate, whatever the tap's
	// format says.
	c.firstRate = int(math.Round(formatRate))
	if said, ok := readF64(fr, sc, c.device, selNominalRate); ok && knownRate(int(math.Round(said))) {
		c.firstRate = int(math.Round(said))
	}
	f.planar = c.planar

	registry.mu.Lock()
	if registry.m == nil {
		registry.m = map[uintptr]*darwinCapture{}
	}
	registry.next++
	c.id = registry.next
	registry.m[c.id] = c
	registry.mu.Unlock()

	sc.out[0] = 0
	st := int32(fr.Reset().Arg32(c.device).Arg(ca.ioProc).Arg(c.id).ArgPtr(unsafe.Pointer(&sc.out[0])).Call(ca.createProc).R0())
	if st == 0 {
		c.procID = uintptr(sc.out[0])
		st = int32(fr.Reset().Arg32(c.device).Arg(c.procID).Call(ca.start).R0())
	}
	if st != 0 {
		c.destroy(fr)
		return nil, &StatusError{Op: "AudioDeviceStart", Status: st}
	}
	return c, nil
}

// dict makes a CFDictionary (owned) of string keys and object values.
func dict(fr *ffi.Frame, kv ...any) uintptr {
	d := cf.Dict(fr)
	for i := 0; i+1 < len(kv); i += 2 {
		k := cf.String(fr, kv[i].(string))
		cf.DictSet(fr, d, k, kv[i+1].(uintptr))
		cf.CFRelease(fr, k)
	}
	return d
}

func (c *darwinCapture) stale() bool {
	fr := cf.Acquire()
	defer cf.Release(fr)
	sc := scratches.Get().(*scratch)
	defer scratches.Put(sc)
	if out, ok := readU32(fr, sc, systemObject, selDefaultOut); !ok || out != c.output {
		return true
	}
	if r, ok := readF64(fr, sc, c.output, selNominalRate); ok && r != c.outputRate {
		return true
	}
	return !slices.Equal(ownProcesses(fr), c.excluded)
}

func (c *darwinCapture) close() {
	fr := cf.Acquire()
	defer cf.Release(fr)
	c.destroy(fr)
}

// destroy takes the capture out of the I/O proc's reach, then destroys what
// open made, in the reverse order. Safe on a half-built capture.
func (c *darwinCapture) destroy(fr *ffi.Frame) {
	if c.id != 0 {
		registry.mu.Lock()
		delete(registry.m, c.id)
		registry.mu.Unlock()
		c.id = 0
	}
	c.f.kill()
	if c.procID != 0 {
		fr.Reset().Arg32(c.device).Arg(c.procID).Call(ca.stop)
		fr.Reset().Arg32(c.device).Arg(c.procID).Call(ca.destroyProc)
		c.procID = 0
	}
	if c.device != 0 {
		fr.Reset().Arg32(c.device).Call(ca.destroyAgg)
		c.device = 0
	}
	if c.tap != 0 {
		fr.Reset().Arg32(c.tap).Call(ca.destroyTap)
		c.tap = 0
	}
}

// onIO is the I/O proc, on Core Audio's real-time thread:
// OSStatus (AudioObjectID, const AudioTimeStamp*, const AudioBufferList *in,
// const AudioTimeStamp*, AudioBufferList*, const AudioTimeStamp*, void *client).
// It allocates nothing and never waits on the app.
func onIO(cb *ffi.CB) {
	cb.Ret(0)
	list, id := cb.Int(2), cb.Int(6)
	if list == 0 {
		return
	}
	registry.mu.RLock()
	c := registry.m[id]
	registry.mu.RUnlock()
	if c == nil {
		return
	}
	base := ffi.PtrFromC(list)
	n := int(*(*uint32)(base))
	if n == 0 || n > maxBuffers {
		return
	}
	// the tap's stream is the device's last: an output device that also
	// records (a USB headset) puts its microphone's streams before it
	tap, channels := audioBuffer(base, n-1)
	var prev []float32
	if c.planar && n > 1 {
		prev, _ = audioBuffer(base, n-2)
	}
	c.f.feed(tap, channels, prev)
}

// audioBuffer is the i-th AudioBuffer of a list, as 32-bit floats: after the
// list's UInt32 count (padded to 8), {UInt32 channels, UInt32 bytes, void *data}.
func audioBuffer(list unsafe.Pointer, i int) ([]float32, int) {
	b := unsafe.Add(list, 8+16*i)
	channels := int(*(*uint32)(b))
	bytes := *(*uint32)(unsafe.Add(b, 4))
	data := *(*uintptr)(unsafe.Add(b, 8))
	if data == 0 || bytes < 4 {
		return nil, channels
	}
	return unsafe.Slice((*float32)(ffi.PtrFromC(data)), bytes/4), channels
}
