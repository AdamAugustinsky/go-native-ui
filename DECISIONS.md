# Decisions

Each entry records the decision, the evidence, the alternatives and the
cost. "M:" points to measurements in
[docs/measurements/phase0-macos.md](docs/measurements/phase0-macos.md);
"P1:" points to
[docs/measurements/phase1-macos.md](docs/measurements/phase1-macos.md).

Status: phase 0 was approved, and the review answered D1 (macOS 14), D4
(pin purego), D5 (`CADisplayLink` only) and D9 (Linux option B). Phase-1
updates are marked "Phase 1:".

## D1. Toolchain and targets

- Go 1.27.x, module `gonativeui` (placeholder; final name needs your approval).
- `CGO_ENABLED=0` on every target. Every target cross-compiles from any host.
- Targets:
  - darwin/arm64 + amd64, **macOS 14+** (decided at the phase-0 review). Go 1.27's floor is 13; we raise it so `NSView` `CADisplayLink` is always available and no `CVDisplayLink` fallback is needed. Phase 6: darwin/amd64 is dropped (D55)
  - windows/amd64 + arm64, Windows 10+ (Go's floor since 1.21)
  - linux/amd64 + arm64 with glibc. purego makes Linux binaries dynamically linked against `libc.so.6`/`libdl.so.2`, so musl is not supported out of the box.
- Release builds use `-trimpath -ldflags="-s -w"`. CI records the stripped size per target.

## D2. Dependency and cgo policy

A Go module dependency is allowed only if it is a solved, well-scoped piece
we would not do better ourselves, builds with `CGO_ENABLED=0`, and has a
permissive license. Every dependency gets a row here.

You must approve, before it happens:
- any cgo dependency on Windows;
- any bundled C library;
- dropping a platform.

On Linux, system libraries are loaded with `dlopen` at runtime and never
bundled. **One bundled C library is approved** (Adam, 2026-10-27, phase 8
D74): libghostty-vt, for the terminal, loaded at runtime with no cgo and
shipped beside the apps that use it; nothing else is bundled. GTK, Qt, webviews, Electron/Wails, GLFW, SDL and libdecor are
excluded.

| Dependency | Why | Size cost (stripped) | cgo | License |
|---|---|---|---|---|
| `github.com/ebitengine/purego` | `Dlopen`/`Dlsym`; the `fakecgo` runtime bootstrap that makes C calls and callbacks legal without cgo (sets `runtime.iscgo`, creates threads with `pthread_create`, provides `crosscall2`); Objective-C class registration at startup. darwin + linux only. | +236 KB (Dlopen + 1 call), +509 KB with `objc` on darwin/arm64; +131–180 KB on linux | no | Apache-2.0 (some files BSD-3 from Go) |
| `github.com/go-text/typesetting` | Linux text shaping, bidi and segmentation (**D9 option B, chosen**). Linux builds only. To be added in phase 2. | +2.1–3.4 MB (probe) | no | Unlicense OR BSD-3; `harfbuzz/` is MIT |
| `golang.org/x/image` v0.23.0 | Already required, indirectly, by go-text (D20). Phase 8 C6 imports its `webp` package directly: `img` decodes WebP (lossy VP8, lossless VP8L, alpha) on Windows and Linux, where there is no system decoder in reach; animated WebP is our own container walk over it (`img/anim_webp.go`). Not linked on macOS (ImageIO decodes WebP). | +0.18 MB linux/amd64, +0.13 MB windows/amd64 (gallery and notes, with C5) | no | BSD-3-Clause |
| `github.com/srwiley/oksvg`, `github.com/srwiley/rasterx` | Linux system icons drawn from SVG (D85; Linux builds only). rasterx also rasterises the Lucide icons on every OS (D96). oksvg is a patched copy in `third_party/oksvg` without `x/net/html/charset`. | +356 KB on linux/amd64 when added (D85, with x/net and x/text, since dropped: −242 KB); rasterx's stroker and `x/image/vector` about +100 KB on darwin and windows | no | BSD-3 |
| Lucide 1.66.0 (`third_party/lucide`) | The icon set on every OS (D96): artwork, compiled to outlines, not code. | 99 KB compressed in the binary, 283 KB inflated at the first icon | no | ISC (some icons MIT, from Feather) |
| libghostty-vt (Ghostty, `4a4fc0179`), **draft, phase 8 D74** | The terminal emulator under `term` and `rexui.Terminal`: parser, screen, scrollback, render state, input encoders, selection, search. Built by `tools/libghostty` with Zig 0.17.0, not committed; bundled only with apps that use the terminal (`gnui.json` `nativeLibs`). Not a Go module: a native library loaded at runtime through `clib` (`dlopen`, `LoadLibraryExW`). | not in the Go binary: a separate file of 2.06 MB (darwin/arm64), 2.35 MB (windows/amd64), 1.95 MB (windows/arm64), 2.26 MB (linux/amd64), 2.00 MB (linux/arm64), ReleaseFast, stripped | no | MIT, Copyright (c) 2024 Mitchell Hashimoto, Ghostty contributors |

**Phase 1: `golang.org/x/sys` dropped.** It was planned for Windows DLL
loading and Linux syscalls. The Windows and Linux backends ended up needing
only the standard library's `syscall` package:
- `LoadLibraryEx` with `LOAD_LIBRARY_SEARCH_SYSTEM32`, `SyscallN`, `NewCallback`;
- `eventfd2`/`poll` via `syscall.Syscall`.

`go.mod` now requires only purego. If phase 4 needs `inotify`/`statx`
helpers, x/sys comes back with its own row here.

System libraries we call (OS-provided, not bundled):

- **macOS:** AppKit, Foundation, CoreFoundation, QuartzCore, Metal, CoreText, CoreGraphics, libobjc, libSystem.
- **Windows:** kernel32, user32, gdi32, shcore, dwmapi, imm32, shell32, ole32, d3d11, dxgi, dwrite.
- **Linux:**
  - required: libc, libEGL, libGL or libOpenGL (libGLESv2 fallback), and libwayland-client + libwayland-egl + libxkbcommon (Wayland) or libX11 (X11)
  - optional: libwayland-cursor, libXcursor
  - phase 2 (D9 option B): libfontconfig, for font discovery and fallback only

Third-party code we read but did not copy: Gio (MIT/Unlicense), GPUI
(Apache-2.0), RAD Debugger (MIT), Ebitengine (Apache-2.0). If we adapt code
later, the file gets a header and NOTICE gets an entry.

## D3. Foreign calls: own zero-allocation trampolines on purego's bootstrap

**Decision.** Calls on the frame path (Objective-C messages, Wayland/EGL/GL
calls, callbacks) go through `internal/ffi`:
- an assembly trampoline called with `runtime.cgocall`;
- a fixed `Frame` holding integer, float and stack slots, in memory that does not move: a global or heap frame used by one thread at a time, or, inside a callback, the invocation's own frame on the C stack (D36);
- a table of callback entry points (1024 since phase 6, D36) that reaches a non-reflective Go dispatcher through `crosscall2`.

purego's convenience APIs (`RegisterFunc`, `objc.Send`, `NewCallback`)
are used only at setup.

**Evidence (M:1).** On darwin/arm64:
- purego allocates on every path: `SyscallN` 1 alloc / 55 ns, `RegisterFunc` 3 / 148 ns, `objc.ID.Send` 5–7 / 195–208 ns, `objc.Send[T]` 8 / 277 ns, callbacks 4 / 233 ns.
- `Send[T]` even calls `RegisterFunc` on every call (`objc_runtime_darwin.go:161-172`, v0.11.1).
- Our probe trampoline: 15.8 ns int call, 21.8 ns `objc_msgSend` with mixed int/float arguments and a float return, 48.6 ns callback, **0 allocations** in each case.
- cgo reference: 14.9 ns call, 43.6 ns callback.
- Correctness was tested for int, float, mixed-register, float-return and callback paths (`probes/ffi2`).

**Alternatives rejected:**
- **purego as-is:** violates the zero-allocation rule. It also can't mix int and float arguments in `SyscallN`, panics on float callback returns, and has no C-variadic support on Apple arm64.
- **cgo on macOS/Linux:** zero-alloc and well supported, but it needs a C toolchain and target SDK for every build. That loses cross-compilation (osxcross for darwin) and adds build time; you asked to avoid it.
- **Writing our own `fakecgo`:** high risk, no benefit, since purego maintains it.

**Cost and risk:**
- Roughly 150 lines of assembly per architecture (arm64 + amd64; darwin and linux share them).
- It depends on `runtime.cgocall` and `crosscall2` linknames. The Go runtime keeps `cgocall` linkable explicitly for purego (`runtime/cgocall.go:126-132`).
- Apple arm64 packs stack arguments by natural alignment, and variadic arguments go on the stack. The `Frame` builder handles both cases explicitly; Linux arm64 uses 8-byte slots.
- Windows doesn't use this path; it uses `syscall.SyscallN`/`NewCallback`. Their allocation counts are still to be verified on Windows CI.

**Phase 1 (P1).** Implemented in `internal/ffi`, with `ffi_arm64.s` and
`ffi_amd64.s` shared by darwin and linux.
- **Speed and allocations:** 20.5 ns integer call, 21.1 ns mixed int/float, 56.6 ns callback, 0 allocations on each path.
- **Tests:** pass on darwin/arm64 and on darwin/amd64 under Rosetta. Linux runs them in CI (not yet run).
- **C addresses:** `ffi.PtrFromC` converts C-owned addresses to `unsafe.Pointer` without tripping vet's `unsafeptr` check. It must never be used for Go heap addresses.
- **Windows gate:** the spike's `-gate` flag covers the `SyscallN` frame path through the exact allocation delta.

## D4. purego version

**Decision (approved at the phase-0 review).** Pin `github.com/ebitengine/purego` to commit
`d456b1b` (pseudo-version
`v0.12.0-alpha.1.0.20261015130536-d456b1bb95e8`), then move to the next
tagged release as soon as one exists.

**Evidence.**
- In v0.11.1, `fakecgo` on darwin/BSD uses Linux's `SIG_SETMASK=2` (`internal/fakecgo/libcgo.go:22-29`). On Darwin, 2 means `SIG_UNBLOCK`.
- Every runtime thread is created through `fakecgo`, so profiling signals can crash with "signal received on thread with no signal stack" (purego #552).
- The fix is PR #553, merged 2026-10-15 as `d456b1b`, and not yet released.

**Alternative.** Stay on v0.11.1 and never enable CPU profiling. That's
unacceptable, because we profile scrolling.

## D5. macOS platform

**Decision:**
- AppKit through the Objective-C runtime on `internal/ffi`.
- Our own event loop: `nextEventMatchingMask:untilDate:inMode:dequeue:` followed by `sendEvent:`, never `[NSApp run]`.
- Our own `NSView` subclass, registered at runtime and implementing `NSTextInputClient`. All its methods share one IMP.
- Worker wake: `postEvent:atStart:` with an application-defined event, coalesced through an atomic flag.
- `CAMetalLayer` with 2 drawables.
- Frame pacing: `CADisplayLink` from `NSView` only. No `CVDisplayLink` fallback, since the minimum is macOS 14 (D1).
- The window is shown with `orderFrontRegardless`. Under macOS 14 cooperative activation, a process started from a background shell can't activate itself, and `makeKeyAndOrderFront:` alone may leave the window behind others.

**Evidence (M:2):**
- The purego probe shows the approach works with no cgo: 2.1 MB binary, first frame committed 83 ms after `main`, 0 CPU while idle, 34 MB footprint.
- AppKit setup dominates startup: `NSApplication` ≈ 26 ms, the first `NSWindow` ≈ 26 ms, order-front ≈ 12 ms, `finishLaunching` ≈ 10 ms. Metal device creation is 0.17 ms, and the clear plus present is 4 ms.
- Ebitengine uses the same approach in production: `objc.RegisterClass` for `NSView` + `NSTextInputClient`, `PostEmptyEvent` via `postEvent`, and `CAMetalDisplayLink`/`CVDisplayLink`. That is according to the purego/Ebitengine research report; we did not copy their code.

**Phase 1 (P1).** Measured with the display asleep and the session locked,
so the window is occluded and `CADisplayLink` never fires.
- **Startup:** exec → first present has a median of 134.9 ms.
- **Idle:** 0 presents and 4.2 ms CPU per 60 s.
- **Wakes:** worker → loop wake p99 is 152–340 µs across runs.
- **Frames:** 0 allocations over 600 unpaced frames (exact `ReadMemStats` deltas, D11).
- **Memory:** idle footprint is 30.6 MB. The 84 MB startup peak is reclaimable graphics memory and drops to ~34 MB within about 2 s.

The phase-0 "on screen" numbers measured window-server registration, not
visible pixels. Vsync tracking, time to visible, and the footprint after
animating (101–105 MB, unpaced into an occluded layer) need a live display.

## D6. GPU API per OS

**Decision:**
- macOS: **Metal**.
- Windows: **Direct3D 11**, feature level 10_0+ with WARP fallback.
- Linux: **OpenGL 3.3 core through EGL**, accepting a GLES 3.0 context too, so shaders target the common subset.

A CPU fallback is not planned. Vulkan on Linux is deferred: we'll only
reconsider it if GL becomes a measured bottleneck.

**Evidence:**
- **Zed on Linux** requires Vulkan. Its docs list failure modes such as `NoSupportedDeviceFound`, `ERROR_INITIALIZATION_FAILED`, "GPU Crashed" and amdvlk launch failures, plus GPU selection workarounds ([zed.dev/docs/linux](https://zed.dev/docs/linux)).
- **Zed on Windows** moved from Vulkan to DirectX 11 because "users … didn't run on their machines due to the Vulkan dependency"; DX11 is "guaranteed to be available on Windows 7 or later, including Windows VMs", with lower memory ([blog, 2025-08-19](https://zed.dev/blog/windows-progress-report); [PR #34374](https://github.com/zed-industries/zed/pull/34374): better compatibility, vsync, device-loss handling, lower memory).
- **Gio** picks GLES via EGL first and Vulkan second on Linux, and D3D11 on Windows (research report: `app/os_wayland.go:2089-2108`, `app/d3d11_windows.go:27`).
- **Ebitengine** uses GL on Linux and D3D11 by default on Windows.
- Our workload (a few thousand instanced quads, two atlases, 1–4 draw calls) gains nothing from Vulkan's explicitness. GL via EGL runs on Mesa (including llvmpipe in CI and VMs), NVIDIA, and virgl in VMs.

**Alternatives:**
- **Vulkan on Linux:** more code, worse availability in VMs and on old GPUs.
- **wgpu/Dawn:** a large C++/Rust dependency that needs bundling or cgo.
- **D3D12 / Metal 3 features:** not needed for this workload.

## D7. Windows presentation

**Decision:**
- Swap chain: `DXGI_SWAP_EFFECT_FLIP_DISCARD`, 2 buffers, BGRA8.
- Latency: `DXGI_SWAP_CHAIN_FLAG_FRAME_LATENCY_WAITABLE_OBJECT` with `SetMaximumFrameLatency(1)`. The loop waits on the waitable handle together with the message queue (`MsgWaitForMultipleObjectsEx`).
- `Present(1, 0)` while animating; no present at all when idle.
- Tearing (`ALLOW_TEARING`) is off by default.
- Per-Monitor v2 DPI is set by the manifest, with `SetProcessDpiAwarenessContext` as a fallback.

**Evidence:**
- **Gio** uses the legacy blit model (`DXGI_SWAP_EFFECT_DISCARD`, 1 buffer) with no waitable object (`internal/d3d11/d3d11_windows.go:1646-1660`).
- **Ebitengine** uses `FLIP_SEQUENTIAL`, 2 buffers, no waitable object (`graphics_windows.go:305-320`; `dxgi_windows.go:659-661`).
- Microsoft recommends flip-model swap chains plus the waitable object for lowest latency ("Reduce latency with DXGI 1.3 swap chains"; that guidance is long-standing, not re-fetched this session).

**Phase 1.** Implemented in `gpu/d3d11_windows.go` and
`platform/platform_windows.go`, cross-compiled only; runtime unverified.
- **Swap effect:** `FLIP_DISCARD`, falling back to `FLIP_SEQUENTIAL` on Windows 8.x.
- **Waitable:** the frame-latency waitable is consumed once at setup, because it starts signalled (as in Microsoft's DirectXLatency sample). After that it is waited on together with the message queue.
- **DPI:** set with `SetProcessDpiAwarenessContext(PER_MONITOR_AWARE_V2)` at runtime. The embedded manifest (`.syso`) is deferred, so no manifest yet.
- **Occlusion:** `DXGI_STATUS_OCCLUDED` makes `Present` return false; the spike backs off 50 ms instead of spinning.
- **Not yet:** device-loss recovery beyond reporting it, and redraw during the live-resize modal loop.

**Cost.** We write the COM bindings by hand for the D3D11, DXGI 1.2–1.5 and DirectWrite interfaces we use. Vtable order is checked against the Windows SDK / mingw-w64 headers, and each interface gets a comment citing the header line ranges. Size: Gio's hand-written D3D11+DXGI binding is 1,694 lines; ours should be smaller (no compute, no generic GPU abstraction).

## D8. Linux windowing

**Decision:**
- **Wayland first.**
  - libwayland-client via `dlopen`, using `wl_proxy_marshal_array_flags` (non-variadic) and one `wl_proxy_add_dispatcher` callback for every object.
  - Protocol interface tables (`wl_interface`/`wl_message`) come from protocol XML through a small generator of our own, emitted as static Go data.
  - Protocols: `xdg-shell`, `xdg-decoration`, `fractional-scale-v1` + `viewporter`, `cursor-shape-v1`, `text-input-v3`, `wl_data_device`.
  - Keymaps through libxkbcommon.
  - Our own client-side decorations whenever the compositor doesn't decorate (GNOME).
- **X11 fallback** via `libX11` `dlopen` when there is no `WAYLAND_DISPLAY` or the connection fails.

**Evidence:**
- **EGL's Wayland platform needs a libwayland `wl_display*`.** So does `VK_KHR_wayland_surface`. A pure-Go wire implementation therefore can't be used with a GPU context, unless we render offscreen and pass dmabufs via `zwp_linux_dmabuf_v1`, which is much riskier.
- **fractional-scale-v1** is supported by Mutter (GNOME 44+), KWin, Sway 1.9+ and Hyprland, but **not Weston** ([wayland.app](https://wayland.app/protocols/fractional-scale-v1)). CI under Weston therefore exercises the integer path.
- **Gio** only supports integer Wayland scale (research report, `os_wayland.go:636-639`). Doing better than Gio here is a concrete win.
- **Ebitengine** has no native Wayland backend; it relies on XWayland.

**Phase 1.** Implemented, cross-compiled only; runtime unverified until CI
runs on Weston and Xvfb.

Done:
- **Wayland:** xdg-shell, xdg-decoration, `fractional-scale-v1` + `viewporter` (with an integer `preferred_buffer_scale` fallback), `wl_output`, and an xkbcommon keymap.
- **Interface tables:** generated by `internal/wl/gen.go` (a `go:build ignore` program) from protocol XML fetched 2026-10-16. The XML is not vendored; the generator header lists the source URLs.
- **X11 fallback:** libX11 plus EGL on the Xlib `Display*`.
- **Backend choice:** `GNUI_BACKEND=wayland|x11` forces one backend.

Deferred:
- cursor-shape-v1, text-input-v3, `wl_data_device`;
- client-side decorations: today, dragging the top 32 px moves the window;
- live-resize redraw.

**Alternatives:**
- **cgo + libwayland (Gio):** loses cross-compilation.
- **libdecor:** loads GTK, so it's excluded.
- **Pure-Go X11 wire protocol:** EGL/GLX need an Xlib `Display*`.

## D9. Text stack

**Decision:**
- macOS: **CoreText**.
- Windows: **DirectWrite**.
- Linux: **option B (chosen at the phase-0 review):** go-text/typesetting for shaping, bidi and segmentation; fontconfig via `dlopen` for discovery and fallback; a Go rasterizer.
  - Option A (system fontconfig + HarfBuzz + FreeType via `dlopen`) was the agent's recommendation, and is kept below for the record.
  - Consequences we accept: no hinting and no LCD AA on Linux.
  - Phase 2 must solve two problems the probe found:
    - load color-emoji tables lazily, never the whole table, given the +190 MB `sbix` result;
    - avoid re-statting every font at startup; use fontconfig's cache for discovery instead of fontscan's index.

Shaped-run and glyph caches are shared above the backend (ARCHITECTURE §7).

**Atlas sizing refinement (2026-10-21):** `text.PageSize` is the maximum
page dimension, not every page's dimension. Colour pages start at 256²
(larger glyphs select a larger size class); later pages use up to 1024².
Each kind retains its original byte budget: four full-size pages' pixels.
`PageInfo` supplies real dimensions, `Dirty` supplies the real stride, and
glyph UVs remain texel coordinates. Pages never resize or relocate live
glyphs. Grayscale pages remain 1024²; reducing them would introduce texture
switches in common text-heavy scenes and is not part of this colour-page fix.

**Evidence (M:6, plus the Gio/go-text research report):**

| Criterion | CoreText (measured) | DirectWrite | FreeType+HarfBuzz+fontconfig | go-text + Go raster (measured) |
|---|---|---|---|---|
| Quality: hinting / LCD AA | n/a on macOS (no LCD AA since 10.14); native look | ClearType + hinting, matches the OS | hinting + LCD filter per user's fontconfig | **none / none**; x/image/vector is grayscale only, and the only Go hinter (golang/freetype) is archived since 2017 |
| Fallback, CJK, emoji | OS cascade: PingFang, SF Arabic, Apple SD Gothic, Apple Color Emoji, all correct | `IDWriteFontFallback`; color via `TranslateColorGlyphRun` (COLR) | fontconfig fallback per distro config; CBDT via FreeType; COLRv1 needs our own renderer | emoji fall back to `.LastResort` unless "emoji" is queried; PingFang not found; Han switches font per character; COLR not rendered |
| Bidi | yes | yes | needs a UAX #9 implementation (fribidi not guaranteed) | yes (UAX #9, Unicode 17 tests pass) |
| Speed | shape 10.6 µs ASCII / 38.5 µs mixed (incl. ~1.5 µs purego overhead), raster 3.4 µs per glyph at 26 px | not measured | not measured | shape 4.5 µs ASCII / 5.9 µs mixed; raster 0.66 µs per glyph at 13 px |
| Memory | 13.8 MB peak process footprint | not measured | not measured | **+190 MB Go heap** once Apple Color Emoji is loaded (whole `sbix` table read in) |
| Startup | no index | no index | fontconfig cache (system-maintained) | fontscan index: 156 ms cold, 43 ms warm (re-stats every font each start) |
| Binary | +0 | +0 | +0 | +2.1–3.4 MB |
| cgo | no (ffi) | no (COM) | no (dlopen) | no |

**Reasoning:**
- On macOS and Windows the native stacks win on every criterion except raw shaping speed.
- Shaping speed is not on the frame path: runs are cached and shaped on workers, so 10 µs per name × ~60 newly visible rows is at most ~0.6 ms, off the main thread when prefetched.
- On Linux, go-text is fast and pure Go, but it has no hinting or LCD AA. That is visible at 13 px on 1× displays, and Linux has the most 1× displays. Its fallback is also weaker than the desktop's own configuration.
- FreeType/HarfBuzz/fontconfig are present on every GNOME/KDE desktop. Strictly, though, they are desktop libraries, not "required by the OS". That's why this is your call.

**What we take from File Pilot.** File Pilot uses DirectWrite only for rasterization (per the task brief, unverified) because it targets one OS. We need real shaping and fallback on three OSes for CJK, Arabic and emoji file names, so we use each OS's full stack.

## D10. UI core

**Decision.** A Fleury/RAD-style immediate-mode builder over an ID-keyed,
pointer-free box cache, with our own per-axis layout passes, prev-frame
hit testing and virtualized lists (ARCHITECTURE §8).

**Evidence:**
- **RAD Debugger** (`src/ui/ui_core.h/.c`, MIT): box cache with per-build pruning; `UI_Size{kind, value, strictness}`; five layout passes per axis; `hot_t`/`active_t` animation with rate `1-2^(-60·dt)`; an `is_animating` signal; double-buffered build arenas.
- **GPUI** (Apache-2.0): rebuilds its element tree every frame, keeps state keyed by `(GlobalElementId, TypeId)`, and hit-tests hitboxes back to front; it uses Taffy for layout.
- **Gio:** reuses op buffers so a static label lays out with 0 allocations (3.4 µs per 100 runes); a dynamic label allocates 466 times per layout.

**Alternatives:**
- **A retained widget tree:** more state-synchronisation bugs, and harder to keep allocation-free.
- **Flexbox via a Taffy port:** too general, and costs per-node work and allocations.

## D11. Memory model and enforcement

**Decision.**
- Bulk data is pointer-free (offsets into a byte buffer).
- Index handles instead of pointers.
- Double-buffered frame arenas.
- No `GOEXPERIMENT=arenas`.
- Zero-allocation frames are a CI gate. The gate asserts exact allocation deltas over warmed-up, isolated frame sequences; `testing.AllocsPerRun` is used only for micro hot paths.
- **Phase 1 correction: the exact deltas come from `runtime.ReadMemStats`** (`Mallocs`, `TotalAlloc`, `NumGC`), not `runtime/metrics`.
  - The `/gc/heap/allocs:*` counters are credited a whole span at a time on per-P cache refill, so allocations within an already-credited span go unseen.
  - Measured: 600 small allocations after `runtime.GC()` read as 0 via `runtime/metrics`, and as 600 via `ReadMemStats`, which flushes the caches first.
  - A per-frame allocation planted in the spike reads 601 objects with the corrected gate (P1).
  - `runtime/metrics` stays fine for GC-cycle and live-heap measurements (M:4).

**Evidence (M:4).** For 1M entries, Go strings cost 8.94 ms of GC CPU per
cycle and leave 1,000,259 heap objects. Offsets cost 0.16 ms and leave 241
objects.

## D12. File-system APIs

**Decision:**
- macOS: `getattrlistbulk`.
- Windows: `GetFileInformationByHandleEx(FileFullDirectoryInfo)`, falling back to `FindFirstFileExW` (basic info, large fetch). Chosen by measurement in phase 4 (CI, 100k entries, 2026-10-17): 57.6 ms on amd64 and 55.0 ms on arm64; `FileIdExtdDirectoryInfo` was 1–6 % slower and `FindFirstFileExW` 10–34 % slower.
- Linux: `getdents64` + `statx`. Measured in phase 4 (CI, 100k entries): 1.4–2.0× faster than `os.ReadDir` + `Info` (amd64 236–295 ms vs 333–455 ms; arm64 147–148 ms vs 208–294 ms on the runners' disks).
- Watching: kqueue on macOS (D26 replaced FSEvents), `ReadDirectoryChangesW`, inotify.
- Results are cached by (path, mtime).

**Evidence (M:5).** `getattrlistbulk` is 88 ms against 198 ms for
`ReadDir`+`Info` on 100k entries, and 7.7 ms against 15.7 ms on 10k.
Directories do not return `ATTR_FILE_DATALENGTH`; parse by the
returned-attributes bitmap.

## D13. How we measure

- **Startup, headline: half-bounce or better** (user goal, 2026-10-16; ARCHITECTURE §3 "Content-first startup").
  - On macOS: from `open` of a `.app` bundle until the first frame with complete content is on screen, compared against the Dock bounce period. Both come from one ScreenCaptureKit recording at ≥ 60 fps, the same method as Bounce Lab.
  - On Windows/Linux: the same threshold in milliseconds, from launch request to first content frame, using present feedback (DXGI frame statistics, `wp_presentation`).
  - Phase 1 found that the window-list timer below only proves window-server registration, not pixels; it remains a secondary signal.
- **Startup, secondary signals:**
  - an external timer from exec until the child's first layer-0 window is listed by the window server (`probes/startwin`, `CGWindowListCopyWindowInfo`);
  - an internal timeline (process start → first present).
  - Warm runs are reported as a median of ≥ 5. "Cold after reboot" is reported separately when available. The first launch of a new binary is excluded, since it includes the Gatekeeper scan.
- **Memory:**
  - macOS `phys_footprint` (Activity Monitor's "Memory"), split into graphics and non-graphics;
  - RSS reported but not gated, since it includes shared framework pages;
  - Windows: Private Working Set + commit. Phase 1's `internal/sysinfo` reports only commit (`PrivateUsage`) as the footprint and the working set as RSS. The private working set (`PROCESS_MEMORY_COUNTERS_EX2` or `QueryWorkingSetEx`) is a phase-2 follow-up;
  - Linux: PSS (`smaps_rollup`).
- **Idle:** CPU-time delta over 60 s, presents counted in-app, and wakeups on macOS. The spike reports package-idle wakeups (`ri_pkg_idle_wkups`, the same counter as `top -stats idlew`) separately from all interrupt wakeups. Windows uses ETW/PresentMon; Linux uses `/proc/<pid>/stat` and `perf trace`.
- **Input-to-present:** the OS event timestamp until the OS-reported present time (`MTLDrawable.presentedTime`, DXGI frame statistics, `wp_presentation` feedback). This is reported as input-to-photon minus scan-out and device latency. A camera measurement is optional later.
- **Baselines on this Mac:**
  - Zed: 302 ms to window, 118 MB.
  - Finder: 114 MB.
  - The Gio v0.10.3 hello app crashes at launch on macOS 27.2, so it has no baseline.
- File Pilot, Explorer and Nautilus need Windows/Linux machines.

## D14. Shaders

- MSL is compiled at runtime from embedded source, on a worker in parallel with AppKit init. Phase 2 measures the cost.
- HLSL is precompiled to DXBC in Windows CI and embedded.
- GLSL source is compiled by the driver.
- One shader source per backend; there is no cross-compiler dependency.

**Refined (phase 6, 2026-10-21): the MSL worker is `gpu.Prewarm`.** Until now NewRenderer compiled on the main thread. Its `newLibraryWithSource:` is about 1 ms when the system's shader cache answers, but now and then the cache misses (seen after a new build and under load, on old commits too; not reproduced by 460 other compiles into the cache, so the trigger is the system's), and then the quad shader compiles for about 90 ms idle and 120–190 ms on a loaded Mac mini: the startup stalls in `RendererMs`. The pipelines, sampler, rings and textures are about 1 ms in all. So `gpu.Prewarm` builds the quad pipeline, then the backdrop ones (about 50 ms more on a miss, at the first backdrop), on a thread of its own at user-interactive QoS, with its own ffi frame and pool, on the system default device; the first renderer on that device waits for them and takes them, and builds them itself if Prewarm was not called or failed. `app.Main` (unless it starts hidden) and `app.Run` call it before the first window opens; a program can call it at the start of `main` (Pilot does; ZapFast should, after its single-instance hand-off). The QoS matters: at the default QoS the compile under load ended no sooner than on the main thread.
- **Measured** (Pilot `-exit-first`, Mac mini M4, 12 busy loops on 10 cores, interleaved). A forced miss (the source made unique, both builds): `RendererMs` median 134 → 62 ms, p90 148 → 69 ms; first frame 179 → 114 ms; exec to on glass 300 → 248 ms (30 launches each). Natural launches: `RendererMs` 1.3 → 0.1 ms, first frame 47.5 → 47.2 ms, exec to on glass 171 → 165 ms (60 each; no natural miss in either).
- **Not taken.** A precompiled `.metallib` would skip the front end, but needs Xcode's Metal toolchain on every machine that changes a shader (the build Mac has only the Command Line Tools) and a check that it matches the source. `MTLBinaryArchive` caches pipelines (the back end), which were never the cost, and still needs the library compiled from source. Splitting the YUV path out of the quad shader would take about 40 ms off a miss, for a second pipeline and a switch between them.

## D15. CI

GitHub Actions matrix, as in ARCHITECTURE §12. It is written in phase 1 but
**not pushed**: pushing to GitHub needs your approval.

**Phase 1.** `.github/workflows/ci.yml` has four jobs:
- **cross:** gofmt; vet and stripped builds for all six targets; a binary-size table; a 10 MiB gate.
- **macOS 15 arm64:** tests (plus amd64 ffi tests under Rosetta), ffi benchmarks, and the spike.
- **Windows 2025 (amd64) and Windows 11 arm64:** the spike on D3D11, which falls back to WARP on runners.
- **Ubuntu 24.04, amd64 and arm64:** the spike on X11 (Xvfb) and on Wayland (headless Weston), both with Mesa llvmpipe.

Every spike job runs `spike -bench -gate -timeout 120s`. The run fails if:
- the idle phase presented anything;
- the warmed-up animated frames allocated any object or byte;
- the 600 warmed-up frames were not all produced, or were not paced by the OS frame signal;
- the run hangs.

Runner timings are uploaded as artifacts but are not gated.

The repository is public (user, 2026-10-16), so hosted arm64 runners are
available. That covers Linux arm64's 8-byte stack-slot ABI and Windows
arm64's `SyscallN` path at runtime.

## D16. Licensing

- Our code: license to be chosen with the name.
- NOTICE lists:
  - purego (Apache-2.0), which our ffi technique follows (runtime.cgocall + crosscall2).
  - x/sys was removed in phase 1 (D2).
- No third-party source is copied at present.

## D17. Visual quality bar

**Decision (user, 2026-10-16).** Interfaces must look modern. The
benchmark is a recreation of Superlogical Rex's frontend (`cmd/rexlook`).
The measured spec and acceptance method are in
[docs/design/rex-benchmark.md](docs/design/rex-benchmark.md).

- **Phase 2:** a static frame on macOS, compared against the public screenshot (flat-region ΔE ≤ 3, geometry ±1 px at 2×).
- **Phase 3:** interactive, under the same zero-allocation, idle and half-bounce gates as everything else.

**Product look (user, 2026-10-16): the original Rex style.** The file
browser and the framework's default theme use the Rex look, not a
derivative.

**Boundaries.**
- The reference image stays out of git.
- No Superlogical or third-party assets, logos, fonts or code: icons are system symbols or our own, and fonts are system fonts. (Icons: superseded by D96, Lucide's set on every OS.)
- **Risk (flagged, accepted by you):** shipping another product's distinctive look publicly can draw trade-dress objections. The public repo makes the resemblance visible early. If that becomes a concern, the theme is data (colours, radii, spacing) and can be changed without touching the renderer.

**Cost.** Renderer additions:
- multi-stop and four-corner gradients;
- fade masks for truncated text;
- device-pixel hairlines;
- layered shadows;
- system-symbol icons;
- custom window chrome per OS.

Linux needs an icon set of our own, with a licence to decide.

## Phase-0 review answers

1. **D9 Linux text:** option B, pure-Go go-text.
2. **D4:** pin purego to `d456b1b`.
3. **Testing without Windows/Linux machines:** cross-compile only for now. Numbers stay "not measured".
4. **Minimum macOS:** 14.

## Questions for the phase-1 review

See the go/no-go in [docs/measurements/phase1-macos.md](docs/measurements/phase1-macos.md).

1. **Live display.** Can you unlock the Mac and keep the display awake for a measurement run? That gives vsync intervals, time to visible, and the footprint after animating.
2. **CI.** May we create a private GitHub repo and push, so the workflow produces the first Windows and Linux runtime evidence?
3. **Key identity for shortcuts.** Should we match by physical key position (scancode: stable across layouts, the same Ctrl+Z spot on AZERTY) or by layout keysym (Ctrl+Z follows the printed letter)? The platform layer reports both; the question is the default for the UI layer's shortcut matcher.
4. **Wayland protocol XML.** Should we vendor the XML files next to `internal/wl/gen.go` (reproducible, under 100 KB for the four files, MIT-licensed) or keep fetching them from the URLs in the generator header?

## D18. macOS frame delivery: CAMetalDisplayLink (phase 2)

**Decision.** After the first frame, frames come from a `CAMetalDisplayLink`
on the surface's layer (`preferredFrameLatency` 1). The first frame uses
`nextDrawable`, because it is drawn before the run loop first spins.

**Evidence** (MacBook Pro M3 Pro, 120 Hz, `docs/measurements/phase2-macos.md`):
- **Before:** with the view's `CADisplayLink`, `sample` showed the main thread blocked in `nextDrawable` for ~96 % of each frame.
- **After:** process CPU per frame fell from 1.89–2.09 ms to 1.24–1.48 ms, below a native Objective-C app using the old approach (1.70–1.79 ms). Intervals: p50 8.33 ms, p99 ≤ 8.7 ms.
- 2 vs 3 drawables and latency 1 vs 2 made no measurable difference.

**Consequences:**
- A layer driven by the link throws on `nextDrawable`, so after the first frame `BeginFrame`/`Present` outside a tick return false; apps draw on `EvFrame`.
- With an occluded window or a sleeping display the link stops: nothing is drawn, and the bench times out instead of running unpaced.
- The transient footprint while animating is ~20 MB higher, which looks like two extra full-size drawables. Idle is unchanged.
- **Amendment (phase 6, 2026-10-21): an idle window gives its spare drawables back.** Idle was not unchanged: ZapFast's budget work found four window-sized IOSurfaces where two would do (24.6 MiB). The cause is the link itself, not a leak. A `CAMetalDisplayLink` keeps as many drawables as its frames have in flight, whatever `maximumDrawableCount` says. On the Mac mini (macOS 27.2) that is four at 120 Hz, with a maximum of 2 or 3 and a latency of 0.5, 1 or 2 alike, and three with the link held to 60 or 30 Hz. Every frame draws into them in turn (IOSurface IDs per frame), the first frame's drawable included, and a fresh layer given to the link grows to four as well. The view's link with `nextDrawable` keeps the layer's two (or three), but in Pilot's bench at 120 Hz `nextDrawable` blocked the main thread 2–6 ms a frame on average and frames came late (interval P99 9.4–9.6 ms, max 9.5–22 ms, against 8.55 ms and 8.8 ms with the link). So the link stays and keeps its drawables while frames come. Once a window has drawn nothing for 5 s, `platform` sets the layer's `drawableSize` to 1×1 and back: the layer lets go of every drawable not in use, the link makes new ones when frames come again, and the last frame's drawable stays on screen. The trim waits 5 s, not just for the link's pause: trimming at every pause (bursts of three frames 150 ms apart) made 3–40 of 120 intervals late, against none. Measured:
  - **Idle footprint:** Pilot 104 → 58–60 MB (4 → 1 drawables of 2400×1520). ZapFast `-demo` 101 → 77 MB (4 → 1 of 2200×1440). Full screen on a 5K display: 4 → 1 drawables of 5120×2880 (56 MiB each).
  - **Unchanged:** after a live resize and after full screen and back, the window drew with four at its new size and was idle with one. The first frame, `-bench -gate` (0 allocations, paced) and `-exit-first` (first frame 44.9 → 44.4 ms median) are unchanged: nothing runs before the 5 s of idle.
  - **Cost:** the first animation after a trim makes the link's drawables again. Measured with the trim at 2 s, bursts of 40 frames after 2.5 s of idle: the first frame came 0.4–1.3 ms later (median), and about 1 burst in 5 had one interval over 12.5 ms among its first three frames. The test is `TestIdleWindowGivesBackDrawables` (app).

**Live-resize exception (phase 3, 2026-10-17).** While the user drags a window edge, AppKit runs its own loop, so frames come from somewhere else:
- At `windowWillStartLiveResize:` the metal link is invalidated and released, and a plain view `CADisplayLink` takes over.
- The app's frame handler (`Window.SetFrameHandler`) is called from `windowDidResize:` and from that link's ticks.
- `gpu.Surface` sees `platform.InLiveResize()` and gets drawables with `nextDrawable`. It presents with `presentsWithTransaction`, so each frame commits together with the window's new size.
- At `windowDidEndLiveResize:` a new metal link is attached.
- **Evidence:** a MacBook probe showed `nextDrawable` works again after the link is invalidated (39/39 presents), and the new link paces again (20/20). The layer's `contentsGravity` is top-left, so a frame that isn't redrawn yet is never stretched.
- **Amendment (phase 4, 2026-10-17): flush after every live present.** Your hand resize froze for 1–2 s at a time, in rexlook and Pilot alike (and in the phase-3 build). A presented drawable stays in use until its transaction commits, and `windowDidResize:` plus a display-link tick could draw twice in one run-loop turn; the pool then ran dry and `nextDrawable` blocked for its full 1 s timeout (measured 1003 ms with `GNUI_TRACE_LIVE=1`). `gpu.Surface` now calls `[CATransaction flush]` right after a live present: the window's new size and the frame still commit together, and the implicit transaction never holds more than one present. (A flush cannot commit an explicit transaction AppKit may hold open around a callback; the traces and the hand test show none blocking on this MacBook, and `-live-resize-test` in CI would catch a starved pool on the runner's macOS.) Slowest step after the fix: 27 ms by hand, 19–24 ms in the simulation. `SimulateLiveResize` now also draws as a tick does after each step, so `-live-resize-test` reproduces the bug (1005 ms without the fix) and fails any step over 250 ms; the macOS CI job runs it for rexlook and Pilot.

## D19. Measurement tools may be Objective-C

**Decision.** Development and measurement tools that aren't part of the
framework or its apps may be Objective-C built with clang. Current tools:
- `probes/nativebaseline`: the native AppKit + Metal baseline;
- `tools/bouncerec`: the ScreenCaptureKit half-bounce recorder.

**Reasoning.** The no-cgo rule protects the framework's build and
distribution. ScreenCaptureKit is block- and delegate-heavy, and driving it
through our FFI would cost days for a tool nobody ships. The framework and
`cmd/*` apps stay pure Go.

## D20. Linux text dependencies (phase 2)

**Added:**
- `github.com/go-text/typesetting v0.3.5`, pinned: shaping (the HarfBuzz port), bidi and font parsing, as D9 chose;
- `golang.org/x/image v0.23.0`, indirect: go-text requires it.

The rasterizer is our own (`text/raster.go`, signed-area coverage), and so is the CBDT colour-emoji reader (`text/cbdt.go`).

**D9 problems, resolved:**
- **Colour-emoji tables load lazily.** `text/sfnt.go` hides CBDT, sbix and SVG from go-text, and one glyph's PNG is read on demand. In a test, a synthetic 24 MiB CBDT rasterized a glyph with 4.7 MiB allocated.
- **No font index:** fonts are found through fontconfig's own cache, via `dlopen`.

**Cost:** about +2.5 MB on a stripped Linux binary that uses `text`. It was measured with a minimal program at 4.2 MB, against a 1.7 MB purego baseline. Binaries that don't import `text` are unchanged.

**Limits:**
- COLRv1, SVG and sbix colour fonts aren't rendered.
- There is no hinting and no LCD antialiasing (D9).
- The UI font is fontconfig's `sans-serif`, not the desktop's GSettings/KDE setting.

**Windows note:** the DirectWrite backend needed `internal/com`, which holds hand-written COM vtable calls plus a small windows/arm64 trampoline. `syscall.SyscallN` doesn't load float registers on arm64, and three DirectWrite methods take `FLOAT` arguments.

## D21. Startup budget counts from program start (user, 2026-10-17)

**Decision.** The ≤ 150 ms startup budget (ARCHITECTURE §11) is measured from
program start (exec) to the first frame with complete content on screen.

**Reasoning.**
- On the test MacBook, LaunchServices spends ~110–150 ms before exec. We can't influence that time.
- The user-facing launch experience is covered by the half-bounce target, measured from the launch request with `tools/bouncerec`.

**Also decided (2026-10-17):**
- The static Rex frame is approved visually.
- Matching the reference's slightly bolder text is not needed.

## D22. An `app` package owns the frame loop (phase 3, 2026-10-17)

**Decision.** A new `app` package ties `platform`, `gpu`, `text` and `ui`
together:
- content-first startup;
- the event-driven, paced frame loop, including the occluded and asleep fallback;
- the live-resize frame handler;
- turning platform events into `ui.Input`;
- atlas sync;
- cursors from `ui` state;
- the bench and offscreen modes.

An app implements `Build(c *ui.Context)` on its own state and calls
`app.Run`.

**Reasoning:**
- The spike and `rexlook` each hand-wrote this loop.
- The phase-2 display-link stall was a bug in exactly that code: a frame was treated as ready after its tick's drawable had expired.
- One owned loop gets the frame contract right once, on every OS.

`cmd/spike` stays on the raw `platform` and `gpu` API as the
lowest-level benchmark.

**Constraints:**
- `ui` still never imports `platform`.
- Per-frame paths in `app` are zero-alloc. The `Build` callback is an interface method, not a closure created per frame.

## D23. Patched go-text kept in the repo (user, 2026-10-17)

**Decision.** `third_party/typesetting` holds the 12 packages of
`github.com/go-text/typesetting` v0.3.5 that the Linux text engine uses,
with our `zeroalloc.patch` applied. `go.mod` points the module there with a
`replace` directive. The user chose this over three alternatives: a fork plus
an upstream PR, accepting allocations on Linux, or system HarfBuzz.

**Why.** On Linux, shaping a string that isn't cached yet allocated inside
`harfbuzz.Buffer.Shape`:
- 3–770 objects per call, depending on the font;
- the causes were a closure per contextual lookup, the normalize context, and one slice per GPOS value record.

A list that scrolls through new text therefore allocated every frame. macOS
(CoreText) and Windows (DirectWrite) were already at zero.

**The patch** is about 35 lines in 4 files. It:
- turns the closures into small structs;
- keeps the normalize context in a field on `Buffer`;
- uses a stack array for value records.

With it, every test font shapes at 0 objects per call, about 1 µs per miss through the engine.

**Our own changes.** The engine also bypasses go-text's `Segmenter` and
`HarfbuzzShaper` for left-to-right text (`text/shape.go`):
- it does its own script itemization;
- it reuses one `harfbuzz.Buffer`;
- it caches one `harfbuzz.Font` per face.

Right-to-left and bidi text (phase 5, 2026-10-18): go-text's bidi package and its Arabic fallback plan, which upstream rebuilt on every call, now reuse their storage (patched in `third_party/typesetting`, in `zeroalloc.patch`), and `text/shape.go` no longer converts long text to a string. An RTL shaping miss went from 40 objects to 0 (`TestEngineRTLMissAllocatesNothing`).

**Licence.** go-text is Unlicense OR BSD-3-Clause. HarfBuzz's part is MIT.
Both licence files are kept in the copy.

**Verification:**
- `text/engine_alloc_test.go` asserts exactly 0 allocations per miss.
- `text/shape_test.go` checks the new path against go-text's reference pipeline, including a 6000-string fuzz.
- Update procedure: `third_party/typesetting/README.md`.

## D24. Cursors and titlebar drag come from UI regions (phase 3, 2026-10-17)

**Decision.**

- **Cursor.** A `ui` box carries a cursor (`NextCursor`/`PushCursor`). After layout, `ui` reports:
  - the cursor regions, as pixel rects in draw order, clipped by their ancestors;
  - the cursor of the pointer-captured box, as an override.
- **Titlebar drag.** Boxes flagged `ui.WindowDrag` (rex's titlebar background) become drag regions. Hit-testable boxes drawn above them are not.
- **Passing to the platform.** `app` hands the regions over with `platform.SetCursorRegions`, `SetCursorOverride` and `SetDragRegions`, only when they change.

**Per OS:**

- **macOS cursors:** one AppKit cursor rect per region, flattened so none overlap and the topmost wins, or a single bounds rect for the override. AppKit then shows the cursor on entering a rect and restores the arrow on leaving, as `NSSplitView` does.
- **macOS window drag:** the view refuses `mouseDownCanMoveWindow`. A left press in a drag region that the theme frame hit-tests to our view calls `performWindowDragWithEvent:`. A double click there does what `AppleActionOnDoubleClick` says.
- **Windows:** `WM_SETCURSOR` hit-tests the same regions.
- **Linux:** cursors not yet. On Wayland the drag map replaces the fixed 32 px move strip.

**Why.** Two earlier designs failed by hand on the MacBook:

- Setting the cursor directly with `[NSCursor set]`, plus one bounds-sized rect swapped on every change: the cursor flickered and the arrow never came back.
- Part of the cause was that `+arrowCursor` returns nil before `NSApplication` exists, so the arrow had been cached as nil. The cursors are now cached after the app object exists.
- Separate hit-test geometry in the app made the zones feel like 1-pixel lines. The regions now come from the same layout the clicks hit-test against.


## D25. Text editing: grapheme carets, caret blink, clipboard and IME scope (phase 4, 2026-10-17)

**Decision.**

- **Carets.** Every shaped run keeps one `uint32` per glyph with the byte offset of its cluster (`RunView.Clusters`, bit 31 = right-to-left). `CaretX`/`HitByte` refine shaper clusters to grapheme clusters at query time (our own UAX #29 on go-text's property tables, `text/unidata.go`), so caret stops are the same on CoreText, DirectWrite and go-text. Shaping itself stays cheap for lists that never need a caret.
- **Caret blink.** 500 ms half-period, only while a field has focus in the key window and for 10 s after the last interaction; then the caret is solid and the app is back to 0 wakeups. The field asks for its next frame through `Context.WakeAfter()`; it is not an animation, so the loop sleeps between transitions. The blink counts as activity, like any animation: exit criterion 6 (idle) is measured once it has stopped. `TextEdit.BlinkHalfNs`/`BlinkTimeoutNs` change it.
- **Clipboard.** Plain UTF-8 text. macOS `NSPasteboard`, Windows `CF_UNICODETEXT`. Linux has a process-local fallback for now; Wayland `wl_data_device` and the X11 `CLIPBOARD` selection come later.
- **IME.** macOS: the view implements `NSTextInputClient` (marked text → `EvPreedit`, commits → `EvText`, `firstRectForCharacterRange:` from `Window.SetIMERect`). Windows: imm32 (`WM_IME_COMPOSITION`), untested with a real IME. Linux: later (`zwp_text_input_v3`, XIM/IBus).

**Why.** A per-glyph offset is the smallest pointer-free record that supports carets on every backend. Grapheme refinement at query time keeps the cost on the one focused field, not on every shaped name. A 10 s blink window keeps the familiar caret while still letting an untouched app go fully idle.

**Known gaps.** No undo, no reconversion, `replacementRange` ignored (press-and-hold accents to be checked by hand), no bidi-aware arrow movement.

## D26. macOS directory watching uses kqueue, not FSEvents (phase 4, 2026-10-17)

**Decision.** The darwin watcher is one goroutine blocked in `kevent`:

- an `EVFILT_VNODE` watch on an `O_EVTONLY` fd for the directory (write, extend, attrib, link, delete, rename, revoke): a write means entries were added, removed or renamed;
- the same watch on every regular file in the directory, resynced after each directory write, so in-place writes (size, mtime) are seen. Cap: 2048 files per directory and 4096 in total, all-or-nothing per directory; above it, structure only;
- `ChangeGone` only after checking that the fd no longer names the directory at its path (`F_GETPATH` plus an inode comparison; `F_GETPATH` alone still answers for a deleted directory);
- an `EVFILT_USER` event wakes the loop for close.

**Why.** FSEvents is recursive. Watching `~` or `/` on the Mac mini gave about 2 callbacks/s at idle from churn elsewhere in the tree (e.g. `~/Library`), each costing 10–20 process wakeups: 20–45 wakeups/s against the ≤ 1/s idle budget. Its exclusion list holds only 8 paths. kqueue has no idle wakeups on any path measured (`~`, `/`, `~/Documents`, `~/Downloads`, a temp dir) and reports changes in about 1 ms. `~` needed 381 file watches (11 ms to add). It also removes the CoreServices dependency and the process-wide ffi callback.

**Known gaps.**

- A file created and written in the few milliseconds before its watch is registered.
- In-place writes in directories above the cap.
- A subdirectory's shown modification time can go stale (entries added inside a child don't touch the parent).
- A rename of an ancestor of the watched directory.
- Network volumes may not deliver vnode events.

A relist when the window becomes active would cover all of these cheaply.

## D27. Pilot's structure, startup and allocation gate (phase 4, 2026-10-17)

**Decision.**

- **Structure.** `cmd/pilot` is a thin `main.go` plus a `pilot` package (Builder, Initer, script, shot), like rexlook. The chrome both apps share (palette, backdrop field, glass panes, titlebar, traffic lights, icon atlas, dividers) lived in `cmd/internal/rexkit`; rexlook rendered byte-identically after the move. (Phase 5: it moved into the public `theme/rex` and `icon`, pixel-identical in light, and `rexkit` was deleted; Pilot now uses `widget`.)
- **Pane model.** Pointer-free: the listing, a row permutation (only when hidden files or a filter apply), a selection bitset by entry index, cursor and anchor. A refresh carries selection, cursor, anchor and scroll position across by name (hashes of the old names, matched in the new listing). Work that scales with the listing (filtering, matching, row building) runs in 1 ms slices per frame, bounded by the clock, not by an entry count.
- **Startup.** Both start listings begin on goroutines as the first thing in `main`, before the window system exists. The first frame waits for them up to 150 ms. Local folders are ready in 23–34 ms on the MacBook, so they are always in the first frame (exit criterion 5 is about local start folders). A slower volume (network share, sleeping disk) does not hold the window back beyond that cap: the window appears with that pane's status line saying "Loading…", and the listing fills in when it lands. A window that stays invisible for seconds is worse than an honest status.
- **Accepting results.** A pane takes only the answer to its latest request: a listing whose request is older than the pane's floor, a refresh while a navigation is pending, or an unrequested listing is released with its own lease and dropped. Changes to selection, cursor or filter during a multi-frame reconcile restart the affected phase, and a reconciled listing is drawn in the frame it finishes.
- **Watch gaps.** Pilot relists both panes when its window gains focus (`ui.Input.FocusGained`), which covers the kqueue watcher's documented gaps (D26) at no idle cost.
- **Allocation gate.** The bench measures whole script sessions as windows, back to back, after a GC and a post-GC warm-up, and passes on the first window with exactly 0 mallocs and 0 bytes (up to 12 windows; every window is reported). A real allocation in the session recurs in every window and fails; a one-off allocation elsewhere in the process does not. The counters are process-wide, and the runtime itself occasionally allocates once (a new OS thread, the scavenger's timer heap). The fs workers used to be such a source: parking on a `sync.Cond` or a contended `sync.Mutex` takes a runtime sudog, which allocates when the P's cache is empty. Since phase 5 they sleep in `core.Parker` (a pipe read in the netpoller on Unix, an event wait on Windows; no sudog) and share `core.Mutex` (TryLock and spin, never parks); `primeSudogs` is gone, and Pilot's gate passes on the first window on macOS and Windows CI.
- **Paths.** Path resolution is a pure function with a Unix and a Windows rule set, both tested on every OS. Windows: `\` and `/`, volumes, root-relative paths on the shown volume, drive letters, drive-relative paths, UNC shares, surrounding quotes; a root is its own parent.

**Why.** The model keeps per-frame work bounded and allocation-free at 1M entries. A time slice is the only bound that holds when entries are cache-cold. Whole-session windows make the gate exact without letting a real allocation through.

**Amendment (phase 6, 2026-10-19): a clean window excuses only the runtime.** First-clean-window selection let a sparse allocation of our own code through: one that misses some windows (every 1,800 frames against windows of 900) passed on the window it missed. So every allocation gate now also attributes the allocations of its dirty windows (`internal/allocsite`): with `runtime.MemProfileRate = 1` for the measured part of a gate run, a profile snapshot after the collection before the windows (taken again, after another collection, if the warm-up in between allocated) and one after a collection at their end give each allocating call stack of the windows. The allocating function is the first frame past the allocator and the runtime's helpers that allocate for their caller (`growslice`, `mapassign`, `newproc`, conversions and the like). If that function is in package `runtime` (a new M, the scavenger's timer heap, the type-assertion cache, a P), the allocation is the runtime's own and a later clean window may pass over it, as before. If it is anything else and a frame of the stack is `gonativeui/...` or the program's `main`, the allocation is ours, and the gate fails whichever window is clean. Profiling every allocation keeps the counters exact: the runtime keeps its profile buckets in persistent memory, not on the heap (`TestProfilingDoesNotAllocate`), and the snapshots' storage is made before the collection. The bench's own work between back-to-back windows allocates nothing (its samples are sorted in storage made up front), so nothing of the harness is attributed. This applies to `app.RunBench` (rexlook, Pilot, the gallery, notes, vlistbench, listbench, imgbench, shelldemo), the spike, clib's `TestZeroAlloc` and `internal/ffi`'s GCD steady windows. A warm-up must now cover what a session first grows: vlistbench warms through one whole session before measuring, because its peak frame grows the draw list once.

## D28. Public packages and the widget API (phase 5, 2026-10-18)

**Decision.** The framework's public surface is layered `core`/`gpu`/`text`/`platform` → `ui` → `menu` → `theme` → `theme/rex`, `icon` → `widget` → `task` → `app` (each imports only earlier ones; `fs` stays optional; `widget` never imports `app`). Widgets are immediate-mode calls on a per-window `widget.Kit` (made from the window's `ui.Context`, the text system and a theme) that build `ui` boxes and return signal structs by value; their persistent state is app-owned, pointer-free values (`TableState`, `Selection`, `ui.TextBuffer`) or `ui`'s box cache. Rex is the default theme (D17) and gets a dark variant. Every widget is keyboard-operable, shows a keyboard focus ring, has a disabled state, works in light and dark, and records its semantics (role, name, value, state) in `ui` for the phase-6 accessibility bridges.

**Reasoning:**
- Pilot and rexlook proved the bar on private code (`cmd/internal/rexkit`, hand-placed rows, columns and dividers); a framework has to offer that to every app.
- Immediate mode keeps `ui`'s zero-allocation, pointer-free contract (D10) without retained widget objects to synchronise.
- Recording semantics now costs little; retrofitting roles into finished widgets would mean revisiting every one.

**Constraints:**
- Steady-state 0 allocations, including widget interactions, once the working set is warm; every growable store has a `Reserve` and an overflow policy (undo history is bounded).
- No closures or interfaces per row; labels are `string` constants or `[]byte`.
- Flow layout by default, absolute placement still possible.
- A key event is handled at most once: input method, then the focused text field's editing chords, then commands, then widget keys (claimed bit). Paste is asynchronous (`platform.RequestPaste` → `EvPaste` for the requesting field); copy hands the platform bytes.
- `widget.Selection` is indexed by the app's stable item id, not the display row.
- Contract details: [docs/PHASE5-PLAN.md](docs/PHASE5-PLAN.md), "Contracts".

## D29. Menus: native on macOS, drawn on Windows and Linux (phase 5, 2026-10-18)

**Decision.** One OS-independent command and menu model in package `menu` (`Command`: id, title, shortcut, app-wide or per window; enabled and checked are mutable state set by the focused window's Build). Per-window commands reach that window's next Build exactly once, in order; app-wide ones (Quit, About, New Window) reach an `app.CommandHandler` even with no window open. On macOS it becomes a native NSMenu bar (app menu with About, Hide, Quit; an Edit menu wired to the focused text field; the app's menus) and native context menus. On Windows and Linux the same model is drawn by `widget.MenuBar` and `widget.ContextMenu` in a `ui` overlay inside the window.

**Reasoning:**
- macOS apps must have the global menu bar; ⌘Q, the Edit menu, Services and key equivalents are expected there, and only NSMenu provides them.
- Win32 menus cannot follow dark mode through a documented API and look unlike the rest of a drawn UI; Linux has no native toolkit we may use (no GTK/Qt).
- Drawn menus inside the window need no popup surfaces. Menus that extend past the window edge (popup windows, `xdg_popup`) are later.

## D30. More than one window (phase 5, 2026-10-18)

**Decision.** `app` opens and closes windows at runtime. One GPU device, renderer, text system and glyph atlas are shared; each window has its own platform window, surface, `ui.Context` and kit, is paced on its own, and presents only when it has something new. On all three OSes the platform layer's single-window globals become a window registry.

**What that requires:**
- `app` owns the GPU device and shared resources; a surface owns only its swapchain or layer. Linux shares one EGL display and context (`eglMakeCurrent` per surface; `eglTerminate` at exit only).
- Atlas textures are shared, and uploads are coordinated once for all contexts (today each `ui.Context` owns its textures and clears the text system's dirty regions).
- One app-wide event pump waits on every window (one run loop with a display link per window; `MsgWaitForMultipleObjects` over the swapchain waitables; one Wayland or X11 connection), with window-tagged events.
- Window changes are queued and applied at safe points between frames; close requests can be refused; the app quits on the last close (optional on macOS).
- The frame handler that keeps drawing during live resize generalises to every native modal or tracking loop (file dialogs, menu tracking, Windows size/move), without re-entering Build or leaving the main thread.

**Reasoning:** dialogs, inspectors and documents need windows; sharing the atlas keeps memory and startup flat as windows are added; per-window pacing keeps idle at 0 presents.

## D31. Linux D-Bus: an in-house minimal client (phase 5, 2026-10-18)

**Decision.** The xdg-desktop-portal calls (FileChooser, Settings for appearance and accent colour) and, if time allows, IBus use a small in-house D-Bus client: session bus over a Unix socket, EXTERNAL authentication, method calls, and signal matching.

**Alternatives:**
- `github.com/godbus/dbus/v5` (pure Go, BSD-2-Clause): complete and well tested, but reflection-based and larger than the handful of calls needed.
- No D-Bus: no native file dialog or system appearance on Linux.

**Reasoning:** we need about five calls and one signal; the project has two dependencies (purego, go-text) and keeps it that way unless a dependency clearly earns its place.

**Constraints:**
- Bus I/O runs on its own goroutine, never on the UI thread or the startup path; results reach the UI through a ring and a wake.
- Portal requests subscribe to the `Response` signal before the call (the documented race), correlate by request handle, and handle cancellation, the owner window closing, a missing or disconnected portal, and version differences in Settings. Messages are decoded with size bounds.
- Dialog parents: `x11:<XID>`, or a Wayland handle exported with xdg-foreign; an empty parent when neither is available.
- Tests run against a real `dbus-daemon` in CI with a fake portal, including immediate responses and an absent service.

## D32. System appearance: read at startup, followed without polling (phase 5, 2026-10-18)

**Decision.** `platform` reports the system's light or dark mode and accent colour (`SystemAppearance`, `AppearanceSerial`, contract in `platform/appearance.go`), and `(*Window).SetDarkChrome` makes the OS-drawn chrome match the app's mode. Apps follow the system by default, can force light or dark, and crossfade between modes. Moved from 5B into 5A at the user's request ("make sure that we have support for dark/light system mode").

**How, per OS:**
- **Startup:** the first frame is drawn in the system's mode. macOS (`effectiveAppearance`, `controlAccentColor`) and Windows (`AppsUseLightTheme`, DWM `AccentColor`) answer synchronously in microseconds. Linux asks the desktop portal over D-Bus (D31) on a goroutine started at launch; the first `SystemAppearance` call waits for the answer at most 25 ms, and a later answer crossfades. **So on Linux the first frame is in the system's mode when the portal answers within 25 ms, not unconditionally.** A running portal (the normal case on GNOME and KDE) answered in 0.23–1.17 ms in CI. A portal that D-Bus has to start on demand can take longer: the first frame is then light (`Known` false) and crossfades to dark when the answer arrives (tested with a fake portal that answers after 100 ms). The bound stays at 25 ms because a longer wait would cost every Linux user's startup for the sake of the rare slow portal (the 150 ms budget, D21).
- **Changes:** no polling. macOS observes the appearance and system-colour notifications; Windows waits in `RegNotifyChangeKeyValue` on the two registry keys on a blocked goroutine (so the window procedure needs no change); Linux listens for the portal's `SettingChanged`, read in place from the D-Bus client's receive buffer and decoded into fixed fields, so a switch allocates nothing once warm (tested with the exact allocation rule of D27). Each change bumps a serial and calls `Wake`; an idle app costs nothing until then.
- **Chrome:** Windows sets `DWMWA_USE_IMMERSIVE_DARK_MODE` (20 on Windows 11 build 22000+, 19 on Windows 10 builds that have it, nothing otherwise; Windows 10 stays supported). macOS sets the window's `NSAppearance`, which covers the traffic lights and menus. Linux has nothing to set: client-side decorations are drawn by the theme.

**Reasoning:** content-first startup (D21) means the first frame must already be in the right mode; following the system with notifications keeps the idle budget (0 wakeups) intact.

## D33. ZapFast on the framework: its Rust core, a Go UI (phase 6, 2026-10-18)

**Decision (user, 2026-10-18).** The first real app on the framework is a migration of ZapFast (crmne/zapfast, MIT), a WhatsApp client in Rust and egui. Its backend stays Rust:
- the `whatsapp-rust` protocol (MIT), the calls stack, the SQLCipher archive and the keyring;
- built as a library inside the app bundle, behind a small C ABI;
- driven from Go through the framework's cgo-free FFI.

The whole UI is rewritten in Go on the framework with the Rex design system, macOS first. Other OSes follow.

**Scope (user):** full parity with ZapFast before the user's first review of it.

**Where:** a private GitHub repo, `AdamAugustinsky/zapfast-gnui`. Upstream is kept as a remote so backend fixes can be merged.

**Alternatives:**
- **A full Go port on whatsmeow (MPL-2.0):** pure Go and no bundled library, but no voice or video calls, no SQLCipher without cgo, and about 150k lines of Rust to rewrite.

**Constraints:**
- **The exception is the app's, not the framework's.** It bundles a non-system native library. The framework's own rule is unchanged: OS system libraries only, no cgo, no third-party code.
- **The ABI.** Plain C calls, with no callbacks into Go where avoidable: commands in, events out, through a pollable fd plus a drain call. Memory ownership is explicit at the boundary. The Rust threads (tokio) never touch the UI.
- **Budgets.** The app keeps them: zero allocations per steady-state frame on the UI side, an idle loop with no wakeups, and content-first startup. Loading the library must not block the first frame.

## D34. Phase 6 is macOS-first (phase 6, 2026-10-18)

**Decision (user, 2026-10-18):** "it should feel macos native (we take care of other operating systems afterwards)". New APIs ship macOS implementations. On Windows and Linux they compile and return `ErrUnsupported`, or keep today's drawn equivalent (menus, dialogs); a second window is refused there. CI stays green on all 8 jobs, and everything phase 5 delivered on Windows and Linux keeps passing. Windows and Linux numbers come only from CI.

**Alternatives:** all three OSes per feature, as phases 1–5 did. That roughly triples the native work before ZapFast is possible.

**Cost:** a parity phase later, whose size grows with this one: hosted views need child HWNDs and Wayland subsurfaces, and the native pieces need drawn versions.

## D35. `clib`: C calls for apps (phase 6, 2026-10-18)

**Decision.** A public package for dlopen/dlsym and plain C calls on `internal/ffi`'s trampolines (D3): integer, pointer, `float32`/`float64` and `bool` arguments and results; no callbacks, no structs by value, no variadics; 0 allocations per call after `NewCall`. darwin and linux now; Windows `ErrUnsupported`.

**Reasoning:**
- D33's ZapFast core lives in another module and cannot import `internal/ffi`. A narrow public surface is safer than exporting `ffi.Frame`, and it keeps callbacks (the hard part) internal.
- D2 is unchanged: the framework bundles nothing and loads only OS libraries. What an app loads is that app's decision, recorded by the app (D33).

**Constraints:**
- Pointer arguments point to Go heap or C memory, never a goroutine stack; C keeps nothing after the call.
- **Errors come back in the same call.** Consecutive calls may run on different OS threads, so thread-local error state (`errno`, `dlerror`, a library's "last error") cannot be read after a call. Libraries designed for `clib` return errors through caller-owned storage in the call itself (ZapFast's `zf_err`, D49). `Open` and `Func` read `dlerror` with the thread pinned for that one call; a caller that must read a thread-local error from an existing library pins the thread around the call and the read.
- A library's own threads must coexist with Go's signal handling under fakecgo: tested with a fixture library whose threads spin and block while Go runs under `SIGPROF` and async preemption.

**Amended in phase 8 (2026-10-27, for D74's libghostty-vt):** `clib` passes **structs by value** (`Call.Struct`, up to 96 bytes, by each ABI's rules: AAPCS64, SysV and Win64 tested against a fixture library) and a float pair (`Call.Float32x2`), and runs on **Windows amd64 and arm64** through `syscall.SyscallN` with `LoadLibraryExW` (`LOAD_WITH_ALTERED_SEARCH_PATH`). On windows/arm64 float arguments are not supported (SyscallN has no float registers there): such a call panics. Callbacks stay internal (`term` uses `internal/ffi`'s directly).

## D36. The Objective-C runtime grows (phase 6, 2026-10-18; revised by F1, 2026-10-19)

**Decision.**
- **Classes across files:** `objc.Define` collects methods and ivars from several files; `platform/platform_darwin.go` is split by concern onto it in wave 0. Every class gets one `uintptr` index ivar (`ClassDef.Index()`) into a Go-side table, replacing the global window; `Ivar` adds more. `SendSuper`/`SuperFrame` call `objc_msgSendSuper`, with the `objc_super` in the frame's scratch words.
- **Callback frames live on the C stack.** Every ffi callback reserves an `ffi.Frame` in its own trampoline frame on the calling thread's native stack (`CB.Frame()`), valid until the handler returns. Main-thread, foreign-thread and nested callbacks all use it, so there is no frame pool, no nested reserve, no exhaustion and no fallback: no callback waits for a frame. Nesting depth is bounded by the native stack (about 0.5 KiB of trampoline per level plus the callees' frames), not by ffi. The global `objc.F` stays main-thread only (checked in `gnuidebug` builds).
- **1024 callbacks** per process (`ffi.MaxCallbacks`, up from 32). A class takes one for all its methods (plus one per `MethodIMP`), a block kind one for all its requests.
- **Per-request blocks** (completion handlers) are stack-class literals: `_NSConcreteStackBlock`, `BLOCK_HAS_SIGNATURE`, the kind's ffi callback as invoke, and two captured integers, the slot and its generation. The literal lives in its slot of a fixed table of 256 (a full table fails the request with `ErrBlocksFull`). The issuing call holds a claim on the slot until `Request.Sent()`, which then poisons the literal, so an API that kept it uncopied gets a stale call, never another request's handler. An API that keeps the block copies it: `_Block_copy` makes a heap copy with its own captures, freed by `Block_release`; no copy or dispose helpers are needed.
- **Claims, not just generations.** Each slot has one atomic word: generation, a `retiring` bit and an active-claim count. A callback claims with a compare-and-swap that succeeds only on a matching generation with `retiring` clear (a one-shot kind completes in the same step); it releases its claim on return. Cancelling (or completing) moves the generation on and sets `retiring` in one step and never waits; whoever brings the claim count to 0 frees the slot. A failed claim is a stale call: it makes only the native acknowledgement the API requires, from its own arguments, never touching a request's context.
- **The generation rule:** a slot never issues a generation twice. Generations start at 1; 0 is never issued; a slot whose generation would wrap past 2^32−1 is retired for good when freed (`Leaks().RetiredSlots`).
- **Process-lifetime blocks** that carry no per-request state may be global (`objc.NewGlobalBlock`), with both `_NSConcreteGlobalBlock` and the `BLOCK_IS_GLOBAL` flag (`_Block_copy` tests the flag, not the isa).
- **Multi-shot callbacks** use selector-based observers where the API has them; the AVAudioEngine tap is a per-request block cancelled when it is removed.
- **Blocks given to us** are valid only during the call that passed them (`objc.CallBlock`). Any we keep goes through `objc.KeepBlock`, which `_Block_copy`s it before storing, and `objc.CallKeptBlock`, which calls it once and `Block_release`s it.
- **Cancellation is specified per API** (the phase-6 plan's table). **A window closing under a sheet calls the sheet's completion 0 times**, so the framework ends an attached sheet with `NSModalResponseAbort` before closing its window, which calls it exactly once.
- **Foreign-thread handlers** only copy into the app's event records, signal and wake. Leak counters (`objc.Leaks`): live, kept and global blocks, delegates, observers, stale calls, refusals, retired slots.

**Reasoning:**
- Every report found blocks the blocking prerequisite (`egui.md` §3, `electron-tauri.md` §1, `gpui-ghostty.md` §3.2).
- A recycled global block is unsafe: `_Block_copy` returns a global block unchanged, so AppKit keeps our literal's address, and a late callback would run whichever request reused the slot. A generation check alone is not enough either: a callback that passed the check could still be running when the slot is reused, so a claim count keeps the slot until it leaves.
- The literal lives in its slot, not in the caller's frame, because a nested request made during the passing call (on the same frame) would overwrite a literal the API had not yet copied.
- GCD promises nothing about how many threads it uses, so nothing may be keyed to a thread. The frame in the callback's own C frame is invocation-scoped by construction and never runs out, which the planned lease pool, nested reserve and per-API fallbacks only approximated.

**Evidence (F1 feasibility tests, MacBook arm64, Rosetta amd64, CI on darwin and Linux):**
- A foreign thread enters Go through fakecgo (`needm`, no M bound to the thread). A cold pthread's first callback allocates 9 objects / 6 KB; later fresh threads 0. Each new concurrency high costs about 8 objects / 6 KB (64 fresh threads at once); repeats, `dispatch_apply` 64-wide, 10,000 callbacks from 21 queues and queue and thread churn allocate 0 (exact `ReadMemStats` windows).
- Cost: about 60 ns per main-thread callback (unchanged), about 1.1 µs per GCD-thread callback including dispatch (attach and detach every time).
- A late call through an old heap copy after the slot's reuse is stale; a callback blocked in its handler keeps its slot through `Cancel` (which returns at once) until it returns; the generation-wrap test retires the slot.
- 32 nesting levels on a Go thread, a fresh pthread and a GCD thread; nested chains keep their frames intact while goroutine stacks grow and move, handlers are preempted and GCs run, under the CPU profiler.
- Block copy per API: NSAlert, NSSavePanel and NSOpenPanel copy the block and call it once on the main thread when the sheet ends, and 0 times when the window closes under it. AVAudioPlayerNode `scheduleBuffer:` copies and calls each completion once on AVFoundation's threads, and synchronously on the caller's thread for a buffer still pending at `stop`; the tap's block is copied, and no handler starts after `removeTapOnBus:` and `Cancel`. UserNotifications, AVCaptureDevice and the notification delegate's thread cannot be tested from an unbundled binary and remain assumptions until a bundled fixture checks them.

**Alternative rejected:** dispatching everything to the main queue. AVFoundation and UserNotifications still call us on their queues, and their completion handlers must be called.

## D37. The application object (phase 6, 2026-10-18)

**Decision.** An NSApplication delegate set before `finishLaunching`, one pump owned by the app (it runs with zero windows), and `app.Main`/`Handler`/`Post`, with `KeepRunning`, `StartHidden` and the Accessory policy. D30 is built for macOS in this phase.
- **App events are dispatched by a run-loop source,** not by the pump or a frame: a version-0 `CFRunLoopSource` on the main run loop in `kCFRunLoopCommonModes`, signalled from any thread. It fires in the default, modal-panel and event-tracking modes, so it keeps working with zero windows and inside native loops (`NSTerminateLater`'s wait, menu tracking, sheets). Native loops start only at safe points, so it never fires during Build.
- **Safe-point work runs from that dispatcher too.** While the outer pump is suspended in a native loop, the source's callback runs the deferred safe-point queue after delivering events (windows opened and closed, sheets and alerts begun, hosts, menu rebuilds), so a "Save changes?" sheet can open while a quit is pending.
- **Four delivery classes. Nothing the framework has accepted is lost:**
  1. main-thread native events (reopen, quit requests, opens, activation, sleep and wake, screens, menu commands) are delivered synchronously from the delegate method, with a startup list for events before `Start` returns;
  2. request completions and notification responses use records reserved before the action that produces them: a ticket per request (64 per service), and a response slot per actionable notification reserved when it is posted (256). A reply is stored in its slot before the system's completion handler is called. A completion arriving on a foreign thread writes its record and signals the source using its callback's own frame (D36), so no frame-free fallback path exists. A full table fails the request with `ErrBusy`, or posts the notification without actions and reports `PostedWithoutActions` (or, if the app chose `EvictOldest`, removes the oldest delivered notification to free a slot);
  3. requests from outside the process (a second instance's arguments) are accepted into a reserved ring only if they fit; otherwise the primary answers `busy`, and the secondary retries for 2 s and then reports the failure;
  4. observations (levels, positions, thermal state) are one coalesced latest value per source: the only class where a value is replaced unseen.
  - `app.Post` is the app's own path from its goroutines, allocation-free and non-blocking; it returns false when full, and the caller keeps the event. Native acknowledgements and resource release never depend on delivery.
- **Quit:** every route (⌘Q, Dock → Quit, logout, `a.Quit()`, signals) arrives as `EvQuitRequested`, synchronously. The default handler asks each window's `CloseRequested`; `a.ReplyQuit(id, allow)` answers. **An answer given inside the request** (synchronously, or a `ReplyQuit` arriving during it) is latched and applied at once.
  - *Revised in F3:* the app's own routes and the quit Apple event (Dock, another app, logout with `kAEQuitReason`) are decided **without `terminate:`**, which is sent only once the quit is allowed, after ending the sheets as cancelled. AppKit's `terminate:` ends every sheet before asking, an alert with its first button, so a Dock Quit or a logout would press a confirmation's default action. The quit Apple event, through a handler of ours, keeps AppKit's reply semantics: refused, its reply carries `userCanceledErr`, which cancels a logout; pending, it is suspended and resumed with the answer.
  - A `terminate:` someone else sends still asks `applicationShouldTerminate:`: `NSTerminateNow` or `NSTerminateCancel` when answered inside it, otherwise `NSTerminateLater`, after which `ReplyQuit` calls `replyToApplicationShouldTerminate:`, never early.
  - A quit arriving inside a native loop entered from Build is asked after the frame: the quit Apple event (a logout included) is suspended and resumed with that answer; a foreign `terminate:`, which blocks until answered and so cannot wait inside Build, is refused and asked again after the frame.
  - An allowed quit is committed: until the termination, later requests are answered yes without asking. Leaving `Main` while a quit waits answers its suspended events yes and ends the dialogs as cancelled before `EvWillTerminate`.
- **No automatic answer.** By default the app's quit policy owns the answer, with no watchdog. `AppConfig.QuitDeadline` is optional; when set, an unanswered quit gets `QuitDeadlineAction`, which defaults to `Cancel`, and the app receives `EvQuitDeadline`. Force-quitting (`Allow`) happens only as the app's explicit choice. Any timeout the system applies at logout is the system's; its length is not documented and is not ours to promise.

**Reasoning:**
- `electron-tauri.md` §1 ("No application object"), `go-and-others.md` §2a, `gpui-ghostty.md` §2: no app can run windowless, refuse a quit or receive an open-URL event without this.
- `NSTerminateLater` (for a foreign `terminate:`), menu tracking and sheets run the run loop in their own modes, so the pump cannot be the only dispatcher, nor the only place safe-point work runs; a common-modes source is both.
- Cancel-then-restart was rejected because cancelling during a logout stops the logout, and, by assumption, a later quit does not resume it; the suspended quit Apple event holds the logout instead, as `NSTerminateLater` does inside AppKit.
- An automatic "allow" would quit over a window that refused, losing the user's work; a deadline that cancels keeps the app's decision.
- Events, not callbacks: closures per event break the zero-allocation and main-thread rules (`go-and-others.md` §3.1). Gio's app-global event stream is the Go-idiomatic model.

**Assumption:** the logout behaviour (a suspended quit event keeps a logout pending; a refusal stops it; a later quit does not resume it) is checked by F3's feasibility test "logout behaviour", run on the MacBook with a dedicated test user, and listed as untested until it runs.

**Constraints:** tested in macOS CI through AppKit state: Dock Quit (a self-sent quit Apple event) and ⌘Q with zero, one and two windows; answers inside `applicationShouldTerminate:` latched with no early reply; delayed replies with app events and a sheet delivered meanwhile; refusals; no answer with and without `QuitDeadline`; and saturation in which every completion, notification response, accepted outside request and the quit arrive, and the only losses are coalesced observations and refused `app.Post` calls.

## D38. Text at the point size (phase 6, 2026-10-18)

**Decision.** Fonts are created at the point size, shaped and laid out there, and rasterised through a context scaled by the backing scale; metrics, pen positions and advances are CoreText's points times the scale. Faces carry their scale, so the glyph-cache key is a face at one scale, a glyph and a variant. Glyphs are rasterised with AppKit's font smoothing, which text can opt out of. rexlook's text metrics needed no refit: rexcompare stays 40/40 (its terminal text is monospace, whose advance does not change).

**Evidence:**
- **Point size.** The advance per em at 13 pt is 14.28 in AppKit and was 13.49 for us at 2× (`docs/design/native-audit.md`, problem 1): SF's 26 pt optical size and tracking. Now it equals `NSFont`'s within 0.05 % at 9–26 pt, at 1× and 2× (`text/opsz_darwin_test.go`). GPUI does it this way (`gpui_apple/src/text_system.rs:489-526`).
- **The cascade.** Pinning `opsz` (`kCTFontOpticalSizeAttribute`) on a pixel-sized font fixes SF but not the fallback fonts CoreText picks: at 13 pt and 2×, Arabic, Hebrew, CJK and emoji runs stayed 1.8–14 % narrower than AppKit's. Point-sized fonts get the point-sized fallbacks.
- **Smoothing.** The condition this entry set, a GnuiShot capture of AppKit text beside ours showing a weight difference, was met with an AppKit `NSTextField` label (the hosted `NSTextView` of N4 does not exist yet) on the MacBook, macOS 27.2: 13 pt SF at 2× has stems of 2.58 px for dark text and 2.91 px for light text in AppKit, and had 2.23 px for both in ours. They are now 2.57 and 2.91. This revisits D21's "slightly bolder text is not needed" on that evidence; rexlook's terminal panes keep their weight (the opt-out).

**How:**
- **Smoothing bands.** CoreGraphics picks one of four dilations from the fill colour's linear luminance Y: below 1/8, below 3/8, below 5/8, and above (found by scanning grey and RGB fills). `text.SmoothLevel(rgba)` returns the band as 1–4, or 0 when the user set `AppleFontSmoothing` to 0. A glyph is drawn into an alpha-only context in the grey at the middle of its band, so the bitmap is still coverage and the renderer still applies the colour.
- **`GlyphVariant` bits.** `Glyph`'s `sub` argument holds the quarter-pixel offset in bits 0–1 and the smoothing level in bits 2–4 (`text.GlyphVariant`). A glyph has at most four smoothed bitmaps, one or two per theme in practice. Colour glyphs ignore the level; the Windows and Linux backends mask it off.
- **The opt-out.** `ui.NoFontSmoothing` on a text box draws its glyphs at level 0. It is a box flag because `ui` is where the run's colour, and so its level, is known; a font role would split the shared faces and the glyph key for one rasterisation choice. `widget` and `rexui` pass it like any other `ui` flag. rexlook's terminal panes use it, as Ghostty draws without thickening by default (`font-thicken`); their pixels are those of d32d248.

## D39. Design tokens v2 (phase 6, 2026-10-18)

**Decision.** `docs/design/rex-design-system.md` §2: colour roles indexed by `Role`, each with a System or Rex source; macOS text styles; control sizes; space, radii, elevation, materials and motion. System values are read live from `NSColor` through the D32 path, without polling, and Reduce Motion, Reduce Transparency and Increase Contrast are followed. Rex keeps its identity roles; dark surfaces are neutral; white goes on the accent.
- **Native colours win over a fixed ratio.** System roles are exactly the system's colours, alpha included: light `secondaryLabelColor` (`#0000007F`, about 3.95:1 composited on white) is kept, though the proposal asked 4.5:1 of `Label2`.
- **Contrast is checked composited.** `theme.ContrastOn(fg, bg, under)` composites the foreground over its real background (itself composited over what is under it); `theme.Contrast` ignores alpha. Floors: primary text ≥ 4.5:1 on every background it is used on; secondary, tertiary and quaternary text and placeholders ≥ AppKit's own composited contrast for that role on `windowBackgroundColor` in the same appearance, computed from live system values. The secondary floor is AppKit's, and is documented as such. *Amended 2026-10-19 (D1 review, user's decision):* the secondary floor is AppKit's **weakest own pairing** for the role (window, group box, stripe, sidebar, toolbar capsule, text field), computed only from colours measured from AppKit (system roles, live or measured, and D0's measured chrome), never from Rex-only roles, because AppKit itself sets these roles below its window contrast (light `Label2`: 3.95:1 on the window, 3.84:1 on the sidebar; dark: 5.92:1 on the window, 4.67:1 on the capsule) and native fidelity is the goal; Rex's own pane, raised surface and glass are held to it (dark `Label2` on Raised is 5.42:1).
- **Traffic lights are stored as the close button's centre,** the unit `app.Config.TrafficLights`, `theme.TrafficCentrePt` and `layoutChrome` take, converted from AppKitRef's frame origins (x + 7): plain 16, 39, 62 at y 16; compact 19, 42, 65 at y 20; unified 26, 49, 72 at y 26; Rex 23, 46, 69 at y 23; spacing 23 pt. This supersedes the origins listed in `rex-design-system.md` §2.3.

**Evidence:** audit problems 3–8 and 11–20; `~/Projects/research/appkit-ref/macbook-blue/metrics.json` (`windows.*.trafficLights`).

**Alternative:** retuning `widget` in place (option A). Rejected as the end state: no variants and no sizes.

## D40. Component layering (phase 6, 2026-10-18)

**Decision.** `widget/base` holds the `Kit` and the headless primitives; `rexui` holds the styled components, one file each, copyable with `tools/rexui add`; `widget` keeps its API as wrappers (`widget.Kit` embeds `*base.Kit`; state types are aliases).

**Reasoning:** with the primitives inside `widget`, the wrappers would import `rexui` and `rexui` would import `widget`: a cycle (`rex-design-system.md` §4.2).

**Alternatives rejected:** painter interfaces (option C: interface calls per row, escaping arguments), and hosting NSButton and friends (option D).

**Amends D28's layering line:** `… → theme/rex, icon → widget/base → rexui → widget → task → app`.

## D41. Native AppKit where the OS adds behaviour (phase 6, 2026-10-18; refined by D52)

**Decision.** On macOS these are native: the menu bar, context and popup menus, NSAlert, the open and save panels, tooltips, materials (`NSVisualEffectView`), the chat composer (`NSTextView`) and accessibility. Everything else is drawn.

**Constraints:**
- Native views are wholly above or below the Metal layer, never interleaved; geometry changes are presented in the same transaction; a host is hidden while a drawn overlay covers it, so popups for a host are placed beside it.
- **The composer's contract:** the app sees UTF-8 byte ranges on scalar boundaries, mapped to AppKit's UTF-16 through a checkpoint table; marked text is visible state (`Marked`, a `Composing` flag) and blocks programmatic replacement; `Replace` runs as a user edit, so it is one undo step; while the app holds a completion active, `doCommandBySelector:` diverts Up, Down, Tab, Backtab, Enter and Escape to the app as host commands; mention styles are temporary attributes, outside the undo stack.
- **Acceptance of the composer** is an automated real-editor matrix run in-process on the MacBook (and in macOS CI where possible): keys through `[NSApp sendEvent:]`, IME input through the `NSTextInputClient` calls an input method makes; covering marked text, undo and redo, paste, autocorrect off and on, completion navigation, the Edit menu, and focus after a sheet. The user runs a short hand checklist before ZapFast's checkpoint: a real Japanese or Chinese input method, dictation, Writing Tools.

**Evidence:** `gpui-ghostty.md` §1 ("Ghostty feels native because the chrome is AppKit") and §3; `rex-design-system.md` §3 ("Draw / host").

**Alternative rejected:** hosting standard controls (option D: AppKit's heap per control, no gain in behaviour).

**Cost:** two text renderers side by side (D38 mitigates), synchronous presents on frames that move hosts (measured), and a z-order rule designers must follow.

## D52. Native shell, custom content; rexlook's language on measured macOS 27 windows (phase 6, 2026-10-19)

**The user's verdicts (2026-10-19):** "the macos-native feel of our programs is still miles behind the superlogical Rex program/demo"; after using the apps: "all the apps that we did very much don't have a macos native-feel to them … they look linux-like, or old versions of macos (much before liquid glass). the only actually good looking and good feeling to use app that we have is RexLook, the rest is quite mediocre"; and "we should not use the macos native component for tabs, we should instead build a custom component fast and native feeling, based on the original rex tabs."

**Decision.** This refines D41 from "native where the OS adds behaviour" to a native *shell*:
- **Native on macOS:** the window and its traffic lights; live materials (the window backdrop, and glass wherever the measured macOS 27 pattern uses it: sidebar, inspector, toolbar capsules, the composer); the menu bar, context and popup menus; alerts, sheets and panels; tooltips; overlay scrollers; a native button only where it matches better than a drawn one (rexlook's ⌘ and +).
- **Ours, drawn:** tabs (Rex's, made fast and native-feeling: select on press, instant switch, system tab shortcuts, key-window dimming) and every content control, in the Rex language.
- **rexlook is the source of truth for the look.** The Rex identity (panes, glass, typography, restraint) sits on the window-level metrics measured from macOS 27.2 (`docs/design/liquid-glass-reference.md`, tool `tools/appkitscenes`): unified toolbar 52 pt with a 15 pt bold title, compact 40 pt with 13 pt; toolbar items in 36 pt glass capsules; a flush, full-height glass sidebar (27.2 has no floating inset sidebar); selection inset 10 pt, radius 8; the toolbar's scroll-edge bar only once content is under it (always when the window is inactive); window radius 16. The gallery, notes, Pilot and ZapFast are rebuilt on it.

**Acceptance.** Live GnuiShot captures next to the `appkitscenes` and `appkitref` references, light and dark, active and inactive, top and scrolled; then the user's eye at checkpoint 1.

**Evidence:** the spike (`docs/design/native-shell-spike.md`, branch `p6-nativeshell`): glass backdrop under a non-opaque Metal layer, startup +7 ms, 0 allocations, idle 0 frames; `gpui-ghostty.md` §1; D0's finding that everything except the window, the traffic lights and live glass can be drawn to within about 2 %.

**Alternatives rejected:** native tabs (`NSToolbar` segmented or window tabbing: the user's call, and a toolbar's title area swallows clicks on drawn tabs); drawing the glass (it cannot follow the desktop or the user's Liquid Glass setting).

## D42. Rich text and selection (phase 6, 2026-10-18)

**Decision.** Pointer-free spans and a per-kit style table. On macOS, paragraphs are laid out by `CTTypesetter` (native breaking, per-line bidi, fallback), cached pointer-free and buildable on workers.
- **Selection is in document order, independent of built boxes.** A `SelectionScope` holds two endpoints, each (stable item id, text part, byte offset), with sentinels `PartEnd` (end of the item) and `OffEnd` (end of a part) so an endpoint can sit in an item that was never built. Built items receive the clipped range they cover; unbuilt rows in between are selected without being built. Dragging past the edge auto-scrolls and keeps extending; prepends leave endpoints alone; removing an endpoint's item moves the endpoint to the nearest survivor.
- **Enumeration:** the scope orders and walks items through an `Enumerator` (`IndexOf`, `First`, `Last`, `Next`). **In a `VList` the framework provides it** from `VListState`'s dense id array and index table, so ⌘A and walking the selected range need nothing from the app. Outside a `VList`, the app supplies its own `Enumerator`.
- **Copy text is the app's:** `Selected()` returns the normalised range and `ForEachSelected` calls back once per item in it with its part range, allocation-free; the app fetches each item's text from its model, so copying never depends on what was built.

**Evidence:** the P0 rich-text and selection rows in `zapfast.md` §2, `egui.md` §2.3 and `go-and-others.md` §2b. `ui/wrap.go` is one font per box and left-to-right only.

**Alternative:** our own UAX #9 and UAX #14 on every OS now. Left for the Windows and Linux phase.

**As built (C2, 2026-10-19):**
- `text.Layout(*Para)` over a reused `CFMutableAttributedString` with each paragraph's base direction set explicitly (DirAuto: rules P2/P3 over Unicode 17 Bidi_Class, skipping isolates, from a table generated by `tools/genbidi` and checked against CoreText's own resolution), `CTTypesetterSuggestLineBreak` and `CTTypesetterCreateLine`. Against an `NSLayoutManager` of the same width (`text/para_darwin_test.go`, 17 samples: Latin, styled spans, Thai, Japanese, Devanagari, Hebrew, Arabic, mixed bidi, emoji, URLs, Times, Menlo, SF 11–22 pt), line breaks are identical, and widths, tops, baselines and glyph positions agree to 0.01–0.05 pt. TextKit sets a line `round(ascent) + round(descent) + leading` points high, with the baseline `round(ascent)` below its top (16 pt for 13 pt SF, not CoreText's 15.31); RichText uses that. `WrapText` keeps its label line pitch, so existing renders are unchanged.
- AppKit's natural alignment follows the UI language, so it puts Hebrew flush left in an English UI. Ours follows the paragraph: right-to-left paragraphs are right-aligned, as chat apps do.
- The cache is pointer-free slabs keyed by text, spans, fonts, width, direction, line limit and ellipsis, evicted by second-chance compaction. It has a budget of layouts, glyphs, text, lines, spans and fonts (`text.ParaBudget`) that it never exceeds; a layout bigger than the whole budget is kept outside it, alone, in storage released once it leaves use. The app declares the budget with `ReserveParas`, which reserves the cache and the layout scratch (worst case of one paragraph of up to 16 KiB) up front, so misses and evictions within it allocate nothing; a miss beyond it may allocate (a longer paragraph grows the scratch once, an oversize one gets its own storage). Undeclared, the budget is `DefaultParaBudget` (1024 layouts, 64 Ki glyphs: 1.7 MiB), which `ReserveRuns` reserves, so an empty app pays about 3 MiB of address space for paragraphs instead of the 27.5 MiB of the limits; a chat app declares more (vlistbench: 4096 layouts, 256 Ki glyphs, about 7 MiB). Idle `phys_footprint` (medians of 3–5 runs, macOS 27.2, M-series) before C2 / with C2 / with the default budget: gallery 42.0 / 42.8 / 42.8 MB, notes 31.0 / 32.0 / 31.8, rexlook 34.2 / 35.0 / 34.7, Pilot 46–60 (bimodal, graphics) in all three, its Go heap 8.6 / 9.8 / 9.6. The 27.5 MiB reservation was address space that an idle app never touched, so the default budget changes what a busy app can grow to rather than the idle footprint.
- Selection geometry follows the caret model: a ligature is split at its caret stops, and the white space hanging left of a right-to-left line keeps its negative extent. An ellipsis takes the font of the last character kept.
- A fresh screen of 24 wrapped messages (`ui/freshscreen_darwin_test.go`, vlistbench's shape) takes 364/583/639 µs (P50/P99/max), against 1302/2789/3100 µs with the old wrap. vlistbench on p6-vlist with this merged: fresh-screen frames are P99 1.8–2.0 ms and max 1.9–3.4 ms, against 3.8–4.2 ms and 6.3–9.7 ms.
- On Windows and Linux, `text.BasicLayouter` applies to spans. Each style run is shaped on its own, runs are placed left to right, and right-to-left paragraphs are right-aligned.

**SH-016 keyboard links (2026-10-22):** `ui.RichLinkKey(boxKey, spanIndex)`
exports the existing `richLinkKey` derivation unchanged. Link/mention spans
participate in the existing build-order focus traversal and overlay scope,
including the macOS text-only Tab preference, AX focus and overlay focus
restoration. Enter/Space uses the controls' existing claimed-key activation
mechanism and reports through `RichSignal.Clicked`; pointer hit/selection
boxes are unchanged. A keyboard-visible ring is drawn on the paragraph's
actual range rectangles, not their bounding union. Disabled, hidden, fully
clipped, truncated-away and removed targets are withdrawn at End.

Cost (64-bit): a reused 32-byte pointer-free target per link, 24 bytes per
rich-text record and 8 per Context; no layout boxes, timers, native views,
maps or warm-frame allocations. Visibility walks a span's range rectangles
each frame; span-key lookup is linear. Identity is the span index, so
reordering spans needs the app's care; no automatic scroll-to-focus. See
`ui/richtext_focus*_test.go` and
[the rich-text guide](docs/guide/richtext.md#keyboard-focus).

## D43. Variable-height lists (phase 6, 2026-10-18)

**Decision.** `VList`: a position held as (anchor item id, offset), measured heights with estimates, and a Fenwick tree for totals and lookups. The state keeps the app's item ids with an id→index table, and changes only with the app's model: `Splice(at, removed, inserted)` (prepend and append are special cases), `Move(from, n, to)` with heights travelling with their items, and `Reset(ids)`. Edits above the anchor shift its index and keep the view still; deleting the anchor item moves the anchor to the next survivor at offset 0; a move keeps the anchor on its item; a reset keeps it if the id survives. Stick-to-bottom and jump-to-item as before. The fixed-pitch `List`/`Table` remain the fast path.
- **Cost of edits:** prepend and append of k items are O(k) (arrays with spare capacity at both ends, an index table relative to a base; an O(n) regrow when a reserve runs out). A middle `Splice` or a `Move` is O(distance): shifting ids and heights, re-indexing every shifted id, and rebuilding the Fenwick tree over the shifted range. A distant move on 1M items is O(n), benchmarked and gated at 2 ms within a frame.
- **Coherent publication:** an edit too long for a frame is rebuilt in a back buffer, 1 ms per frame, while every reader (layout, the anchor, selection, enumeration, semantics) uses the front buffer; the buffers swap at a frame boundary before Build, so no reader sees a half-updated index. Edits arriving meanwhile are queued onto the back buffer before the swap. The back buffer exists only for lists that have needed it.

**Evidence:** Gio's `layout.List` position model (`go-and-others.md` §3.4), egui's heterogeneous rows (`egui.md` §2.4), ZapFast's height cache (`zapfast/src/ui/conversation.rs:2289-2300`). ZapFast deletes messages for everyone, backfills history mid-list and reorders its chat list, so these rules are fixed before the interface freezes.

**Constraints:** 0 allocations, edits included within `Reserve`; under 4 ms of CPU per frame scrolling 1M mixed-height items.

**Sideways (2026-10-27):** a list of rows wider than itself (a file or a diff as `mdview.CodeLine` rows) scrolls sideways as one: `VListOpts.ContentW` makes every item at least that wide and the body scroll on both axes, so ui's own wheel, trackpad, rubber band and bars move all rows by one offset, and a wheel's notches over it still scroll it vertically (the sideways-only rule of `scrollPlain` does not apply to a box that scrolls on Y). The pile above the anchor floats on Y only, so the offset moves it with the flow; restating the anchor sets Y alone (`ui.Context.SetScrollY`, `AnchorScrollY`). `mdview.CodeWidth(k, mdview.CodeColumns(src), opts)` is the width of a file's longest line. A row that must stay in view across (a diff's file header, its counts at the right) is built with `v.ItemFixedX(i)` instead of `Item`: it floats on X only (`ui.FloatingX` at the body's left, which the sideways offset does not move), stays in the flow on Y, and is as wide as the view; in the pile, which moves across with the items, it undoes the body's sideways offset and stretch as the pile undoes the vertical stretch, at the last layout's view width. No allocation, no new state. Rejected: a shared offset applied row by row (each row a sideways-only box would turn the wheel sideways), and a horizontal scroll view around the list (its vertical bar would scroll away).

## D44. Images (phase 6, 2026-10-18)

**Decision.**
- Decoding on workers through ImageIO at display size; a cache keyed by content and size, with GPU and CPU byte budgets and LRU eviction, never evicting what is in view; `gpu.FreeTexture` with generations, and RGBA atlas pages for small images; animated frames decoded lazily for visible images only; the standard library's decoders on Windows and Linux for now.
- **External textures** (`CVPixelBuffer` through `CVMetalTextureCache`) are leased: the lease retains the pixel buffer and both plane textures until the command buffer that used them has completed. Leases belong to the renderer's ring slot and are released when `Encode` reuses the slot after its existing wait (today's `waitUntilCompleted`, frame pacing, unchanged), at once for a frame that was never committed, and otherwise when the process-lifetime completion block reports the command buffer done and the dispatcher reads its status without waiting. At most 16 imports per frame (48 in the three-slot ring); beyond that an import returns `ErrBusy`.
- **Closing a window does not wait for the GPU and makes no latency promise.** The window is ordered out at once; its layer, textures and leases go on a retiring list released only when their command buffers have completed. Nothing the GPU may still read is ever freed on a timer.

**Evidence:** `egui.md` §2.5 (egui decodes every GIF frame up front; textures need freeing), `go-and-others.md` §5 gap 1; our textures are append-only (`gpu/renderer_darwin.go:257`). Metal textures from `CVMetalTextureCache` alias the pixel buffer's memory, which Core Video recycles once released.

## D45. App services (phase 6, 2026-10-18)

**Decision.** One package per service under `app/` (notify, dock, tray, secret, paths, prefs, log, winstate, instance, shell, login, power, perm, locale), imported only when used. Requests go in; completions, responses, outside requests and changes come out by D37's delivery classes.
- **Notifications** reserve a response slot when an actionable notification is posted, store the reply in it before the system's completion handler is called, and are posted without actions (`PostedWithoutActions`) when no slot is free, unless the app chose `EvictOldest`. Slots are re-reserved at launch for notifications delivered by an earlier run.
- **Single instance:** the primary accepts a second instance's request only if it fits its reserved ring and answers `accepted` or `busy`; the secondary retries for 2 s and then reports the failure. Frameworks are loaded on first use after the first frame; the notification delegate is the opt-in exception. Everything is keyed by `AppConfig.ID`. Window state uses our own file, read before the window exists.
- **Login items:** `app/login` covers the app itself (`SMAppService mainAppService`, which passes no arguments) and bundled launch agents (`agentServiceWithPlistName:`). `gnui package` generates each agent's plist from `gnui.json`, with the label `<id>.<name>` and the program `/usr/bin/open -g -b <id> --args …` taken from the bundle id being built, never a fixed string. An app that starts hidden at login uses an agent with `--start-hidden`.
- **Preferences safety (2026-10-22):** `app/prefs` never overwrites a file it could not read (except a missing file): the returned store keeps changes in memory and reports `ErrNotLoaded` on saves until the caller opens a new store successfully. Malformed JSON is still moved to `.corrupt` by default, leaving writable defaults. `Options.KeepCorrupt` instead keeps the malformed file in place, returns `ErrCorrupt`, and blocks saves with `ErrNotLoaded`, so an app can stop startup and retry without a pre-validation race.

**Evidence:** `electron-tauri.md` §3; `go-and-others.md` §3.2 and §3.12. Upstream ZapFast's `packaging/macos/autostart.plist` hard-codes its own bundle id.

**Alternatives:** Fyne- or Wails-style callback APIs, rejected for the allocation rule; `setFrameAutosaveName:`, rejected because it is macOS-only and cannot carry app state.

## D46. Media (phase 6, 2026-10-18)

**Decision.** AVAudioEngine for voice-note playback (with time-pitch speed) and recording taps; AVPlayer with `AVPlayerItemVideoOutput` → `CVMetalTextureCache` for inline video (D44's leases), never a hosted player layer; codecs the OS lacks or that are unverified (Opus, WebP encoding) stay with the app, and ZapFast's core already has them.

**Evidence:** `zapfast.md` §2 ("Media"), `gpui-ghostty.md` §2 ("Inline video").

**Risk:** Go code on AVAudio's queues. Handlers only copy into preallocated rings, using their callback's own frame (D36). A buffer still pending at `stop` has its completion called synchronously on the thread calling `stop`.

## D47. Tooling and the native-feel instruments (phase 6, 2026-10-18)

**Decision.**
- `cmd/gnui` (`package`, `run`, `doctor`) on `gnui.json`, shelling out only to tools that ship with macOS (`codesign`, `hdiutil`, `security`, `plutil`) plus `notarytool` and `stapler` from the Command Line Tools;
- a self-signed `gnui-dev` identity for development bundles (bundle id plus `.dev`), so TCC and Keychain grants survive rebuilds;
- GnuiShot (D19) on the MacBook as the acceptance instrument for live windows, with AppKitRef's live mode as the reference;
- a live harness that drives real AppKit input in-process (`NSEvent`s through `[NSApp sendEvent:]`, `NSTextInputClient` calls on hosted text views), used for gestures and the composer's real-editor matrix;
- a debug overlay with repaint causes, and a loopback agent bridge in development builds, both zero-cost when off.

**Evidence:** `electron-tauri.md` §4; `egui.md` §4; `go-and-others.md` §4.

**Alternative:** ad-hoc signing (today's `mkapp.sh`). Every rebuild voids the grants (GnuiShot README, "Rebuild caveat").

## D48. Our own QR encoder (phase 6, 2026-10-18)

**Decision.** `qr` is written here (byte mode, versions 1–40, mask selection, Reed–Solomon), with a darwin test that decodes our output with Vision and known-answer vectors elsewhere.

**Reasoning:** pairing needs it (`zapfast.md` §2, "UI shell"). An encoder is a few hundred lines; a dependency would need a D2 row and a licence review (`go-and-others.md` §2b, "QR code").

## D49. The ZapFast core ABI (phase 7, 2026-10-18)

**Decision.** Refines D33. A `zapfast_core` cdylib with C ABI v1 (`zapfast-gnui:docs/GNUI-MIGRATION-PLAN.md`, "The core ABI"):
- every command and event is a little-endian binary record generated from one schema (`zfcore/abi/zf.schema`) for both Rust and Go;
- **records are bounded:** at most `ZF_MAX_RECORD` (1 MiB), checked by the generator from per-field maxima and enforced in Rust before enqueueing. Large payloads (decoded pictures such as `Event::ClipboardImage`, pixels in commands, media) travel behind blob ids; history, chat-list and path batches are chunked. An oversized record becomes a small `EventDropped`; a malformed record is skipped; a bad length prefix fails the core rather than spinning. No record can stay pending and block the ones after it;
- **errors come back in the same call** through a caller-owned `zf_err` (code and a 256-byte message), because `clib` calls may change OS thread between calls (D35); there is no thread-local last error;
- a pipe fd plus a drain call, with lossless wakeups; blobs (read in ranges) and frames owned by Rust until freed or released;
- `catch_unwind` under a `panic = "unwind"` profile; an abort remains fatal;
- open (with the cached chat list) split from start (the startup permit, after the first frame);
- a demo core with injection for tests without an account.

**Reasoning:** the allocation gate is process-wide (D27) and receiving messages is steady state, so decoding must allocate nothing on any thread.

**Alternatives:** JSON off the main thread (allocates on every event); callbacks into Go (`clib` has none, D35).

## D50. ZapFast's fork layout and upstream merges (phase 7, 2026-10-18)

**Decision.**
- Upstream's crate gains a `headless` feature. Every seam from the core to egui, eframe, winit, glow, wgpu, rfd, the egui-dependent fastframe crates or a UI module is moved to a new file that the old module re-exports (the inventory is in the migration plan: call frames and `crate::video`; `animation::poster` with the MP4 reader, the openh264 decode loop and the raw-frame helpers it uses, so a sent video keeps its thumbnail, size and duration; `fastframe_shell::Waker`, `AttachmentId`/`ComposerMention`/`PAGE` from `app`, `eframe::storage_dir`, the settings, markup and wallpaper helpers, the UI's `Action` enum with `app_lock` and `notify`, the file dialogs, opener and updater). The target is under about 600 changed lines in upstream's files.
- **Gate:** `zapfast_core` builds and tests with `headless` only, a script over `cargo tree` fails on any UI crate, the dylib contains none of upstream's GPL-2.0 sounds (checked by searching it for a distinctive byte window from each WAV's `data` chunk; a fixture library that embeds a sound must fail the check), and upstream's own `cargo test` still passes. `--all-features` is not the gate.
- **Licences:** our own script over `cargo metadata` audits every transitive dependency of `zapfast_core` against an allow-list and writes a generated section of `THIRD-PARTY-NOTICES.md`; it runs at every merge.
- New code lives in `zfcore/` and `gnui/`; the framework is pinned as a git submodule; `upstream/main` is merged weekly and at releases with merge commits; exhaustive DTO matches catch ABI drift and a triaged summary of upstream UI commits catches UI drift.
- **The split stays private** (user default, 2026-10-18, revisable): nothing is offered to crmne/zapfast.

**Alternative:** a patch queue rebased on every upstream commit. Rejected: `gnui` is published, and upstream moves daily (`zapfast-gnui:AGENTS.md`, "Branches").

## D51. ZapFast's budgets and identity (phase 7, 2026-10-18)

**Decision.**
- **Budgets:** startup ≤ 150 ms warm to a first frame with complete content (the shell and the visible chat rows, no skeleton row), gated on a seeded archive with no migration pending. Skeleton rows have one trigger: the cached chat list is not ready when the first-frame cap expires (a slow archive, including one with a pending migration); that case is measured on fixtures and reported, not gated; 0 allocations in steady state over a scripted demo session; < 4 ms CPU per frame scrolling a 10k-message transcript; idle at 0 presents and ≤ 1 wakeup/s with the demo core; `phys_footprint` ≤ 150 MB idle (stretch 120 MB); the Go executable < 10 MB per architecture, and the dylib's ceiling set by the user after Z0 measures it.
- **The user's defaults, 2026-10-18 (revisable):**
  - a separate identity, `dev.gonativeui.zapfast`, with its own Application Support folder and Keychain items, never sharing upstream ZapFast's archive; its login agent is generated from that id (D45);
  - the updater is built against a local test feed until the user's Apple identity and a release feed exist;
  - full Rex: the Rex field and glass panes around the chat list and conversation;
  - no plaintext chat-list snapshot: names and previews never leave SQLCipher for startup.

**Reasoning:** a separate identity means this app can never open the real ZapFast's archive while it runs; the budgets are the framework's, applied to a real app.

## D53. Private AppKit API: a build tag and a runtime switch, both required (phase 6, 2026-10-19)

**Decision.**
- **Every use of a private system interface in the framework sits behind both switches:**
  - **the build tag `gnui_publicapi`.** The private selector names and their calls live in files tagged `//go:build !gnui_publicapi`; the tagged-in counterpart takes the public fallback. A Mac App Store build (guideline 2.5.1) uses the tag, and its binary does not contain the names (`TestPublicAPIBuildHasNoPrivateSelectors` builds rexlook both ways and scans it).
  - **the runtime option** `platform.Options.PublicAPIOnly` / `app.Config.PublicAPIOnly`, to run the public path without rebuilding. The platform's accessor `Window.privateAPI()` is false under either switch; each use checks it.
- **Current uses:**
  - **lights** (`platform/lights_private_darwin.go`): `NSWindow`'s `setTitlebarHeight:`, `titlebarHeight`, `setStandardWindowButtonGroupOffset:` and `standardWindowButtonGroupOffset`. AppKit places the window buttons of a custom titlebar at `TrafficLights`, the offset calibrated against where the close button lands. They are also used only when all four respond, their type encodings are the expected double and two-double `NSSize` forms (checked once per process), and calibration lands; a failed calibration puts AppKit's height and offset back.
  - **the native shell's materials and backdrop** (`platform/material_private_darwin.go`): `NSGlassEffectView`'s `set_variant:` and `set_adaptiveAppearance:` (the sidebar's and the inspector's glass, as `NSSplitViewController` configures its own), the `_variant` and `_adaptiveAppearance` probe that reads those values from a throwaway split view on a macOS version not listed, and `NSWindow`'s `_cornerRadius` (the backdrop glass follows the window's corners). Each selector is also used only where the view or window responds to it.
- **The public fallback, for lights:** the buttons stay at AppKit's default place (centre about (16, 16) on macOS 27), not at `TrafficLights`. `Window.SystemButtons` reports where they are, so ui keeps content clear of them.
- **The public fallback, for the materials:** the sidebar and the inspector are regular public `NSGlassEffectView` glass (it stays lighter when the window is inactive than AppKit's split-view glass), and the backdrop glass keeps square corners, which the window's own mask rounds.

**Reasoning:** moving the buttons from outside (Electron's `trafficLightPosition`) lasts only until AppKit's next titlebar layout (a title, key or appearance change, full screen), and the group's hover area follows AppKit's model, not the moved frames; holding it from outside needs the private `_mouseInGroup:` anyway (Electron, Godot, iTerm2). With AppKit's own metrics every layout pass places the buttons, their hover areas and the zoom button's tiling menu. The selectors exist on macOS 15 and 27, the systems tested. The tag keeps the names out of a store binary; the runtime switch lets tests and apps exercise the public path in an ordinary build.

**Alternatives:** an `NSToolbar` (fixed centres only: (26, 26) unified, (19, 20) unifiedCompact, and its title area takes the presses meant for tabs drawn in the band); a titlebar accessory (the buttons stay at (16, 16)); re-applied frames (hover areas stay at AppKit's default place); a runtime switch alone (the names stay in the binary).

## D54. Blur over our own content is drawn by our renderer (phase 6, 2026-10-20)

**Decision.** The scroll edge and the toolbar band blur what scrolls under them with a backdrop-blur primitive in our renderer, not with native views over the Metal layer. It follows AppKit's measured recipe: for the band and table headers the "Hard" edge (a blur of radius 6 at ¼ scale, the window colour mixed in at 0.8245 plus 0.03, and a 1-px hairline); for plain scroll views the softer "ThinFilm" recipe. Metal comes first, then D3D11 and GL. Until a backend has it, and under Reduce Transparency, the band is the opaque fill measured from AppKit's blurred band (`p6-pocketfill`: `#FCFCFC` light, `#2B2B2B` dark, tinted by selected rows under it). Native glass stays where it already works, below our layer: the sidebar, the inspector and the window backdrop (N3, D52).

**Evidence** (`docs/research/glass-over-metal.md`, `p6-glassprobe`, Mac mini, macOS 27.2 26B5101f):
- **Native glass sees our content.** Native backdrops placed over a CAMetalLayer sample it live, in the same frame (30 of 30 flash captures), and the titlebar pocket looks the same over Metal as over AppKit content (ΔE ≤ 0.1). So both paths are possible.
- **Cost.** The drawn blur adds 0.07–0.16 ms of GPU time per frame (GPU busy 18.5 % against 15 % with no blur), against 22 % for the native titlebar pocket and 33 % for native toolbar items. Idle stays at 0 presents.
- **Look.** The drawn Hard recipe is within mean ΔE 0.23 (light) and 0.24 (dark) of AppKit; over saturated colour it is ΔE 2.50 (light) and 0.61 (dark).
- **Native glass above our layer** needs a second, transparent foreground layer for the toolbar glyphs, hover and press. Keeping it in step costs about 1.4 ms of main-thread wait per frame (`presentsWithTransaction`: 0 out-of-step frames in 7,129); without that wait, frames get out of step (1 in 4,259, and 2 in 2,128 by another method). An `NSToolbar` also takes every click in the band, even where it is empty.

**Reasoning:**
- The drawn blur changes in the same frame as our scroll state and works in an inactive window.
- It appears in offscreen renders and golden tests.
- Windows and Linux share it.
- It costs a fraction of the native paths, and it needs no second drawable or main-thread wait.

**Risks:**
- The recipe's numbers come from AppKit's private layer names and may change in a later macOS; the probe re-reads them (`-phases inactive-dump`).
- The Liquid Glass slider, Increase Contrast and full screen were not measured, so the drawn band does not follow them yet.

**Alternatives:**
- **Native glass capsules over a drawn pocket,** with a foreground layer for the glyphs (effort L). Possible later, decided by eye once the drawn band ships, but it costs the second drawable, the ~1.4 ms wait, and AppKit's own press response.
- **Hosting an `NSToolbar`.** Rejected: it takes the band's clicks.
- **A transparent `NSScrollView` over our layer, to borrow its pocket.** Rejected: the colour is wrong, and it relies on behaviour AppKit doesn't promise.

**Refined (2026-10-21): soft edges fade.** A backdrop's recipe can fade it out at its top or bottom edge (`gpu.Backdrop.Fade`, `FadeEdge`), as macOS 26's soft scroll edge does under a toolbar, so an app frosts the bar and the tail below it with one box instead of strips of less and less blur (ZapFast's Messages header drew four, with visible bands and an edge where they ended).
- **The look.** Along a smoothstep over the fade, the blur's sigma, the tint's mix, the saturation's distance from 1 and the added constant ease off to nothing: a variable blur, as AppKit's ThinFilm edge has (`variableBlur` with a 1 × 256 mask, which falls along a similar ease, `ref/ref-light-mask0.png`). Over the fade's outer half the result also mixes into the sharp content under it (`smoothstep(0, ½, strength)`, at full resolution in the composite), so the far edge is the content itself. The mix is in the target's encoded values, as the blur is and as Core Animation composites.
- **Metal.** The blur passes take each row's strength from uniforms, and the composite reads the fade's rows from the ring copy's unused `Border` and `Soft`. 0 allocations per frame. Cost on the Mac mini (5K, 2x; `TestBackdropCost`): the Messages frost over the band and 48 px more, fading over 96 px, adds 0.09–0.36 ms of GPU time per frame, against 0.48–0.89 ms for the same as a backdrop and four strips.
- **Direct3D 11 and OpenGL**, which do not blur yet, fade the fallback colour out over the same rows: a shadow of a rectangle whose edge is halfway along the fade, cut to the backdrop, so the shaders are unchanged. A fading fallback is square. The fill of a `Base` fades the same way, so no edge shows where nothing is drawn.
- **Evidence:** `gpu`'s `TestBackdropFade` (over a 3-px checkerboard, the strength falls monotonically by at most 4.5 / Fade a row, measured 0.063–0.065 for a 64-px fade, and the faded edge is the content within a level, top and bottom, three recipes) and `ui`'s `TestBackdropFadeScene` (a conversation in light and dark against the strips).

## D55. macOS means Apple silicon (phase 6, 2026-10-20)

**Decision (Adam, 2026-10-20: "literally don't care about intel macs, we can literally strip support, and also not worry about it going forwards").** The framework and its apps support macOS on Apple silicon (darwin/arm64) only. darwin/amd64 code paths, build targets, universal binaries and CI checks are removed, and building for darwin/amd64 fails with a message naming this decision. `gnui package` builds arm64. Windows and Linux keep amd64 and arm64.

**Reasoning:** macOS 26 is the last release for Intel Macs, and macOS 27, the reference system here, does not run on them; GitHub's last Intel Mac runner goes in August 2027; and the Intel-only paths (struct returns, `NSRange` passing, Rosetta for local checks) cost testing time with no users to serve.

## D56. Video frames on the GPU: YUV textures and per-frame imports (phase 6, 2026-10-20)

**Decision.** Refines D44's external textures (C7):
- **One quad mode.** A YUV texture is drawn by an ordinary `ModeRGBA` quad. The renderer binds its chroma planes (textures 1 and 2) and its conversion (fragment buffer 1: the BT.601 or BT.709 matrix for video or full range, the plane count, quarter turns) with the run of quads that binds it, and the shader converts as it samples; a plain texture's run binds "no conversion". The `Quad` layout, `ui`'s image placement (fit, radius, clip) and the other backends are unchanged, and `k.ExternalImage` is `k.Image` with the app's texture.
- **Two sources.** `NewYUVTexture` and `StageYUV` hold frames from memory (a call's I420, or NV12), staged in GPU order without waiting, like atlas pages. `ImportPixelBuffer` wraps a `420v`/`420f` `CVPixelBuffer` with no copy, for the frame being built only: its id stops resolving at that frame's `Encode`. Imports reuse 16 table indices reserved with the first, so they do not churn the texture table; their generations wrap, so an import id kept for 4,096 frames may name a later import.
- **The completion turn wakes no window.** The completion block of a command buffer with leases calls `platform.SignalDispatch`, which gives the dispatcher a turn without `Wake`'s `EvWake` (every window would redraw, re-import its paused video and complete again, for ever). The safe point calls `Renderer.CollectLeases`, which reads the slots' status without waiting.
- **macOS only for now.** On Windows and Linux `NewYUVTexture` reports `ErrUnsupported`.

**Alternatives:** a `ModeYUV` with per-quad colour information (the `ui` image path and every backend change, and the `Quad` has no room for a matrix); imports that persist until replaced, retired through `FreeTexture`'s list (unbounded, against D44's 48); copying pixel buffers to RGBA (a CPU pass per frame).

## D57. Voice-note audio: the system's player and recorder, no Go on audio threads (phase 6, 2026-10-20)

**Decision (S7, refines D46).** macOS first (D34); on Windows and Linux `NewPlayer`, `Recorder.Start` and `app/perm` return `ErrUnsupported`.
- **Playback.** `media.Player` is an `AVAudioPlayer` over an in-memory WAV that we build around the app's PCM: int16 or float32, mono or stereo, 8–192 kHz, copied once into malloc'd memory that the `NSData` frees. With `enableRate` set before `prepareToPlay`, the rate runs from 0.5× to 2× with the pitch kept. `Position` and `Playing` are one message each and allocate nothing, so the progress bar reads them every frame. The end comes from the delegate's `audioPlayerDidFinishPlaying:successfully:`, which the system calls on the main thread. It completes a ticket reserved at `Play` (D37, class 2): one `Ended` per playback, and none after `Close`.
- **Recording.** `media.Recorder` is an `AVAudioRecorder` that writes 16-bit LPCM WAV (48 kHz mono by default) to a temporary file, with metering on. `Elapsed` and `Level` (`updateMeters`, then `averagePowerForChannel:` and `peakPowerForChannel:`) allocate nothing. `Stop` reserves a ticket, then reads, parses and deletes the file on a goroutine, and the `Recorded` event follows. `Take` hands the PCM to the app, which encodes Opus in its core. `Start` reads `app/perm` first and never touches the microphone unless access is authorized.
- **Permissions.** `app/perm` uses `AVCaptureDevice` (`authorizationStatusForMediaType:`, `requestAccessForMediaType:completionHandler:`). The completion block runs on a system queue and only completes the request's ticket. `Request` refuses with `ErrNoUsageDescription` when the main bundle has no usage string, because macOS would end the process instead of asking.
- **No Go code runs on a real-time audio thread.** The system's player and recorder do all the real-time work. Our only callbacks are the player delegate (on the main thread) and the permission completion (a system queue), and each only completes a record it reserved earlier.

**Alternatives.** D46's AVAudioEngine, with an `AVAudioPlayerNode`, an `AVAudioUnitTimePitch` and an input tap into a ring. Deferred: its buffer-completion and tap blocks run Go on AVAudio's queues (D46's stated risk), and the graph must be scheduled and managed, while `AVAudioPlayer` already keeps the pitch at 1.5× and 2× and reports its own position. Revisit when an app needs streaming, effects, or more than clip playback; calls stay in ZapFast's core (D33).

**Costs** (Mac mini, macOS 27.2 26B5101f):
- `NewPlayer` takes about 8 ms on the main thread (`prepareToPlay`). The process's first takes about 60 ms, because it starts the audio stack, unless `media.Warm` did that earlier on a goroutine. Opening AVFoundation itself takes 0.5 ms.
- Recording goes through a temporary file, about 5.8 MB a minute at 48 kHz mono.

**Evidence** (the `media` tests on that Mac, through the real `AVAudioPlayer`):
- a 1 s sine ends after about 1 s, at 2× after about 0.5 s, and at 1.5× after about 0.67 s;
- seeking moves the position, pausing holds it, and there is one `Ended` per playback and none after `Close`;
- the per-frame reads allocate 0 bytes;
- WAV files from AudioToolbox's writer (which `AVAudioRecorder` uses) parse back exactly.

Live microphone capture was not run: access cannot be granted headlessly, so that test skips unless the process is authorized.

## D58. `media.Video`: frames pulled in Build, idle when paused or hidden (phase 6, 2026-10-20)

**Decision.** Refines D46 (S8). `media.Video` is an `AVPlayer` whose item has an `AVPlayerItemVideoOutput` (biplanar `420v`, Metal-compatible). There is no frame callback:
- **Pulled in Build.** While its box shows (`Kit.ImageShown`), the app calls `Video.Frame`, which asks the output for the pixel buffer of the time the frame will show (`itemTimeForHostTime:` at the frame's time plus 8 ms, `hasNewPixelBufferForItemTime:`, `copyPixelBufferForItemTime:`), keeps it as the current frame, imports it (D56) and returns the delay to the next frame. The app passes that to `WakeIn`.
- **The rate.** That delay is the frame interval less 8 ms, so the display tick it lands on is the one the frame is due at. Waking at the full interval missed that tick about one time in five: 24 frames drawn per second for a 30 fps clip, against 30 with the lead (Mac mini, 60 Hz).
- **Idle.** Paused, ended or hidden, `Frame` asks for nothing, so the window draws nothing (0 frames a second, measured). A seek while paused pulls until the frame of the time it went to comes (one from before the seek can come first), 3 s at most; while playing, the frames just after that time settle it, so a pause soon after a seek does not keep pulling.
- **Speed.** `SetRate` (0.5–2) sets the player's `defaultRate`, and its `rate` while it plays; the item's `audioTimePitchAlgorithm` is set to Spectral, which keeps the pitch (the tests check the speed, not the sound: their clips have no audio track, and macOS 15 reads the property back differently). `Frame`'s delay divides by the rate.
- **`Play` wakes.** `Play` on a video that was not playing calls `platform.Wake`, so every window draws a frame and the one showing it starts pulling. Without it, `Play` from outside a frame or an event (a run-loop callback) drew nothing until other input came (0 frames a second, measured).
- **Off the main thread.** The track's size, turn (from `preferredTransform`, in quarter turns) and rate, and the poster frame (`AVAssetImageGenerator`), are read on a goroutine, which then wakes the app.
- **The end.** `AVPlayerItemDidPlayToEndTimeNotification` reaches a per-slot observer object, kept for the process because a late notification may still arrive. It sets a flag and, without a loop, offers D57's `Ended` event (`EventOf`: A the kind, B the video's ID, from the Players' and Recorders' numbering) to a ring of the videos' own, 64 records: unlike a Player's reserved ticket, a video left paused holds no record the players need. The main thread then acts on the end (see the refinement below).
- **AppKit before AVFoundation.** AVFoundation loaded without AppKit, as when a video plays offscreen before the app starts, breaks every later `NSView` layer (`-[NSViewBackingLayer NS_setView:]` unrecognized, macOS 27.2; reproduced with the video tests, not with D57's `AVAudioPlayer` or `Warm`). `media` opens AVFoundation through one function that loads AppKit first, for videos, players, recorders and `Warm`.
- Windows and Linux report `ErrVideoUnsupported`.

**Alternatives:** a display-link or `requestNotificationOfMediaDataChangeWithAdvanceInterval:` callback per video, rejected because it wakes for videos that do not show; an `AVPlayerLayer` hosted over our layer (D46 rejects it: no rounded clipping, z-order or offscreen render).

**Refinement (2026-10-21): a poster without a player.** `media.LoadVideoPoster(path, maxSide, done)` produces only the poster frame, for a list that shows many clips it isn't playing (ZapFast's downloaded clips without a thumbnail). It shares `Video`'s asset construction and `AVAssetImageGenerator` call; it creates no `AVPlayer` or item. It reads the asset on a worker (a locked OS thread with its own call frame and autorelease pool, as `Video`'s load) and calls `done` there once, with premultiplied sRGB RGBA that the caller owns. A callback, not an app event, because the result is a one-shot transfer with no handle or lifetime to track. `Video`'s behaviour is unchanged; its poster and this one match byte for byte. Windows and Linux return `ErrVideoUnsupported`.

**Refinement (2026-10-21): the end is handled without a frame.** A looping video in a hidden window didn't loop. Its restart was left to the next `Frame`, and a hidden window draws none. Past its end it played on over no media (`actionAtItemEnd` None): no picture and no sound, with `currentTime` past the duration (4.5 s into a 3 s clip, measured). When the window showed again, the position jumped back to 0. A video that doesn't loop still reported `Playing` after its end. CI's `TestVideoInWindow` saw this as "playing: true at 63.6 ms": its position was read just after frames resumed and restarted the loop. The clock itself runs while hidden (1.5 s after `Play`, the position was 1.5 s). The notification's handler now has the observer's `gnuiVideoEndedOnMain:` performed on the main thread (`performSelectorOnMainThread:`). That method acts on the end (`takeEnd`): a loop seeks to its start and plays on (unless paused meanwhile); another video stops at its end. `Frame` does the same if it comes first. No frame is drawn or pulled for it: a hidden window stays idle.

**Refinement (2026-10-21): video posters are image-cache sources.** `img.VideoPoster(path)` uses the cache's workers, decode box (including one free side and `Cover`, never enlarged), budgets, uploads and failure states. `internal/videoframe` owns the shared extraction, preserving `LoadVideoPoster` and `Video`'s premultiplied sRGB pixels and preferred transform without importing `media` into `img`. Extraction is synchronous on the worker; its autorelease pool releases the generator and its asset reference before returning. A closed cache's existing job ownership releases late pixel buffers. Windows and Linux fail through `Cache.Err` wrapping `errors.ErrUnsupported`. The app keys the file and revision separately from its icon; `Animate` has no effect.

## D59. `media.OpenPlayer`: files through the system's decoders, opened off the main thread (phase 6, 2026-10-21)

**Decision.** `media.OpenPlayer(path)` makes the same `Player` (Play, Pause, Seek, Position, Duration, rate with the pitch kept, volume, `Ended`, Close, the `MaxPlayers` cap) over an `AVAudioPlayer` `initWithContentsOfURL:error:`, so ZapFast plays what its core cannot decode (MP3, AAC, M4A), the user's notification sounds and system sounds, with no `afplay`. Windows and Linux return `ErrUnsupported`, as the rest of `media`.
- **Async open (framework rule: no blocking I/O on the main thread).** `NewPlayer` is 8 ms of `prepareToPlay` on the main thread, but opening a file reads it (a slow or network volume, an MP3 scanned for its length). So `OpenPlayer` takes a slot and an event record (D37, class 2) and returns at once; a goroutine stats the file, makes the `AVAudioPlayer` through `internal/cf` (the way `Warm` does), enables rate, prepares it, reads `duration`, and completes the record: `Opened`, or `Failed` with the error in `Player.Err`. Before that, `Ready` is false, `Duration` and `Position` are 0, `Play` returns `ErrState`; `SetRate` and `SetVolume` are kept and applied on attach.
- **Attach on the main thread.** The object, not Go code, is handed over: the first `Player` method that finds the job done sets the slot's delegate (the one `Ended` uses) and applies rate and volume. `Ready`, `Duration`, `Position` and `Playing` stay allocation-free.
- **Close while opening.** A job's state (opening, done, cancelled) is compare-and-swapped by the goroutine and by `Close`: whoever loses frees nothing twice, and the loser of the race that holds the object releases it. The slot and record go back at `Close` (a failed open gives its slot back at once).
- **Errors.** A missing file wraps the file system's error (`fs.ErrNotExist`); a file that is not audio, empty, or a directory is `ErrFormat` with the system's description.

**Alternatives.** A synchronous `OpenPlayer` on the main thread: simpler, but blocks on I/O. Reading the file on a goroutine and handing the bytes to `initWithData:`: copies the whole file and loses streaming decode of long files. A Player that blocks `Play` until ready: hides the wait but needs a lock on the main thread.

**Evidence** (the `media` tests on a Mac mini, through the real `AVAudioPlayer`): an AAC/M4A made with `AVAudioFile` opens, lasts 1 s, advances, ends once after about 1 s, and after about 0.5 s at 2×; `/System/Library/Sounds/Tink.aiff` opens and plays to its end; a missing file, text named `.mp3`, an empty file and a directory give `Failed` with the error; 40 opens closed at staggered times leave no record or slot; the `MaxPlayers` cap holds; the per-frame reads allocate 0 bytes.

## D60. HTTP(S) downloads: the system's NSURLSession on macOS, net/http elsewhere (phase 6, 2026-10-21)

**Decision (Adam's speed-mode fast lane for ZapFast's self-updater).** `app/fetch` is a small streaming HTTP(S) client: `Get(ctx, url, w, Options)` writes the body of a GET to `w`, and `Bytes(ctx, url, limit, Options)` returns a small body. Options: extra headers, an overall timeout, `MaxBytes`, `Progress(received, total)` and a `Proxy` (HTTP, HTTPS or SOCKS5, with optional user and password). A status outside 2xx is a `*StatusError`; a longer body than `MaxBytes` is `ErrTooLarge`. On macOS it uses `NSURLSession` (an ephemeral session, no cookies or cache, a delegate queue of its own); on Windows and Linux it uses `net/http`. A program that imports `app/fetch` on macOS links neither `net/http` nor `crypto/tls`.

**Why:**
- **Size.** `net/http` and `crypto/tls` pull about 4 MB of Go code (network stack, TLS, X.509, HTTP/2) into a binary whose budget is under 10 MB. The system already has all of it.
- **The system's trust store and proxies.** `NSURLSession` uses the keychain's roots and the user's proxy settings (System Settings, PAC files, per-network rules) with no code from us, and it gets the OS's TLS fixes without a new release of the app.
- **The cost** is that the two paths behave alike only where the API reaches (see the package documentation), and the macOS path is our code on foreign threads, which `net/http` is not.

**How it works on macOS:**
- The delegate is a class made at first use with the runtime's functions and a call frame of its own (`internal/objc`'s class builder is for the main thread). Its callbacks run on a serial `NSOperationQueue` the call creates, never on the main thread. They copy what arrives into a bounded channel; the calling goroutine does the writing and calls `Progress`. A full channel holds the delegate queue back, and through TCP, the server.
- Cancelling the context cancels the task and returns at once, without waiting for the queue. The response completion handler cancels the task for a non-2xx status or a length over `MaxBytes`, so such a body is not downloaded.
- `Accept-Encoding: identity` is sent by default on every platform, so an archive arrives as the server stored it, with the length the server announced.
- A set `Proxy` goes in `connectionProxyDictionary` (`kCFNetworkProxiesHTTP*`, `kCFNetworkProxiesHTTPS*`, `kCFNetworkProxiesSOCKS*`, `kCFStreamPropertySOCKSUser` and `Password`). An HTTP proxy carries http and, through CONNECT, https. Its user and password answer the 407 in the task delegate's challenge method.

**App Transport Security** (measured with a test program on macOS 27, bare and in a signed bundle):
- A bare executable (go run, go test) is not subject to it: plain http works everywhere.
- In a bundle, plain http works to loopback, private and link-local addresses, `localhost`, names with no dots and `.local` names. Any other plain http host (a dotted name, a public IP address) fails with `-1022`, which the package returns as `ErrInsecure`, unless the Info.plist has `NSAppTransportSecurity` with `NSAllowsArbitraryLoads` or an `NSExceptionDomains` entry with `NSExceptionAllowsInsecureHTTPLoads` for that host. So ZapFast's local test feeds work without an Info.plist key, and real feeds are https.

**Limits we accepted:**
- An HTTP proxy's credentials work for https URLs (CONNECT) but not for plain http URLs on macOS: the system returns the 407 without a challenge (the same with the credential storage, the session-level challenge method and the proxy dictionary tried); the call fails with a `*StatusError` 407. SOCKS5 credentials work for both.
- A TLS-secured proxy (`ProxyHTTPS`) is `errors.ErrUnsupported` on macOS: `connectionProxyDictionary` has no such proxy. (`proxyConfigurations` on macOS 14 and later could carry one; it needs the Network framework's C API and a trusted proxy certificate to test, so it waits for a use.)
- Without `Timeout`, a stalled macOS transfer is cut after 24 hours, not the system's 60 seconds; the context is the limit, as with `net/http`. CFNetwork may hold back a very small body chunk (a few bytes) until more arrives or the response ends.
- On Windows and Linux, `net/http` reads the proxy from the environment (HTTP_PROXY, HTTPS_PROXY, NO_PROXY), not from the system's settings.

**Evidence** (Mac mini, macOS 27, darwin/arm64, `-trimpath -ldflags="-s -w"`):
- hello world: 1.57 MB. Hello world that calls `fetch.Bytes`: 2.18 MB (+0.61 MB: the FFI layer, the Foundation calls and the delegate). Hello world with `net/http`'s `http.Get`: 5.58 MB (+4.0 MB).
- `go list -deps` of the `fetch` program lists neither `net/http`, `crypto/tls`, `crypto/x509` nor `net`; `go tool nm` finds no `net/http.` or `crypto/tls.` symbol in it (998 in the `net/http` program).
- The `app/fetch` tests run on loopback servers against the real `NSURLSession`: a 12 MB body with progress, an unknown length, cancelling mid-transfer (returns in milliseconds, the server sees the connection close), a 404, redirects, `MaxBytes` (announced and unannounced), timeouts (before and during the body), headers, no decompression, `Bytes`, an untrusted certificate, 72 concurrent transfers, a slow writer, an HTTP proxy that sees the request, proxy credentials, a SOCKS5 server with and without a password.

## D61. Self-update on macOS: same signer, a helper copy, a health marker, rollback (phase 6, 2026-10-21)

**Decision (UP-003, UP-004, UP-006).** `app/selfupdate` replaces a running `.app` with a newer build of itself and undoes it if the new build does not start. macOS first (D34); Windows and Linux return `ErrUnsupported`. Downloading and the publisher's archive signature stay with the app (ZapFast's Ed25519 manifest; fetching is `app/fetch`'s, D60).
- **Supported** refuses a copy that is not a bundle of its own, is App Translocated, is on a read-only volume, is not writable by the user (the bundle, its `Contents` and its folder), is a `gnui run` development bundle (`.dev`), or is signed ad hoc (its designated requirement is its own code hash, so nothing can replace it). Package-manager copies are the app's check.
- **Prepare** reads the zip's directory before unpacking and refuses absolute and `..` names, devices and pipes, any entry reached through a link or sharing a link's name (compared case- and Unicode-insensitively, erring towards a match, and with the code points HFS+ skips when it compares names dropped, on every volume: U+200C–200F, U+202A–202E, U+206A–206F and U+FEFF, the set measured on a real HFS+ volume by a test; APFS skips none, so this only matches more), links leaving the bundle, more than one top-level item, and more than 8 GiB or 200,000 entries. `/usr/bin/ditto -x -k --noqtn --noacl` unpacks the bytes that were checked (the open file as fd 3) into a private folder on the bundle's volume: `selfupdate` in the app's cache folder, or a hidden folder next to the bundle. The tree is checked again on disk: links are resolved for real, hard links refused, setuid/setgid and group/other write cleared.
- **The same-signer rule.** The staged bundle must pass `SecStaticCodeCheckValidityWithErrors` with strict validation, every architecture, nested code and `kSecCSRestrictSymlinks`, against **the running app's own designated requirement** (`SecCodeCopySelf` → `SecCodeCopyDesignatedRequirement`), and must have the running app's `CFBundleIdentifier`. For a Developer ID app that requirement is its identifier plus its team. A requirement can be injected (`Options.Requirement`) for tests, and is honoured **only in a Go test binary** (`internal/launchguard.TestBinary`, by the `pkg.test` name; the helper's copy keeps the executable's name, and the test bundles name theirs `testapp.test`). Anywhere else `options()` drops it with one warning, at the one place every use reads it: an error from `Configure` that nobody checked would have left it in.
- **No downgrades.** The staged bundle must be newer: `CFBundleShortVersionString`, then `CFBundleVersion`, each as period-separated decimal integers (Apple's documented form; a missing trailing component is 0). Older, equal, or not in that form is `ErrNotNewer` / `ErrRejected`, in `Prepare` and again in the helper, unless the app sets `Options.AllowDowngrade` (a rollback the user asked for), which the staged update carries to the helper.
- **The helper** runs from a copy of the whole running bundle in the staging folder (`helper/<Name>.app`, `ditto --noextattr --noacl`: an APFS clone, its quarantine removed), started with a private argument. Until 2026-10-28 it was a copy of the executable alone, which macOS kills at exec when the app is Developer ID-signed: the signature binds the bundle's `Info.plist` (ad hoc signatures do not show it). `InstallAndRelaunch` waits (up to 20 s) for the helper's byte on an inherited pipe (fd 3), written once it holds the staging lock, and fails when the helper ends first, so a helper stopped at launch is an error rather than an app that quits for nothing; the app calls `RunHelperIfAsked` first thing in `main` (not wired into `app.Run`, which runs after the app's own setup). It waits for its parent to exit (reparenting; 60 s), checks that the bundle is the same inode and app, verifies the staged copy again against **its own** designated requirement (the same binary's, so a forged job cannot weaken the rule), swaps with `renamex_np(RENAME_SWAP)` (two renames with recovery where unsupported), and relaunches through `NSWorkspace openApplicationAtURL:configuration:completionHandler:` (a new instance, activated, no system alerts). Launch Services answers only once an app checks in, so after 10 s the helper finds the process by its executable (`proc_listallpids`, `proc_pidpath`); a test binary opens nothing through it (`internal/launchguard`). The staging folder's lock file is held (shared `flock`) from `Prepare` until the helper has its own shared lock on it, which it opens itself, so a later `Prepare` only removes staged folders nothing holds. Until 2026-10-28 the app passed its locked descriptor to the helper (fd 3); in 1 launch of 14 macOS revoked the helper's access to the file while syspolicyd checked the new process (the kernel logs `syspolicyd revoked access to …/lock`), the inherited descriptor was dead (EBADF) and the helper refused the job. Only the pipe, which has no path to revoke, is inherited now; `TestUpdateWhenTheInheritedLockIsRevoked` revokes the helper's inherited file descriptors the same way. Each step logs a line to `selfupdate.log` (app/log) in the app's log folder.
- **Health and rollback.** The new build calls `Started` after its first frame, which writes a marker named by a per-update nonce with its pid. Without it within 30 s, or if the process ends first, the helper stops it by pid (SIGTERM, then SIGKILL, only while the pid runs the bundle's executable), swaps the old bundle back, records why, and relaunches the old build, whose `LastResult` reports `RolledBack`. On success it removes the backup and the staging folder. The record (`selfupdate/state.json` in the app's data folder) identifies the versions by the bundle's inode, so an app whose helper was killed finishes the job itself: the new build keeps the update at `Started`, the old one reports `Failed`.

**Reasoning:** the same-signer rule makes the code signature, not the archive's path or name, the authority for what may replace the app, and it costs no key of our own; a second line behind the app's publisher signature. A copied helper needs no second signed executable in the bundle and has the app's own signature and team (the whole bundle is copied so that the signature validates as it does in place), which App Management requires to modify the bundle. The marker and inode record make the outcome visible to whichever build runs next, even when the helper dies.

**Alternatives:** a bundled helper app or a launchd job (Sparkle 2's XPC installer; more packaging, more signing); `/usr/bin/open -n` (no pid and no error); Gatekeeper on the new build (keeping quarantine: a first-launch prompt mid-update, which the health timeout would roll back); `NSItemReplacementDirectory` for staging (its `TemporaryItems` parent cannot be listed, so leftovers cannot be found or removed with Go's `RemoveAll`).

**Risks:**
- Same-user code can change the staged bundle between the helper's check and the swap; it can already rewrite the user-writable bundle itself.
- An app whose entitlements need a provisioning profile has not been tried (the copy carries the bundle's profile).
- The helper copy costs a clone of the bundle (a full copy on HFS+) for the length of the update.
- A slow first start (a long migration) is rolled back at 30 s and stopped mid-way: such an app raises `HealthTimeout` or calls `Started` earlier.
- Another user running the same bundle keeps running from the backup until it is removed.

**Evidence** (`go test ./app/selfupdate`, Mac mini, macOS 27.2 26B5101f): ad-hoc test bundles of `internal/testapp` with the requirement `identifier "dev.gonativeui.selfupdatetest"` and a launcher that runs the executable directly: a good update is swapped in, reports healthy and its backup is removed; a build that hangs or exits without `Started` is rolled back and the old build reports why; tampered, unsigned, other-identifier, other-signer, older and same-version bundles and `..` or escaping-link archives are rejected, and an allowed downgrade installs; the same bundle under a name that is not a test binary's ignores the injected requirement and refuses to update; an unwritable folder, translocation, `.dev` and ad-hoc running code are reported by `Supported`; the copied executable derives the same designated requirement. `GNUI_LIVE_SELFUPDATE=1` opens a test bundle through Launch Services.

## D62. Rex dark fitted to the reference's dark screenshot (2026-10-26)

**Decision.** Rex's dark look is fitted to Superlogical's dark screenshot (`rex-screenshot-dark@2x.webp`, public since the testing announcement), as the light look is to the light one: the field runs from a warm plum (`#3A3238` at the top) through a quiet warm ink (`#262122`) to umber (`#27221C`), with rosier and more amber edges; the unfocused glass is `#362F32` at 50 %; the focused surface is `#2B2527`; the tab capsule, pill and labels and the terminal's text greys are warmed to match. The accent and the terminal's hues are unchanged.

**Reasoning:** the dark look was designed before a dark reference existed, as a violet ink (`#2A2C3A` panes, `#17181E` gutters), and read cool and blue beside the real product, whose inks are low-saturation plum and umber (gutters `#2C2220`, panes `#332A2B` to `#222020`). ZapFast Go takes the Rex look as its only one, so the dark has to be Rex's.

**Kept:** the roles' macOS-neutral dark surfaces (D39: `Pane` `#1E1E1E`) for the native components; an app that wants warm ones sets them (ZapFast's theme does). Contrast floors hold: the dimmed terminal's Dim, Blue and Purple were lifted to stay at 4.5:1 on the lighter warm glass.

## D79. Rex's controls are the default; AppKit's look is the opt-in (2026-10-27)

**Decision.** `rexui`'s push buttons (Default, Primary, Destructive, Plain), bordered icon buttons, toggle buttons and segmented controls are capsules at every size by default, and a toggle that is on or a chosen segment is a quiet tint of the accent (14 % in light, 24 % in dark) under the label's colour. AppKit's rounded rectangles and blocks of the accent, the shapes `tools/appkitref` measured, stay one call away: `rexui.UseAppKitControls()`. `theme.Resolved.SetBackdrop` sets the theme's Backdrop and turns it off under Reduce Transparency. The rules an app follows in Rex are a guide chapter, `docs/guide/rex.md`.

**Reasoning:** ZapFast's move to Rex (Zap) set exactly these recipes in the app, and every one was a correction Adam asked for: controls that read as an older macOS beside Rex's tabs and dialogs, a toggle shouting in the accent. A framework whose components default to AppKit's look makes each app repeat that work, and the next app repeats the mistakes first. Rex is the look the framework is for (D17, D40); the measurements still hold for the colours and sizes, and `TestRecipesMatchAppKit` checks them under the opt-in.

**Kept:** the toolbar's and Liquid Glass buttons' recipes, which were already capsules or AppKit's glass; the colours of every recipe.

## D80. A lost GPU device is rebuilt in place (2026-10-28)

**Decision.** A renderer and its surface recover from a lost device between frames; the app and its windows do not notice, beyond one repaint. `gpu.Surface` and `gpu.Renderer` report `DeviceLost` (Direct3D 11: `DXGI_ERROR_DEVICE_REMOVED`, `_RESET`, `_HUNG` or `_DRIVER_INTERNAL_ERROR` from `Present` or `ResizeBuffers`, or `GetDeviceRemovedReason`; EGL: `EGL_CONTEXT_LOST`, `EGL_BAD_CONTEXT`, `EGL_BAD_DISPLAY` or `EGL_NOT_INITIALIZED` after a failed make-current or swap; Metal: a command buffer that failed with `MTLCommandBufferErrorDeviceRemoved`). `Surface.Recover` makes the device level again on the same window (Direct3D: device, swap chain and back-buffer view; EGL: display, context and window surface; Metal: the layer's device and the queue) and `Renderer.Rebuild` builds the pipeline on it and makes every live texture again under the **same id, size and kind**, empty. `SimulateDeviceLoss` marks either lost, so each backend's path is tested without a GPU reset.
- **Owners refill, not the renderer.** The texture ids survive, so the text atlas's `SharedAtlas`, the icon atlas's texture, the image cache's pages and widget masks keep working; each uploads again from the pixels it keeps in memory. The text atlas does it through `ui.Context.AtlasRestore` (the shaper marks every page dirty in full: `text.System.DirtyAll`), the others when the renderer's `Epoch` (rebuilds so far) differs from the one they last filled at: `icon.Atlas` at its next `Prepare`, `img.Cache` at its next `Poll` (it takes every image off the GPU and queues those whose pixels it has, a few a frame like new decodes; the others are requested again), `gpu.PathMask` at its next `Mask`. `Context.AtlasSync` with a new uploader and the first `ShareAtlas` of an atlas with no textures also upload clean pages in full now.
- **The app** (`app/devloss.go`) checks after each frame. It recovers every window's surface, rebuilds the shared renderer once, restores the shared atlas and owes every window a repaint; a failed recovery is retried every second. The renderer drops its objects on the old device first (`Renderer.DropDevice`: Direct3D cannot make a window's new swap chain while anything references the old device); on macOS and Windows (D68) the windows move to one new `gpu.Device`; on Linux the one surface makes its own context. `Offscreen.Frame` recovers a renderer that found its device lost the same way.

**Reasoning:** rebuilding in place keeps every holder of a `TextureID` valid with no registry of owners to notify, which is what the two alternatives needed; the text atlas is the one owner that must say "all pages" because its dirty-region protocol had already consumed the clean ones. The epoch lets owners that already keep their pixels for other reasons (the icon atlas's `pix`, an image's decoded buffer, a mask's `pix`) restore without a callback list.

**Alternatives:** a new `Renderer` and new ids (every owner re-created and re-wired: the icon kit, each window's widgets, the image cache, the shared atlas; `AtlasSync`'s own doc said it could not restore pages); an owner callback list on the renderer (ordering and lifetime of the callbacks, a window closing during recovery).

**Risks:**
- Not exercised with a real removed device: Windows CI runs the surface test with a simulated loss on WARP (a real TDR needs hardware), Linux has the offscreen path and the error classification, and the windowed app path (macOS shared device, Windows swap chain) has no live test; `go test ./app` covers the offscreen recovery only.
- Textures an owner has no pixels for come back blank: a paused video's poster (`media`) and a YUV texture until it is staged again. Images whose decoded pixels were dropped (`Options.CPUBytes`) are requested again, so they flash.
- Metal's removal is rare on Apple silicon (one built-in GPU, D55); an eGPU-less Mac practically never takes this path.

## D81. A paragraph layout says at which widths it holds; tabular digits are a font feature (2026-10-28)

**Decision.** `text.ParaView` carries `FitFrom` and `FitTo`: the widths at which a fresh layout of the same `Para` would be this layout. `ui.fitRich` keeps a shrink-wrapped paragraph's layout only at the width it was laid out at or inside that interval, and lays out again otherwise. `BasicLayouter` (Windows, Linux) computes the interval exactly: every comparison that decided a break or the ellipsis cut (`measure <= width + 0.01`) records its measurement, the widest that fitted bounds the interval from below and the narrowest that did not from above, with a 0.002 px margin against rounding. A layout whose runs cannot be measured, or one cut by `MaxLines` without a width, certifies nothing. The CoreText typesetter reports no measurements; its interval stays the old premise (the widest line to the width laid out at), which passed a sampled sweep and is not proved. This answers #35, whose reproduction (an Arabic paragraph at 13 pt, scale 2, laid out at 61.5 px, widest line 59.17 px, twelve lines fresh at that width) is `ui.TestFitRichBasicLayoutRenderedWidth`.

`text.FontDesc.TabularDigits` gives every digit one width: CoreText's number-spacing feature on the font's descriptor (as `NSFont.monospacedDigitSystemFont`), DirectWrite's `tnum` tabular figures passed to `GetGlyphs` and `GetGlyphPlacements`, HarfBuzz's `tnum` on Linux. It is part of `FontDesc`, so fonts with and without it cache apart. Pilot's size column uses it in place of a box per digit (#27).

**Reasoning:** the alternative the issue lists, recording the break measurements in the layouter, is the only way to know the interval; deriving it from rendered widths is what failed. A `FontDesc` flag follows the existing description-keyed font cache with no new key type.

**Not done:** an exact interval for CoreText; the Windows tabular path and its test are compiled and vetted here, run by CI only.

**Also (#6):** `text` opens AppKit before its first CTFont (b6d90c5), which is the root cause fix for a CoreText system font made before the first window; the hidden-window workaround in `cmd/shelldemo` is gone.

## D82. Continuous corners are an option of the rounded-rect primitive; Rex stays circular (2026-10-28)

**Decision.** A shape quad can ask for macOS's continuous corner (a squircle) with `gpu.ShapeContinuous` in its `Tex` (shape quads name no texture, so the 108-byte record is unchanged; the Metal, Direct3D and GLSL shaders each add `crect_sdf` and read it, the GLSL one through a new instance attribute for `Tex`). The corner of radius r reaches 1.52 r along both edges, no further than half the rect's smaller side, and follows a superellipse of exponent 3.3, with the distance taken as the norm's first-order estimate. `ui.Theme.ContinuousCorners` makes every box's fill, border and hover overlay ask for it; `theme.Theme.Corners` sets it (`CornersDefault` is continuous on macOS and circular elsewhere). Shadows stay circular. `rex.Theme` sets `CornersCircular`.

**Reasoning:** AppKit's selections, capsules, buttons, fields, popovers and windows are continuous (CALayer `cornerCurve .continuous`; issue #28: a sidebar selection of radius 8 covers the area of an 8.32 pt circle; the fitted corner covers about 8.3). The fit is to Core Animation's own outline, read offscreen with the screen locked (`tools/appkitref/corner.sh`, `gpu/testdata/appkit-corner-27.2.json`): within 0.3 pt (about 1 % of the radius) for radii to 24 pt, and `TestContinuousCornerIsAppKits` renders the Metal shader and compares it row by row. A superellipse needs no path, a table or a second pass in the fragment shader. Rex's pane corner in the reference screenshot (the top left of the right pane, 104 points of its edge highlight, normal distance) fits a 10 pt circle to 0.27 px and a continuous corner only to 0.56 px, so the Rex theme keeps arcs.

**Limits:** the Direct3D and OpenGL shaders are the same maths as the Metal one but were not run (no Windows or Linux GPU here; CI compiles them with the rest). Radii above 30 pt and capsules (the reach is clamped to half the height) are approximate; Core Animation's curve is not exactly a superellipse (the error grows with the radius). The Rex reference was measured at one corner of one screenshot.

**Also (same lane, #11, #12, #21):** a label is as tall as AppKit's label cell: `TextSpec.Cell` and `StyleFont.Cell` carry the cell height (Large Title, Title 2 and Title 3 are 31, 20.5 and 19 pt; 0 takes `Line`, which every other style's cell equals), and `rexui.Label` is `Cell` tall. A `SizeText` box is its advance plus padding rounded up to a whole pixel (`ui.CeilText`), so `base.LabelSlack` is gone and a label is no longer 0.5 pt wider than AppKit's about half the time; widgets that sized a label by its slack (`rexui.TextArea`'s placeholder) size it to its text. The legacy scroll knob is the slot times the clip view's height over the document's plus the content inset, rounded down to a pixel, no shorter than AppKit's minimum (20 pt regular legacy, 16 small and mini, 26 overlay); `TestKnobLengthIsAppKits` checks it against 96 rows read from real NSScrollViews by `tools/appkitref/scroller.sh -knobs`.

## D83. rexui: Sidebar sets of rows, an overflowed search popover, the title yields, Rex's pane buttons (2026-10-28)

**Decision (issues #15, #16, #20, #22, #23).**
- `SidebarOpts.Multiple` makes a sidebar select sets of rows. `SidebarState.Sel` stays the row last chosen and is always one of the selected rows; the set (`Has`, `Count`, `AppendSelected`, `Select`, `SelectAll`) is a sorted slice of row IDs, empty while `Sel` stands alone, so the usual single selection costs nothing and an app that sets `Sel` itself has that row alone selected. ⌘-click toggles, Shift-click and Shift+Up/Down take a range from the last plain or ⌘-chosen row over the visible rows, and the primary chord with A (or the app's Select All command, `SelectAll`) takes all of them. Each selected row is `SemSelected`, which the accessibility bridge already reports as the list's selected rows (N7). A bitset (`base.Selection`) was rejected: row IDs are the app's `uint32`s, and a hashed ID would cost 512 MB.
- A `ui.FieldCommander` is offered Backspace and Delete wherever the caret is, with or without a selection (it was only at the ends), so a token field deletes its selected token whatever the caret does; pasted text goes through `FieldInsertSeparator` as typed text does.
- An overflowed `Toolbar.Search` chosen in the » menu opens a popover under the » button with the field focused, until it is dismissed.
- The toolbar title is truncated, then hidden below `ToolbarRecipe.TitleMinW` (48 pt), before an item goes into the overflow menu; items keep priority over the title.
- `theme.PaneButton`, `PaneButtonHover` and `PaneButtonChip` are append-only roles; `theme/rex` sets Rex's greys and the 12.75-pt pane and 14-pt tab title styles; `rexui.IconBorderless` uses the roles and lights `IconButtonChip` (8 % hover, 15 % pressed, 6-pt corners) behind the symbol. `UseAppKitControls` restores the bare secondary-label symbol. rexlook drops its role and recipe overrides: all 16 of its offscreen renders are pixel-identical.

**Not measured:** `TitleMinW`, the order of title and items and what NSToolbar does when the item that went frees room for the title, were not measured against AppKit (the screen was locked: tools/appkitscenes at narrow widths is owed); the popover for an overflowed search field is drawn by us (Popover), not NSToolbar's. A pasted "a,b,c" leaves c to be typed on, as typing does; NSTokenField's handling of the last piece was not measured. A run of selected sidebar rows is drawn as separate rounded rows, not one block (AppKit's grouping unmeasured).

## D84. Trash is checked and verified around the move; drops are read off the main thread; panels are a platform piece (2026-10-28)

**Decision.** Three changes that close or narrow issues #1, #13 and #14, none of which changes an API's contract for code that already works.

- **Trash (#1).** On macOS and Windows the system moves a file given by its path, and no call takes a descriptor or handle, so the identity check cannot be made atomic with the move. `shell.Trash` opens the entry itself without following a link, checks that handle against the home folder and the root, gives the system the real path the handle has now, and afterwards asks the handle where its file is. A different file moved is an error; on macOS it is also put back with `renamex_np(RENAME_EXCL)`. The window that remains is between reading the path and the move.
- **Drops (#13).** `performDragOperation:` starts a worker that reads the pasteboard, and waits for it for 250 ms. A slower source no longer holds the main thread; its EvDrop comes later. The worker compares the pasteboard's change count before and after, so a read across an owner change fails rather than delivering another owner's data. This is the one read path on macOS for files, images and text, including a web link, RTF and HTML read as text (`readText`, from p9-dnd-linux-win). File promises have one receiver, `NSFilePromiseReceiver` in `droppromise_darwin.go` (the same one p9-dnd-linux-win describes: a folder of the temporary directory, a timeout of two minutes, at most four in flight, abandoned when the window closes), behind `platform.EnableFilePromises`, off, because AppKit throws if the request is made outside a real drag and no test here can start one from another application.
- **Panels (#14).** Main's panel contract (W2, D69, `platform.Panel`) is kept; the popover's needs are additions to it: `Panel.Parent`, `X`, `Y` (a child panel ordered over its parent at an offset, which may lie past the parent's edge), `SetPanelOrigin`, and `SetPanelMask` (the alpha of a PNG outlines the panel's material and shadow). The material is the panel's own (`Options.Materials` with `AreaPopover`, or `Options.Backdrop`). rexui's Popover does not use panels yet.

**Reasoning:** the first two remove a documented hazard without waiting for an API the OS does not have; the third is the part of the popover that needs the platform and can be built and tested alone.

**Not done:** rexui Popover on a panel (its content is built inside the host window's `ui` tree by `BeginPopover`/`EndPopover`; on a panel it needs its own `app` window, `ui.Context` and surface, and event routing and dismissal across windows); enabling file promises by default; the Windows check has run only in CI. Windows and Linux drag-in is p9-dnd-linux-win's.

## D85. Drag and drop on Windows and Linux; macOS takes links and rich text as text; Linux system icons draw SVG with oksvg and rasterx (2026-10-28)

**Drag and drop.** Windows takes drops through OLE (`IDropTarget`) and Linux through XDND on X11 and `wl_data_device` on Wayland, with the contract of `drag.go`; a drag out is Windows' `DoDragDrop` (modal) and Wayland's manager version 3. On macOS, a web link, RTF and HTML are offered and delivered as DragText (a file's own `public.url` is not text), read on the same budgeted worker as every other drop (see p9-drag-trash-glass, which owns that read path and the single file-promise receiver, off by default behind `EnableFilePromises`). A file-promise drag out stays macOS's (`ErrPromiseUnsupported` elsewhere), and so does receiving promises.

**System icons.** `img`'s freedesktop lookup (`sysicon_xdg.go`) finds an icon's PNG or SVG file, and on Linux an SVG is drawn to the size asked for by `github.com/srwiley/oksvg` (parser) and `github.com/srwiley/rasterx` (scanline rasteriser), pure Go, in `sysicon_svg.go`. In a directory `name.png` is tried before `name.svg`; at the same distance from the size asked a PNG beats an SVG, then the larger directory wins. The theme chain starts with the desktop's `icon-theme` setting (GSettings' `org.gnome.desktop.interface`, which dconf stores), read from the desktop portal's Settings interface over the in-house D-Bus client (D31) with a 400 ms limit, and falls back to `gtk-icon-theme-name` in `settings.ini` when the portal gives nothing.

**Reasoning:** Adwaita and most current themes ship SVG only (the symbolic and the scalable sets), so a PNG-only lookup found nothing on a stock GNOME and fell back to no icon (#17). D2 asks for a solved piece we would not do better ourselves: a rasteriser is that, and writing one was ruled out. Candidates, with the cost of each:
- oksvg + rasterx: pure Go, BSD-3, no cgo, 892 KB and 324 KB of source, +356 KB stripped on linux/amd64 (gallery, with `x/net` and `x/text` that oksvg imports for `html/charset`). It draws the static subset icon themes use (paths, shapes, gradients, transforms, stroke and fill, CSS classes) and skips what it does not know (filters, masks, text, clip paths). A document it cannot parse (for example an 8-digit hex colour) is an error, so that icon is missing, not half drawn. The last upstream commits are from 2022; it is small enough to vendor or replace if it stops working.
- librsvg through `dlopen`: complete SVG, but its C API draws into a Cairo surface, so it needs libcairo and libgobject loaded too, a larger FFI surface to test without a display, and it is absent from minimal images. D2 allows it for Linux system libraries; it stays the fallback if oksvg's subset proves too small for a theme people use.
The theme setting is read from the portal, not from dconf's file: the file is a GVDB database that holds only what the user changed, so it would miss the schema's default and the system databases, and `gsettings` costs a process. The portal serves the `org.gnome.desktop.*` schemas (xdg-desktop-portal-gnome and -gtk). KDE keeps its theme in `kdeglobals`, which falls to `settings.ini` for now.

**Kept:** PNG lookups and their order; the limits on every file read (`maxSVGBytes` 2 MiB); the theme chain's Adwaita and hicolor tail. The dependency is linked into Linux builds only (macOS and Windows measured +0 and +0.5 KB). `x/net` and `x/text` are pinned at their latest releases, not the 2021 version oksvg's `go.mod` names.

## D86. Shaders ship compiled, builds report their provenance, panes have a workspace model and surfaces a profile, terminals share a parse budget and push back, and sessions can outlive their views (2026-10-29)

**Decision.** Five Rex-inspired changes, each opt-in or invisible to code that already works:

- **Precompiled shaders.** gpu's quad and backdrop shaders are linked into one `shaders.metallib`, generated on a macOS CI runner (`tools/metallib`, `.github/workflows/metallib.yml`), committed under `internal/metallib/lib/` with a manifest (file and source SHA-256, compiler, SDK, target `air64-apple-macos14.0`, `-std=metal3.1`), and embedded with `go:embed`. It is committed, not CI-only, because `go get` and `replace` consumers can embed only what is in the tree; CI fails when it is absent or stale. The renderer falls back to compiling the source when the library is absent, corrupt, stale or refused, or with `GNUI_METAL_SOURCE=1` (`gpu.ShaderLoads` says which). Pipeline creation is unchanged and still costs a back-end compile on a new library's first launch, so Prewarm stays (docs/design/precompiled-shaders.md, docs/measurements/metallib-macos.md).
- **Build provenance.** `gonativeui/provenance` and `gnui provenance -json`, schema `gnui.provenance/v1`: framework revision and dirty state (git, a `.gnui-revision` stamp, `-ldflags -X` asserted by a packager, or BuildInfo when gonativeui is the main module), Ghostty's pinned commit and ABI check, the shader library's identity, and Go's. Fields that are not known are omitted. Zap's packager consumes it (docs/design/build-provenance.md).
- **Workspace and surface profiles.** `widget/workspace`: an optional, app-owned, allocation-free layout of up to 16 panes with stable IDs, a split tree, per-pane limits, fixed and yielding sizes, hidden, empty, solo and zoomed panes, keyboard focus navigation, focus restored the same way after a close, hide or empty, and versioned JSON. `theme.Resolved.Surface(role, inactive)` resolves each surface role's material, fill, corners, stroke, elevation and insets once per change of appearance, accessibility settings, backdrop or density (`SetDensity`), with Reduce Transparency and Increase Contrast fallbacks. `base.Splitter` is unchanged; rexlook runs on both, pixel-identical at the default density. Zap's pane inventory sized the API (docs/guide/workspace.md, with its migration).
- **Terminal output pacing.** A window's terminals share one parse budget (`TerminalScheduler`), the focused pane first, and a producer writes into a bounded `TerminalInbox` whose `Write` blocks above its high-water mark, so a pty holds its program back instead of the queue growing. `Feed` keeps its old unbounded, lossless behaviour. No VT byte is ever dropped (docs/design/terminal-output-pacing.md).
- **Terminal sessions.** `term/session`: PTYs owned by an in-process service (the default) or a per-user daemon on a Unix socket (`cmd/gnui-sessiond`, or the app's own executable), with stable IDs, attach, detach, reconnect, kill and shutdown; replay from a byte ring after a reset. termdemo runs on it (docs/design/terminal-sessions.md).

**Reasoning:** Rex Beta 0.1.0 (docs/design/rex-live-reference-2026-10-29.md) ships compiled shaders and a separate PTY-owning server. Those are architecture evidence, not a benchmark. Each change here is justified by our own numbers: a shader cache miss cost 86–119 ms (quad) and 44–47 ms (backdrop) on the Mac mini; 8 busy panes stayed within a 4 ms shared budget, with the focused pane parsed in the frame its bytes arrived. Nothing of Rex's was copied.

**Not done:** the first committed `shaders.metallib` (it comes from the CI run, and its load time is unmeasured until then); a terminal-state snapshot on the server (replay is byte-ring only); persistence across a daemon restart; Tailscale, Lua or any remote transport (not needed); rexui Popover on a native panel (docs/design/popover-on-panel.md); glass capsules (still parked, docs/design/glass-capsules-over-metal.md).

## D88. A performance pass: fewer boxes, linear algorithms, memory that shrinks, wakes only for results (2026-10-29)

**Decision.** Two independent reviews (`/tmp/gnui-review`, not kept) found the warmed frame path already allocation-free and the native call layer at its floor (ffi ≈ 21–25 ns, msgSend ≈ 65 ns, selectors hoisted). The waste was elsewhere, and this pass removes it. No public API used by an app breaks; the visible changes are a `widget` dialog drawn as Rex's sheet and its menus and tooltips drawn by rexui (D40's layering, now without the duplicate panels).
- **Decoration is meshes, not boxes.** `ui.Context.Mesh` and `Quad` draw a caller's cached quads under one box with the box's clip, fade, tint and opacity; Rex's background and pane fills use them, and chevrons and spinners are `gpu.ModeCapsule` segments instead of chains of discs. rexlook's idle frame: 735 → 289 boxes, 91 → 53 µs, pixel-identical.
- **Shadows skip their constant interior** (all three shaders), and a box whose opaque background covers its shadow emits it as bands. rexlook GPU frame 1,171 → 934 µs (medians).
- **Algorithms are linear where they were quadratic:** duplicate and anonymous box keys resume their derivation per base key (5,000 spacers 41.8 → 0.6 ms); animation pruning visits the last live set; range geometry walks cached pointer-free glyph groups (a 4 KiB ligature line 5.0 ms → 3.8 µs); the fallback layouter indexes carets once and stops at `MaxLines` (4.8 KB of Japanese 89.6 → 0.4 ms); grapheme walks carry regional-indicator parity; `LineAt` is a binary search; cursor and tooltip regions flatten through a y-sorted index, merge touching pieces and are collected during `emit` (256 regions 95.7 → 5.5 µs; the second tree walk is gone); tooltip and list-position export use draw order and construction ordinals; image eviction is one LRU pass.
- **Memory follows demand.** Run cache: apps reserve `text.WorkingSet*` (≈ 2.4 MiB, from 18.5) and it grows to the `MaxCached*` limits, which now hold after an eviction too, with one oversized run kept apart; eviction keeps recent access epochs. Colour atlas pages grow 256² → 512² → 1024², an overflow recycles only the oldest page of its kind, and uploads follow per-shelf dirty spans (25× fewer texels). Instance rings, backdrop scratch, the box slab, key table and arena, pooled listings and VList back buffers shrink after sustained low use (60 frames, or 30 s idle), never on a warmed frame. The image cache returns a still image's pixels once they are uploaded (up to 32 MiB less). The previous-frame arena, which nothing read, is gone from `ui`.
- **Wakes carry results.** The fs service debounces on its control goroutine and wakes its window only when a listing is ready (a growing file: ~460 wakes and 32 relists per 2 s → 1 and 1; content changes wait 250 ms quiet, at most 1 s); full result rings park producers; safe points no longer redraw every window; the Markdown highlighter is two shared workers that wake once on completion instead of polling, and a view has `Close`; a held stepper waits for its next repeat.
- **Native calls:** the accessibility bridge expires after 30 s without a query and stops exporting (semantic records stay on by default: scripts, the agent bridge and the shot tools read them; `SetSemanticsActive(false)` is the opt-out); one autorelease pool per loop turn; constant selectors are registered from rodata (`objc.SelZ`: platform init 202 KB / 682 allocs → 23 KB / 168); `internal/cf` uses objc's interned lookups; Metal binds its texture table in one call; texture frees read completion status once; the native editor copies only the edited range; drags cache the pasteboard per sequence; paused video stages its frame once; an animated GIF frame decodes through a GIF-specific LZW decoder into reused indices (480×270 shown at 240×135: 1.43 ms, 269 allocations → 0.25 ms, none; checked against `image/gif` by differential fuzzing).
- **Shaping happens on workers,** as §7 and D9 assumed but nothing did: `text.Prefetcher` shapes on its own shapers and `System.ImportRun` brings the runs into the main cache under its epochs and budgets; Pilot prefetches the rows around the visible ones and submits a changed range after the frame's rows are built. A new 10k listing's first frame does 125 µs of name work with no lead time (120 without workers) and 14 µs once prefetched; a steady scroll 120 → 21 µs.
- **Windows and Linux** batch up to eight textures per draw as Metal does, and `Renderer.Collect` runs their collectors.

**Rejected after measuring:** a 32-byte glyph instance (GPU 935 → 919 µs, but Encode CPU 14.5 → 42.9 µs); a solid-fill shader path (whole frame slower); staged uploads in the frame's command buffer (breaks the uncommitted-frame contract); a cached NSDate for the pump (the 1 ms date is tagged, the cache was slower); int16 glyph bearings (valid bitmaps exceed them); skipping D27's relist on focus (the watcher cannot prove freshness).

**Amends D44 and D80:** a still image's handle is invalidated by GPU eviction or device loss and `Request` decodes it again; only animations keep the frame they show for recovery. **Amends ARCHITECTURE §7 and §9** (run-cache eviction, one frame arena) and refines D43 (the back buffer is released after 30 s idle).

**Not measured:** live-window frame times, AppKit's per-rect cost, process footprint and energy; Windows and Linux at run time (their shaders and batching are compiled and vetted here, CI runs them); real VoiceOver use. Timings are medians on one M4 shared with other jobs.

## D89. Deterministic simulation: hours of use, background and return, on a virtual clock (2026-10-30)

**Decision.** `app.Sim` runs an App's windows headless on the real event translation, pacer, timed wakes, hidden/shelved logic, build and frame arming, driven by one process-wide virtual clock (`core.Now`, `core.AfterFunc`, `core.InstallSimClockForTesting`). Everything that reads time for behaviour goes through it: the pacer and app loop, the accessibility expiry, VList's back-buffer release, the fs service's debounce, pool and sorter expiry. Idle advances jump between deadlines, so a seeded 24-hour run costs seconds. Between decisions the app's own workers (fs, text prefetch, image and task pools, the Markdown highlighter) reach quiescence in a stable order, bounded by real-time watchdogs, and the simulation pins `GOMAXPROCS` to 1 until Close so the runtime's own timers do not show up in the exact allocation counts. A trace hashes every frame's draw list and semantic tree; the same seed on the same host replays to the same hash. Checks run after every step (no panic, a settled layout audit with at most two settling frames while one is owed, a cause for every frame) and at checkpoints (exact warmed-frame allocations, D11; no frames while hidden; retained memory and the D88 capacities back at their floors after an idle; the unchanged-return frame equal to the one before leaving; goroutines back at their baseline). Pilot's model work uses fixed work units under simulation; production keeps its 1 ms budget. Guide: `docs/guide/simulation.md`; suites: `app` (TestSimFourHours), `app/simtests/ui`, `cmd/pilot/pilot` (TestPilotSim*), `fs` (TestSim*), `img`, `gpu`, `media`.

**What it found, each fixed with a regression test:** a code block kept its old height after a scale change while hidden (7 px overflow); a finished box animation never reached Build, leaving a faint focus ring; popovers and menus survived an app deactivation that happened while hidden (the focus-loss edge is now kept until the next build); a right-aligned table header sat 1 px off its column; a folder deleted while Pilot was hidden left its rows on screen after the return (a missing or non-directory relist now recovers to the nearest parent, as D27's focus refresh intends); Pilot's Close kept listing leases; Pilot's row, filter, reconcile and selection buffers kept a huge folder's size (283 → 28 MB of live heap after leaving a 1M-entry select-all); a paused video's first poster came back blank after a renderer rebuild (it is kept until playback supplies a frame).

**Cost in production:** `platform.Now` 11.20 → 11.58 ns (one atomic load), timers reuse their `time.Timer`, no allocations.

**Not covered:** native AppKit delivery (activation, input methods, accessibility object identity, menus), real system sleep and driver resets, real watchers and network, arbitrary concurrent interleavings of worker goroutines (the barrier serializes them), and Windows and Linux at run time. Two isolated runs under default scheduling saw one unattributed 32 B or 112 B allocation on a warmed frame; neither recurred with one processor, and the cause (a runtime timer heap is the likely one) is not proven.

## D90. A seeded simulated user, frame invariants, and assertions behind a build tag (2026-10-30)

**Decision.** D89's simulator gets an input generator and per-frame invariants, in the manner of TigerBeetle's VOPR and TigerStyle and of Turso's deterministic testing of its SQLite rewrite: one u64 seed drives the run, a failure prints the seed and the command that replays it, and the same seed replays to the same trace hash.
- **`app.SimUser`** sends one seeded action per step on the virtual 60 Hz clock: pointer moves, clicks (right, middle, double, triple), drags, wheel notches and trackpad gestures with phases and momentum, keys with modifiers and repeats, typed text in several scripts with combining marks, emoji sequences, controls and invalid UTF-8, press-and-hold replacements, compositions that commit, cancel or lose the window focus, ⌘C/⌘X/⌘V/⌘A/⌘Z with a seeded clipboard, window focus changes, resizes and scales from 1× to 3× (never below `Config.MinWidth`/`MinHeight`). It never sends `EvClose`, ⌘Q or ⌘W.
- **`ui.Context.Verify`** checks a finished frame and allocates only for the error it returns: the tree's parent, child and sibling links; that the keyed box cache holds exactly the boxes built (keys, slots and pool agree); finite rectangles and sizes that are not inside out; every scroll offset inside `[0, content − view]`; a virtual list's first row inside its rows; and each text field built in the frame holding valid UTF-8 within `Max`, with caret and anchor on the start of a character and of a grapheme cluster. `app.SimInvariants` runs it after every step and is one of NewSim's default checks. `app.SimAuditAllowing` is `SimAudit` with an app's documented exceptions.
- **`-tags gnuiassert`** compiles assertions in: `ui.Context.End` panics on a failed `Verify`, and `core` asserts arena spans inside the bytes in use (a span from before a reset no longer resolves silently through the capacity), reservations within a span's 32-bit range, a pool whose live and free slots add up and whose free list never grows, a table that never probes without an empty slot, and a ring with no more claimed than it holds. Without the tag, `core.Assertions` is a false constant and the checks compile away.
- **Suites.** `TestSimUser` (`app/simtests/ui`: the scene fixture, Notes, the gallery, rexlook) and `TestPilotSimUser` (Pilot on synthetic folders) run seed 1 for 300 steps on every CI job. The scene replays twice to the same hash, and each UI target then checks D27's exact allocations on a warmed hover path. The macOS job runs `core`, `ui` and both suites again with `gnuiassert`. `GNUI_SIM_SEED`, `GNUI_SIM_SEEDS`, `GNUI_SIM_STEPS` and `GNUI_SIM_EXPLORE` select seeds, and `tools/simexplore.sh` explores random seeds.

**Why not a focus invariant.** "Focus names a box that exists" does not hold by design: a focus on a key no box has is pending, for a field an opener builds next frame and for a virtual list's row scrolled out of view. The simulator found the one case that is a fault, an overlay orphaning the focus it took, and that case is fixed.

**What it found.**
- *Fixed, each with a regression:*
  - A popup opened while nothing had focus kept the focus on its own, gone, boxes after closing (`TestPopupOpenedWithoutFocusLeavesNone`).
  - rexui's tab close button drew its ✕ 2 pt off the centre of its circle at 2× (rexlook, seed 1).
  - The layout audit read a capsule search field holding one character as an off-centre icon (Pilot, seed 1).
- *Open:*
  - Narrow-width layouts: Pilot's columns at its own minimum size, Notes' add bar, mdview's Copy button ([#44](https://github.com/AdamAugustinsky/go-native-ui/issues/44)).
  - Layouts that take more than two frames to settle: Pilot's ⌘= zoom, the gallery's search field after a 1.5× resize ([#45](https://github.com/AdamAugustinsky/go-native-ui/issues/45)).
- *Allowed, with reasons in the tests:* rexlook's documented icon overflow, the gallery's measured 0.5 pt disclosure nudge at 1×, and Pilot's narrow columns (#44).

**Cost in production:** one pointer store per text field per frame (the buffers Verify reads, cleared in Begin); the assertions are compiled out.

**Not covered:** concurrent worker interleavings (D89's barrier serializes them), native input methods and menus, hosts, and drag and drop from outside the window.

## D91. Simulated time with testing/synctest; fuzz targets for editing, shaping and QR (2026-10-30)

**Decision.** Tests whose code waits on time in pure Go run in `testing/synctest` bubbles, where time is fake and moves only when every goroutine is blocked: a 2 s flush wait or a 250 ms debounce takes no real time, and "nothing else is running" is `synctest.Wait()`, not a sleep. D89's `core` clock is the virtual clock of the whole simulator; a bubble is the clock of one test. The two meet in one seam, `core.UseSynctestForTesting(t)`: `core.Now` reads `time.Now` (a bubble's fake clock) instead of `runtime.nanotime`, which no bubble fakes, and `NewParker` parks on its channel instead of a pipe (Unix) or an event (Windows), because a goroutine in the network poller or a system call is not durably blocked and a bubble's clock would never pass a parked worker. A bubble cannot be detected: Go's linker refuses links to `time.runtimeIsBubbled` and `time.runtimeNano` from outside the standard library, so the switch is explicit. Cost in production: one atomic load in `core.Now` (BenchmarkNow within noise on the shared M4, 16-25 ns either way).

Converted: task (15 tests; Close's 30 ms wait is now checked exactly), app/notify (3; `TestLastDrainGivesUpWhatCannotBeStored` 2.00 → 0.02 s, the package 2.59 → 0.21 s), fs's service tests on the fake lister and watcher (14, debounce included; 2.14 → 0.01 s), app/prefs (5; the debounced save lands 40-45 ms after the first change), img (4), widget/base animation (3), rexui's terminal inbox back-pressure (blocked exactly 1 ms) and core's channel-path Parker tests. app/ws gained bubble tests of the pure-Go peer over `net.Pipe` (Close with a pending read, Close giving up after `closeWait`, a blocked write ended by Close). One production change follows from bubbles' rule that a goroutine blocked on a channel made outside the bubble is not durably blocked: app/notify's retry goroutine makes its wake channel per run instead of once at init.

Not converted, and why: real OS I/O (watchers, mtimes, files, sockets, the native ws clients, AppKit), allocation-exactness tests (the channel Parker allocates), tests that hold a `sync.Mutex` or spin on `core.Mutex` across a wait (neither is durably blocking: a bubble would hang instead of failing), media (its pump goroutine starts in TestMain, outside any bubble) and tests that measure real durations on purpose.

**Fuzzing.** New targets: `FuzzTextFieldEdits` (48 decoded operations through `Context.TextField`, from typing, moves, deletes and chords to paste, clicks, `ReplaceText` and composition; after each, valid UTF-8, caret and anchor on grapheme boundaries, and an exact reference for each edit, composition cancel and the undo/redo history), `FuzzIMECompositionHandoff` (a composition ended by a focus move, a field that is no longer built, or a cancel goes to the field it started in or nowhere), `FuzzShapeRuns` (the host's shaper) and `FuzzEngineShapeRuns` (go-text on Linux; clusters on character starts, finite advances, carets and hits in range), `FuzzFirstStrongRTL` (against a plain P2/P3 scan) and `FuzzQREncode` (every symbol read back by a separate reader written from the standard: payload, smallest version, function patterns, format and version BCH, zero Reed-Solomon syndromes, padding). They found no bug; their seeds are the inputs that caught mistakes in the properties. Seed corpora run in every `go test`; CI's `fuzz` job fuzzes twelve targets for 20 s each on Linux beside the other jobs (about 6 min, inside the Windows jobs' 20).

**Found:** a data race in fs's service since 38db69c4: a relist read the size of its last listing from a slot that may already be released and filling on another worker (`go test -race -run '^TestServiceContendedLockDoesNotAllocate$' ./fs` failed 3 of 3). The size is recorded when the listing is delivered. CI does not run `-race`; it was seen while checking the converted tests with it.

**Quarantine:** every quarantined test was read for a timing flake of ours. None is one (docs/QUARANTINE.md, "Checked on synctest-fuzz").

## D92. Damage from consecutive draw lists: the first step toward partial presents (2026-10-31)

**Decision.** `gpu.DamageTracker` finds the part of a target that changed since the previous frame drawn into it, from the two draw lists, with no change to `ui` or to rendering yet. A frame's pixels are a function of its list, the texels its quads sample, its clear colour, its size and the renderer's epoch: `ui` bakes tint, opacity, clips, fades, shadows and meshes into the quads (`box.col`, `emit`). So a pixel whose ordered sequence of covering quads is unchanged keeps its colour.

- **Matching:** a common subsequence of the two lists (common prefix and suffix, then quads unique in both middles kept in order by a longest increasing subsequence, then equal neighbours of each). A backdrop is matched by its recipe, not its index.
- **Damage:** the union of the unmatched quads' bounds, old and new. The bounds are the vertex stage's geometry (pad, clip ± 0.5, fade end) rounded out. Matched textured quads whose UV rect, plus a texel for filtering, meets a `TextureWrite` since the last frame are damaged too.
- **Backdrops:** a backdrop reads its whole region however little is redrawn around it. So damage that reaches where a backdrop draws or reads takes all of both, as one rectangle with whatever crosses it, until no rectangle crosses one it does not hold whole.
- **Fallbacks:** the damage is merged to `MaxDamageRects` (8) rectangles, least area added first. Over 70% of the target, or on a first frame or a change of size, clear colour or epoch, it is `Full`.

**Why now.** Measured on an M1 MacBook Air at 60 Hz (Zap, a 3360×2040 px window): a frame costs about 2 ms of CPU but shades 3–7× the window (translucent panes, two shadows each, a full-window field or scrim, text). An isolated frame costs about 18 ms of GPU while WindowServer shares the GPU, back-to-back frames queue, and input reaches the screen in a median of 89 ms. A keystroke or a caret blink changes a few hundred pixels.

**Probe for the next step** (a scratch scissor and LoadAction hook on `Renderer.Encode`; a real Zap frame of 542 quads into a private 3360×2040 BGRA8 target; GPUStartTime..GPUEndTime, 30 runs):

| Case | GPU |
|---|---|
| Full frame | 6.1–10.8 ms (min) |
| A 1700×140 composer region under scissor, LoadAction Load | 0.29 ms |
| A 6×44 caret | 0.03 ms (no per-tile floor) |
| Blit of the whole target to another texture | 0.36 ms |

So a partial frame drawn into a retained back buffer and copied to the drawable should cost about 0.8 ms for a keystroke.

**Checked.**
- **Brute force:** on a 64×48 target, each pixel's ordered sequence of covering quads, with a backdrop's output depending on all of its region and written texels counting as changed, must be equal outside the damage. It is checked over 12,000 random frames of random edits (insertions, removals, moves, recolours, nudges, duplicates, recipe changes and texture writes), and so must the backdrop rule.
- **Fuzzing:** `FuzzDamage` runs the same check; 330k executions in 90 s found nothing, and it joins CI's fuzz job.
- **Bounds:** `quadBounds` is tested case by case against `vs_main`.
- **Cost:** 10,000 quads with one change diff in about 0.17 ms, with no allocations once the buffers have grown.

**Partial frames on Metal.** `Renderer.EncodeDamaged` draws a frame into a retained back buffer (`NewBackBuffer`: private BGRA8, render target and shader read) and copies it to the drawable. A `Full` damage is the old whole-frame `Encode`. Otherwise:
- **Clear:** each rectangle is set to the clear colour by blits from a 256×256 tile cleared by a LoadAction Clear pass, so its bytes are exactly a cleared target's.
- **Draw:** the list is encoded once per rectangle with LoadAction Load and the rectangle as scissor. Every pass binds the same texture slots, since the GPU reads the one instance copy after encoding: a backdrop outside the scissor still splits the pass.
- **Texture writes:** `NewTexture`, `NewYUVTexture`, `FreeTexture`, `Upload`, `Stage`, `StageYUV` (a call's video frames) and new pixel-buffer imports note what they wrote in a fixed log of 1024 entries. `TextureWrites(since)` returns those since a serial, or `complete == false` when the log has dropped some, and the caller then resets its tracker. The Linux and Windows backends report `false` always, so they keep drawing whole frames.
- **Checked:** `TestEveryTextureWriteIsLogged` calls each of them and finds it in the log. `TestPartialFramesMatchWholeFrames` draws each frame both ways on the GPU (300 random lists of 6 frames, 4 clear colours including a translucent one, real textures and staged writes between frames) and compares every byte; runs of 1,500 and 2,200 lists also matched. `TestPartialFramesOfAWindow` does the same on a 1280×800 window with a pane, its shadow, 400 glyphs and a backdrop band: a caret, a glyph, a quad under the band and an unchanged frame.

**In the frame loop (macOS).** `drawFrame` encodes through `App.encodeFrame` (`app/damage_darwin.go`). Each window keeps a tracker and a back buffer of its own, made at the drawable's size, and the renderer's texture-write serial.
- **A new back buffer** comes with a new size or a new renderer epoch (a lost device), and its first frame is whole. The window's close releases it.
- **Whole frames straight to the drawable:** in a live resize (one frame at each size; a back buffer per step would cost a whole frame and a copy for nothing), for a drawable of another size than the surface's (taken just before a resize; the copy needs equal sizes), and with `GNUI_DAMAGE=0`.
- **No present:** a frame with no damage ends with `Surface.SkipFrame`, which releases the drawable and the command buffer unpresented, so the layer keeps the previous frame. Not the first frame, a live resize's, one that moves the native shell's views or one whose present is traced.
- **Debug:** `GNUI_DAMAGE_CHECK=1` compares each partial frame's back buffer, once drawn, with the frame drawn whole (`Renderer.CheckBackBuffer`). A difference goes to stderr and heals, since the next frame is drawn whole.
- **Cost:** a back buffer is 4 bytes a pixel per window (27 MB at 3360×2040) for as long as the window is open; an idle trim gives back drawables, not it.
- **Checked:** `TestPartialFramesInAWindow` runs a real window of widgets through the loop with the check on: 211 frames, 210 partial, 36 not presented, none different. The check itself was tested by halving a damage rectangle, which it reported from the sixth frame on. `TestIdleWindowGivesBackDrawables` now expects the last presented frame's drawable on screen, not the last one built.

**Not done:** the Linux and Windows backends (whole frames there, as before).

**Amended (2026-12-21): no blits, and a back buffer that rests.** Measured on an M4 with macOS 27.3 (`phys_footprint`).
- **The driver charges a process for each kind of GPU work it does**, while it did some in the last 1.1 s or so, whatever the size: 56 MB for render passes, and 42.5 MB more from the first blit encoder on. The clear, the copy to the drawable and `Stage`'s uploads are therefore render passes (`gpu/copy_darwin.go`): the backdrop's `bd_down` at a scale of 1, which writes back the bytes it reads. The clear is the first draw of the damage pass, from a 1×1 tile. `TestStageWritesExactTexels` covers the uploads.
- **The back buffer is volatile (purgeable) while nothing reads it:** from the idle trim on, and from the eighth frame of a run that goes straight to the drawable. It keeps its contents unless the system takes the memory, and then the next frame is whole.
- **A hidden window is trimmed too** (drawables and back buffer), 5 s after its last frame, and draws at most ten times a second when no frame source paces it.
- **The diff** compares bytes in blocks, and swaps the list with the tracker (`Diff`, `Keep`) where it copied it.

## D93. Opaque covers: what a pane's opaque fill hides is not shaded (2026-10-31)

**Decision.** A box can declare that its subtree paints its rect opaque before anything reads what is under it (`ui.Context.NextCover`). `End` records each cover in the draw list (`gpu.Cover`: the rect less its corners' reach and a pixel of edge, on whole pixels, and the index its quads begin at), then `gpu.CullCovered` rewrites the list:
- **Dropped:** a quad drawn before a cover whose geometry (as `vs_main` builds it: fringe, shadow tail, clip, fade end) lies wholly under covers.
- **Cut:** a quad partly under them becomes the same quad clipped to the pieces outside them (at most 8, else it stays whole). An integer clip edge has a coverage of exactly 0 or 1, so every pixel that shows is computed as before.
- **Backdrops:** a cover whose quads begin after a backdrop hides nothing drawn before that backdrop, which reads it.
- **Rex:** a pane declares a cover when its fill is opaque: focused, or the mesh over the field (no backdrop). Not when it is tiny, drawn at an opacity under 1 or in a fade (ui checks the last two).

**Why.** The occlusion prototype (2026-10-30) inferred covers from single opaque quads and cut each hidden quad once. A pane's fill is a mesh of many cells, so the field, a window-wide tint and the pane shadows under it were cut around one cell at most, and the prototype saved little. A pane knows it is opaque; one cover per pane hides all of that.

**Measured** (Zap's demo with Transparency off, a 3360×2040 px window, M1 MacBook Air):

| | Before | With covers |
|---|---|---|
| Area shaded, chat (2 panes) | 4.24 windows | 1.67 windows |
| Area shaded, split (3 panes) | 4.32 windows | 2.15 windows |
| Soft shadow shading, chat | 1.86 windows | 0.15 windows |
| Whole frame on the GPU, median (2 alternating runs, GPU shared) | 44–80 ms | 9–14 ms |

**Checked.**
- **GPU equality:** `TestCoveredQuadsCutMatchTheWholeList` renders random lists (shapes with radii, borders, shadows, capsules, textured quads, whole and fractional clips, fades, backdrops, quads hugging a cover's edges; covers over solid and rounded panes) before and after the cut, and every byte must match: 1,500 lists by default, 16,500 in longer runs (`GNUI_COVER_LISTS`). Shrinking the bounds by the fringe's pixel makes it fail.
- **The contract on Rex:** `TestOpaquePanesCoverWhatIsUnderThem` draws, for each cover of the chrome scene, the quads from its start alone over a clear target and requires an alpha of 255 on every pixel of it (scale 1 and 2, light and dark, with and without a backdrop, three focus states).
- **Cases:** `TestCullCoveredCases` (a fringe or a shadow's tail past a cover is kept, a cover after a backdrop or before the quad hides nothing, two panes over a field cut it into five pieces), `TestCoverCutsWhatIsUnderIt` (ui, at opacity 1 and 0.5), `TestCullCoveredAllocatesNothing`.

**Not done:** covers for other opaque surfaces (sheets, popovers, the composer); the list's covers are dropped for a frame whose glyphs were dropped (`dropStaleGlyphs` moves the quads).

## D94. The hosted browser runs the app's scripts and captures itself (2026-11-02)

**Decision.** `app/webview` gains `View.Eval(script)` and `View.Capture()`, both asynchronous: the answer is an `EvalEnded` or `CaptureEnded` event whose `Event.Request` names the call, and `View.Result` takes it once (`Result.JSON`, `Result.PNG`, `Result.Err`). The script runs in the page's main frame and the page's own world, as the body of an async function, awaited; its value comes back as `JSON.stringify` writes it (undefined and unserialisable values are `null`). A script that throws, or awaits a rejected promise, ends with `ErrScript` and the page's message. Capture is what the view shows, at the display's scale.

**Why.** a3-app lets its agents use the Navegador pane, the browser the user is looking at, to check the pages they build: open a URL, read the page, click, type, take a screenshot. That needs the app to run its own script in the page and to see the result. D64 allowed hosting the OS browser only as content, with no script execution; this amends it for the app's scripts. What stays excluded: no script injected into every page, no message channel from page to app (a page still cannot call the app), and no UI of the framework's built in HTML (D2).

**How.** macOS: `callAsyncJavaScript:arguments:inFrame:inContentWorld:completionHandler:` in `WKContentWorld.pageWorld` (WebKit awaits the promise; the exception text is `WKJavaScriptExceptionMessage`), and `takeSnapshotWithConfiguration:completionHandler:` with the NSImage encoded as PNG through NSBitmapImageRep. The completion handlers are per-request blocks (`objc.BlockKind`); a view's running calls are cancelled when it closes. Windows: the DevTools protocol through `ICoreWebView2::CallDevToolsProtocolMethod` (slot 36, which needs no DevTools window): `Runtime.evaluate` with `awaitPromise` and `returnByValue`, and `Page.captureScreenshot` as PNG. The handlers are the package's COM handler kind, with the call's ID in the object's word. Linux has no hosted view (D64).

**Cost.** Nothing until an app calls them; a call is one block or one COM object and its result is kept until taken or until the view closes. Tested by `TestEvalAndCapture` on both OSes.

## D95. The apps' design tokens and shared pieces move into the framework (2026-11-02)

**Decision.** What Zap and A3 each built for themselves, and copied from each other, is the framework's, so the apps stop rebuilding it and cannot drift apart:
- **Tokens** (`theme/grid.go`, `theme/motion.go`): the 4-point spacing grid (`GridUnit`, `GridMicro`, `Space1`…`Space8`, `MinGap`, `OnGrid`), `WindowRadius` and `Theme.SetPaneGrid` (inset, gutter and concentric pane corners), three icon sizes with their hit boxes (`SmallIconPt`, `ToolIconPt`, `LargeIconPt`, `HitSmall`, `HitTool`, `HitLarge`, `SmallIconWeight`) and `MetaPt`. Five named durations (`Durations`, `Theme.SetDurations`, which also sets the component rates), `Resolved.Enter`/`Exit`/`Toward`/`Fade`/`Dur` (an exit takes `ExitScale` of its entrance; Reduce Motion stills travel and keeps a short crossfade) and `theme.Glide` (a pane or a sidebar that comes and goes). `theme.RateFor` is `rexui.RateFor`, which stays.
- **Grid lint** (`widgettest.LintSpacingGrid`): the apps' test, reusable. A literal multiplied by the display scale (`theme.Snap(5*sc)`, `9*k.Scale()`) is now a length in points and is checked; the apps' copies skipped it as a "factor".
- **Recolouring** (`rex.FieldColors.DarkCast`, `rexui.TintTabs`, `rexui.BeginWindow`/`EndWindow`, `rexui.HasMaterial`): the dark cast on every opaque grey, the tab bar's 13 fields from a few colours, and the field (with a cover of its colour over the system's material) under a window's content.
- **Pane card** (`rexui.BeginPaneCard`, `PaneFocus`, `BeginPaneHeader`, `PaneTitle`, `PaneAction`): a pane on the theme's surface, its focus at the theme's dimming rate (both apps hard-coded 14), placed by a `workspace.Layout` or in the flow with `PaneFocus` (a press anywhere in a card focuses it; A3 tested the pointer itself), and a content sweep for a gliding card.
- **Key hints** (`rexui.KeyText`, `Kbd`, `WithShortcut`, `ShortcutRow`, `ShortcutRowsOf`, `ShortcutsSheet`): a shortcut written once as macOS writes it, shown as the platform writes it (A3's replacer missed ⌥; Zap always showed ⌘), and the shortcuts sheet from the menu model.
- **Formatting** (package `format`): time ago, plurals, compact and grouped numbers, short paths, schedules (Hermes' and cron's) and short dates, in English and pt-BR, set with the components' words (`rexui.Strings.Format`).
- **Words** (`rexui.Strings`): Cancel, Close, Save, Rename, Open, Try Again, More Options, Show in Finder/Explorer (`RevealLabel`), Loading…, Copied, Keyboard Shortcuts, in pt-BR too.
- **Toasts** (`rexui.BeginToastStack`, `ToastStack.Toast`, `CopiedPill`): a stack in a corner with an inset, progress, actions, an icon action (`StackToastOpts.ActionIcon`, Zap's "Copy this message" on an error, as `Banner`'s) and a time (`Toast`'s clock, held under the pointer), and the copy confirmation.
- **Avatars** (`AvatarOpts.Square`, `Initials`, `InitialsColor`, `Badge`; `rexui.BadgeDot`): a project's tile and the ringed badge dot.
- **Dimmed backdrop** (`DialogOpts.Dim`, `DimCancels`; `rexui.DimBackdrop`): the window dimmed behind a sheet or a floating panel.

**Why.** Adam, 2026-11-02: generic UI belongs in go-native-ui; the apps' copies had already drifted (A3's micro duration 0.15 against Zap's 0.1, its ⌥ missing on Windows, Zap's ⌘ on every OS, two grid lints 25 lines apart with the same hole).

**Not done.** The favicon normaliser (A3's `favicon` package) stays in the app: it is an HTML/ICO fetcher, not an image codec. Zap and HyperPedia move onto these in a later lane. `WindowOpts.Radius` (2026-11-03, HyperPedia's lane) is the rounded variant a borderless panel needs: the field in rounded corners through `theme.RoundedChrome` (Rex lays it as a surface's mesh, in the field's colours) edged by a hairline, or the scrim and `Cover` rounded over the material; a radius of half the height is a capsule, one cell rounding both ends (`TestBeginWindowRounded`). In the same lane `IconButtonOpts.Round` makes a bordered icon button the circle the guide asks for (it was the icon plus the size's padding, wider than high; `TestIconButtonRound`), and `rexui.KeyHints` is the palette footer's row of key chips for a panel that works as a palette.

**Tested.** `format` (each text in both languages), `TestKeyTextPerPlatform`, `TestSpacingGridOffenders` (the scaled-literal hole), `TestToastStackStacksInItsCorner`, `TestPaneFocusFollowsPresses`, `TestDarkCastTintsOpaqueGreys`.

## D96. Lucide is the icon set on every OS; system symbols are an opt-in (2026-11-02)

**Decision (Adam, 2026-11-02: "our icons are quite bad. Let's take a look at the web icons that are usually used in apps like T3 Code and use those instead").** Package `icon` draws Lucide (https://lucide.dev, ISC) by default, the set T3 Code uses (`lucide-react`, read from its `app.asar`). `icon.Lucide("search")` names one; every standard icon, rexui's sidebar places, list disclosures and sort indicators are Lucide, so an app looks the same on macOS, Windows and Linux. SF Symbols (macOS) and Segoe (Windows) stay an explicit choice: `icon.UseSystemSymbols()` for the standard set, `Spec.Symbol`/`Spec.Segoe` for an app's own, `rexui.ToolbarSymbol`, `SidebarTileSymbol`, `ListGlyphSystemSpecs`. This supersedes D2's "icons are system symbols or our own" for icons; fonts stay the system's. Drawn menus (`rexui.ContextMenu` off macOS and the new `rexui.DropdownMenu`, a button's menu drawn on every OS) show an item's Lucide icon (`ui.MenuItem.Icon`) and section headers (`ui.MenuItem.Header`), and leave out the mark column in a menu of icons without check marks, as T3 Code's do.

**Why.** The system symbols differ by OS (Segoe has no glyph for ten of a3-app's symbols, Zap has none at all on Windows, Linux drew font glyphs), every app kept its own SF→Segoe map, and T3 Code, whose look the apps follow, draws Lucide.

**How.** `tools/lucide` downloads `lucide-static` from npm (checked against the registry's sha512), compiles each icon's SVG elements (paths, lines, polylines, circles, rects; arcs to cubics) to outlines in 1/64 of the 24-unit grid, and writes `third_party/lucide/icons.bin` (DEFLATE), `LICENSE`, `VERSION` (version 1.66.0, tag commit a630cec7) and `names.txt`, 2,015 icons and 277 aliases. The set is inflated at the first icon and kept. An icon is stroked and filled by rasterx (already a dependency, D85) into the R8 coverage atlas the SF Symbols used, at a whole number of pixels on a side (a 16 pt icon is 16 × 16 px at 1x, 32 × 32 at 2x), placed on whole pixels and tinted by the text colour; it is rasterised at its first use and again at a new scale, never per frame, on the main thread, with no allocation once the raster's buffers have grown. Lucide's stroke of 2 units is the regular weight; `Spec.Weight` (as NSFontWeight) thickens or thins it, `2 + 1.25 × weight` within 1–3, and `Spec.In(style, scale)` gives a side in proportion to the style (16 pt for 13-pt body text, as T3's 14 px text takes `size-4`) and the style's weight. `Spec.Fill` (`Filled()`) fills the shapes as well, T3's `fill-current` (a favourite's star, a stop square). A name the set lacks falls back to the spec's SF Symbol, Segoe glyph or fallback rune and is reported once on stderr.

**Size: the full set.** The CI gate is 10 MiB per stripped binary. Measured against main's CI sizes (Go 1.27): the full set costs +218 KB on darwin/arm64 (gallery and notes) and +228–255 KB on windows. On linux/amd64 the gallery was 10,436,871 bytes, 49 KB under the gate, and the raster code alone (+131 KB with no icons; `x/image/vector` without rasterx still +65 KB) went over it, so a curated set would not have fitted either. What fits is dropping oksvg's `x/net/html/charset` import, whose x/text encoding tables the linker kept in every Linux program that imports `img` (−242 KB): oksvg is now a patched copy in `third_party/oksvg` (BSD-3, `nocharset.patch`), and an SVG icon in an encoding other than UTF-8 is an error, so that icon is missing (the icon themes ship UTF-8). With the full set the linux/amd64 gallery is 10,424,583 bytes and notes 9,343,239; linux/arm64 gallery 9,568,519. A curated set (`go run ./tools/lucide -only names.txt`) stays possible for an app that needs the bytes, but apps name icons freely, as T3 Code does.

**Alternatives.** A curated set of the icons in use (does not fit the gate on its own, and every new name would need a refresh); keeping the system symbols with a better Segoe map (no parity across OSes, and Linux has neither); hinting the outlines to the pixel grid (tried: at 1x the 1.33 px stroke becomes 1 px and thin, curves like the gear's distort, and at 2x the 2.67 px stroke becomes 3 px, heavier than T3 Code; a browser draws Lucide unhinted, so the coverage here is what T3 Code shows); our own stroker on `x/image/vector` (D85 ruled out writing a rasteriser).

**Cost.** The icon look of every app and of every golden with an icon changes; the AppKit comparisons of controls (`TestRecipesMatchAppKit`) do not measure icons. Tests: every name in the set decodes and draws; every standard icon is Lucide; sides are whole pixels at 1x, 1.5x and 2x; drawn at 1x and 2x a pixel equals its texel (no resampling); 200 icons at 64 px grow the atlas without overlap; first use allocates nothing; menus draw icons and headers (`TestDropdownMenu`, `TestDropdownMenuLook`).

## D97. One keyboard navigation and one set of row states for every list (2026-11-02)

**Decision.** List navigation is a framework primitive, `base.ListNav`, and rows of any list share theme roles:
- **`base.ListNav`** moves one selection through rows of any height and content that the app builds in a scroll view. With the list focused: Up and Down, Page Up and Page Down by the rows' real positions (the farthest row that still shows with the selected one at the view's edge), Home and End, Enter (and Space outside a type-to-find query), Escape, and type-to-find that ignores case and accents. From a text field over the list, through the field-command hook (`ui.Context.NextFieldCommander(&nav, "")`): Up, Down, Page Up, Page Down and Enter, which arrive as edit actions on macOS and as keys elsewhere, while the field keeps its caret, Home, End, Escape and Tab. Rows a predicate rejects, or that were built with `Skip` (a section's header), are passed. A row the keys select is brought into view below what covers the view's top (`ui.Context.SetObscured`, read back with the new `Obscured`), and the pointer selects a row only in a frame where it moved, never because the rows scrolled under it.
- **Shared steps.** `base.NavStep` (the move for a key, with or without wrapping and rows that cannot be selected), `base.TakeNavKey` (one move per frame, with or without Shift) and `base.TypeAhead` are what `BeginList`, `CompletionState` (which gains Page Up and Page Down) and `rexui.Sidebar` use now, in place of four copies.
- **Row roles** (theme, appended): `RowHover` and `RowPressed` (the label's colour at 5 % and 9 %), `RowSelected` (the accent at 14 % light and 24 % dark, following an accent the app or the system sets unless the theme owns it), `RowSelectedInactive`, and `RowSelectedRing` (a hairline round the selection; none by default). Hover fades at the theme's `Motion.Hot`.
- **rexui.** `BeginListRow` is a row with those states, the list-item role and its selected state, and the focus ring on the selected row while its list has the keyboard. `BeginNavList` puts such rows in a scroll view over a `ListNav`, and gives assistive technologies each row's place among the rows that can be selected (headers not counted; `ListNav.CanSelect`). `BeginPalette` is a command palette on it: a search field in a raised panel over a dimmed window, sectioned results, a message when nothing matches and footer key hints in key chips (`Kbd`, D95). `Match` compares ignoring case and accents (`base.FoldContains`, `FoldWordPrefix`, `FoldHasPrefix`: Latin-1 and Latin Extended-A by a table, combining marks skipped, no allocation). `rexui.Sidebar` gains the app's own rows (`SidebarOpts.Row`, with `SidebarItem.Height`), a context menu per row (`SidebarOpts.Menu`, through `ContextMenu`), rename in place (`SidebarState.Rename`), Page Up/Down, Home/End, Enter (`Activated`), type-to-find, and a search field that steers it (`SidebarState.Steer`); nested rows were already there (`Level`, `Open`). `ListOpts.Hover` and `OutlineOpts.Hover` add `RowHover` to AppKit's lists, off by default.

**Why.** Every app rebuilt this. A3 had arrow keys in ⌘K that its search field swallowed (Up and Down arrive at a focused field as edit actions on macOS, and it never registered a commander), a highlight that went out of view and that the pointer took back when the list scrolled under it, a thread list without arrows, two pickers with copied key handling and no Page or Home keys, and thirteen hand-painted row fills; Zap's Spotlight has the same bug, and HyperPedia's palette was the one that worked. `BeginList` had every key but needs rows of one height; `CompletionState` had the field hook but is tied to its popup; `rexui.Sidebar` rows took only a symbol and a title.

**Not changed.** `BeginList`, `CompletionList` and `Sidebar` keep their keys and looks (AppKit's lists still have no hover unless asked). `golang.org/x/text`'s normalisation would fold more scripts than the table, but allocates a buffer per call, and a filter folds each row as the query changes.

**Checked.** `rexui/navlist_test.go` drives keys through the widget rig: Down and Up from a focused search field as keys and as macOS edit actions, past headers (which a row's position for assistive technologies does not count), with the field's text unchanged and Enter activating; Page Down and Page Up on rows of 20, 36 and 52 pt (the row reached ends within the view's height of the one left, the next would not, and it is in view); the selection kept below a 120 px title band; type-to-find with accents; a pointer standing still over rows the keys scroll. `sidebar_keys_test.go` covers the sidebar's new keys, a steering field, the app's rows, rename and the context menu; `palette_test.go` the palette's keys and its look (`testdata/palette-{light,dark}.png`). Mutating the field hook, scroll-into-view, the pointer check or the sidebar's queue fails them.

**Size.** The navigation and the sidebar's new rows, menu and rename add about 20 KB to the stripped linux/amd64 gallery, which put it 4.4 KB over the 10 MiB budget. The budget stays. Instead `rexui.Strings` and `theme.Resolved` became non-comparable (a leading `_ [0]func()`): nothing compared them, but their generated `==` (8.7 KB and 4.6 KB) was linked into every app. With Lucide (D96) merged, the gallery is 10,469,639 bytes in a local go 1.27.2 build, 4 KB above main and 16 KB under the budget.

## D98. One floating surface, Rex overlay scroll bars, tags that give way, and native context menus kept (2026-11-03)

**Decision.**
- **Floating surface.** Popovers, the pickers built in them, the drawn menus (`DropdownMenu`, `ContextMenu` off macOS), the completion popup, the palette and dialogs share `rexui.OverlayLook`: T3 Code's popup, read from its app.asar on 2026-11-03 (Base UI popups with `dropdown-glass`): a 10 pt radius (`rounded-lg`, `--radius` 0.625 rem), a 1 pt edge of the label colour at 10 % (`border` of `--contrast-foreground` at 10 %), T3's long shadow `0 16px 40px -18px` black at 55 % (80 % in dark) as σ 20 with a spread of −18, and a 1/2 pt contact shadow that keeps the edge read over a fill of its own colour. It is drawn opaque (the window's own layer holds the content; D52), so T3's 80 % glass and 12 px blur are not copied. `ui.Shadow` and `theme.ShadowLayer` gain `Spread` (CSS box-shadow's), which the renderer applies to the shadow's rectangle and radii. `NextOverlaySurface` sets the edge, radius and shadows on a box.
- **Entrance.** `OverlayEnter` fades a surface in from its anchor's side over 150 ms (T3's default transition) from the frame it is first built, rising 4 pt toward its place: T3 scales from 98 %, and the renderer has no subtree transform, so the scale's movement becomes a rise. The system's Reduce Motion keeps the fade and drops the rise (`Resolved.Fade`), and the kit's `ReduceMotion` (still renders, tests) puts it at rest at once. There is no exit animation: the app stops building an overlay when it closes, so it goes at once (T3's exit is the same 150 ms fade reversed).
- **Popovers.** Without `PopoverOpts.Arrow` a popover is that surface, 6 pt from its anchor; `Arrow` keeps NSPopover's arrow, 20 pt radius and shaded fill, now with the shadow too.
- **Dialogs.** A dialog's sheet takes the surface's edge and shadows with the sheet radius, and the window behind is covered by `DialogLook.Scrim` by default: T3's `dialog-backdrop`, the window's background at 60 % (64 % in dark) over a 4 px blur (the background at that opacity under Reduce Transparency or where there is no blur). `DialogOpts.Dim` > 0 is still black at that opacity, and < 0 leaves the window bare as behind a macOS sheet.
- **Overlay scroll bars in Rex.** `theme.Theme.OverlayScrollers` gives a theme's scroll views overlay bars whatever the system's scroller style, and Rex sets it: with a mouse attached and "Show scroll bars: Automatic", macOS reports the legacy style and every Rex list drew an always-visible knob in a slot (A3's sidebar). Overlay bars take no room, show while the view scrolls and while the pointer is on the view (Base UI's scroll area: `data-hovering`, `data-scrolling`), and fade 0.9 s after both stop. `ScrollState.Legacy` keeps the system's legacy bars for a view that wants them; AppKit-faithful views (the `widget` package's tests, the macOS theme) still follow the system.
- **Tags and titles that give way.** `ui.Context.NextShrinkFirst` makes a box give way before its siblings when a row is too small (as a much larger CSS flex-shrink), to its `NextMinSize`. `BadgeTag` uses it: it shrinks to `BadgeRecipe.TagMin` (36 pt) and ends its text in "…", with `BadgeOpts.Fill` and `MaxPt`. `LabelOpts.Truncate` lets a title shrink after it and end in "…". A row's time and counts, of strictness 1, keep their width.
- **Context menus stay native on macOS.** T3 Code's right-click menus are native (Electron `Menu.buildFromTemplate(...).popup`, an NSMenu): text items, check marks, submenus, and an icon only on destructive items. So `ContextMenu` keeps NSMenu on macOS and draws elsewhere; `TidyMenu`, applied to every `ContextMenu`, `OnContextMenu` and `DropdownMenu`, takes T3's builder rules: no separator first, last or doubled, and one before the first destructive item unless a group already starts there. Native items keep their SF Symbol (`MenuItem.Symbol`), as macOS 26's own menus show them.

**Why.** Adam, 2026-11-03: A3's model picker drew flat (no shadow, a 2.5 % ring, the content behind bleeding through), popovers were not animated at all, the drawn menu had one 4/12 shadow; the sidebar's legacy knob was always shown; bot titles ran past the sidebar's edge because nothing in the row could shrink (text is strictness 1 and the tag a fixed width); Zap's message menu was a popover of plain buttons.

**Alternatives.** A subtree scale transform for the entrance (the draw list could scale an overlay's quads, but glyphs and clips would need it too; the rise reads the same at 150 ms). Drawn menus on macOS with the new surface (T3 does not draw its context menus; NSMenu keeps the system's keyboard, VoiceOver and screen-edge behaviour). A shrink order in place of a flag (one flag covers the title-and-tag row). Following the system's scroller style in Rex (what A3 and Zap showed).

**Cost.** Every golden with a popover, menu, dialog, palette or scroll bar changes. The stripped linux/amd64 gallery is 10,481,927 bytes (+12 KB, 3.8 KB under the 10 MiB budget), windows/amd64 +14 KB.

**Checked.** `TestTitleTagYieldsInOrder` (the tag shrinks first, the title next, the time never), `TestThemeOverlayBars` (overlay bars under the legacy style, shown on hover and faded after, `Legacy` kept), `TestTidyMenu`, and the menu, dropdown, palette and sheet goldens in light and dark.

## D99. A3 Lab's web look: flat regions, the web app's tokens, web selects (2026-11-03)

**Decision.** The A3 web app is the reference for A3 Lab's native apps' look; the framework carries what it takes to draw it:
- **`theme/a3lab`** holds the web app's stylesheet tokens (a3-app `ui/src/styles.css`: paper, ink, rust and carbon; per mode the main column, sidebar, card and code colours, the text's and lines' opacities over the ink, rust's text, wash and outline). `Apply` puts them into a theme as owned roles: the field is the sidebar's paper, panes the main column, raised surfaces the cards' white; labels the ink at 100/72/52/36 %; lines, row states and the sidebar's selection the ink's wash; rust the accent and focus ring, rust's text the links.
- **`rexui.PaneCardOpts.Flat`** (`FlatPane`) draws a pane card as a web app's region: a fill from edge to edge, square, no shadow, glass, rim or focus dimming, and a hairline on chosen sides. The card still clips, takes the focus presses and names its group. With `SetPaneGrid(0, 0)` the regions meet edge to edge. `FlatPane.Drag` makes a flat card's top move the window (Electron's `-webkit-app-region: drag`), and `ToolbarOpts.Width` ends the titlebar band at a width (the corner over the sidebar): the band is floating and takes hits over whatever it covers, so a band over the main column took its header's clicks.
- **Selects as web toolbar pills.** `SelectLook.Down` draws one chevron pointing down; `SelectLook.FitWidth` makes a borderless pop-up button as wide as its lead symbol (`SelectOpts.Lead`), value and chevron, with the size's radius and the row hover under the pointer; `SelectLook.Text` colours it.
- **Smaller pieces.** `BubbleRecipe.Rim` outlines an outgoing bubble (a white card on a grey column). A drawn Expanded composer keeps the hosted editor's least height (`ExpandedMinH`) under its one line, so offscreen renders match the window. A theme that owns `SidebarSel` keeps it whatever the accent (it followed the accent always).

**Why.** On 2026-11-03 Adam said the A3 webapp looks "MILES better" than the native app. Side-by-side captures on the same demo agent showed the gap was the Rex chrome (floating cards with an inset, a titlebar band, T3's blue and zinc), not missing features: the web app is a flat sidebar on paper with a hairline, a lighter main column, white cards and one rust accent. Zap and HyperPedia are A3 Lab apps and take the same tokens with one call.

**Not changed.** Rex stays the default theme and its pane cards the default; nothing changes for an app that does not opt in. The shared popover, menu and dialog surface is D98's (overlay-polish), not this.

**Size.** On top of D98 this put the stripped linux/amd64 gallery 4,359 bytes over the 10 MiB budget. The budget stays. The pool's `ui.box` parts (`boxFrame`, `style`, `boxAttrs`) became non-comparable, as D97 did for `Strings` and `Resolved`: nothing compares boxes, and their generated `==` was about 7 KB in every app. `core.PointerFree` now counts an array of no elements as pointer-free. The gallery is 10,481,927 bytes again (3.8 KB under).

**Checked.** `theme/a3lab/a3lab_test.go` resolves a Rex theme with `Apply` in both modes and checks the accent, field, panes, cards, links, row and sidebar selections; with the `SidebarSel` ownership fix reverted it fails. The rest is drawn: a3-app's web-parity captures (`docs/evidence/web-parity`) compare each main screen with the web app's.

## D100. A stall watch that writes what a freeze looked like (2026-11-04)

**Decision.** `AppConfig.Stall` (`StallWatch`) reports the loop's stalls to files, so a freeze a person saw can be read afterwards:
- **Phase.** The loop marks each phase of a turn (pump with its timeout, events, begin, build, encode, present, loop, app) with two atomic stores. A watchdog goroutine, four reads a second, reports a phase that has lasted `After` (2 s) while no frame was presented. A pump counts only past its own timeout, and a menu's or dialog's own loop is not watched. A frame drawn from a nested loop gives the outer phase back from its end, so a live resize or a held menu that draws is not a stall.
- **Frames.** Each turn, a window the pacer takes for shown that has owed a repaint for `After` without drawing is reported with its state line (`StateLine`: the pacer, the frame source, the link's ticks and restarts), unless the window server says it is covered. That covers the display-link stall of `docs/research/displaylink-stall.md`, whose only trace was a `println` to a standard error that a bundled app does not have.
- **Report.** `stall-<time>.log` in `Dir` (`paths.Logs` of the app's ID): kind, phase, how long, the state line, every goroutine's stack. On macOS `/usr/bin/sample` adds 2 s of native stacks beside it (`-sample.txt`), at most once a minute. When the stall ends, its length is appended. The newest `Keep` (10) stay. `Report` tells the app (a log line).

**Why.** A3 0.6.22 stopped answering for about 3 minutes while a long command ran (a3-app issue #40), and then recovered. Neither the system's log nor DiagnosticReports had anything to go on, and reproducing it needs the person's exact window history. The next one must leave its own evidence.

**Only macOS and Windows.** The stripped linux/amd64 gallery was 3,833 bytes under the 10 MiB budget, and sizes move by 4 KB pages: the watch put it 3,697 bytes over. On other systems `AppConfig.Stall` does nothing (`stall_none.go`); linux/amd64 sizes are unchanged. windows/amd64 gallery +6 KB; darwin/arm64 gallery +0.4 KB, notes +17 KB.

**Checked.** `TestStallDecisions` (a long Build, frames presented meanwhile, a pump waiting for an event or past its timeout, menus and dialogs) and `TestStallWatchWritesReports` (the real watchdog: a phase stuck past `After` writes the phase and the stacks, asks for a sample, appends the stall's length, keeps `Keep`). In a3-app's harness on the Mac mini, a 3 s Build in a real window wrote `phase: build`, `for: 2.2s`, `resumed after 3.0s` and a 266 KB sample, and a minute of a spinner at 11 fps wrote nothing.

## D101. A web app's details: antialiased text, line heights, letter-spacing, 1 px borders, flat forms (2026-11-05)

**Decision.** After D99 the A3 native app had the web app's colours and layout and still looked busier. Measured against the web app's computed styles on the same demo agent (a3-app `docs/design/web-native-details.md`), the difference was in small things the framework could not draw. It now can, each off by default:
- **Antialiased text** (`theme.Theme.Antialiased`, `ui.Theme.NoFontSmoothing`): every glyph without AppKit's stem thickening, as Chrome draws under `-webkit-font-smoothing: antialiased`. On macOS, smoothing thickens 13 pt stems at 2× from 2.23 to 2.58 px for dark text (D38), which made every label and heading a weight heavier than the web's.
- **Line heights** (`ui.RichOpts.LineHeight`, through `text.Para.LineHeight`): rich text on lines of a set height, its text centred as CSS's `line-height` places it. A span's fill then hugs its own font and `RichStyle.PadY` (an inline background) instead of the tall line. `mdview.MarkdownRecipe` gains `Leading` and `HeadLeading` (multiples of the size), `HeadWeight` (the headings were bold and semibold, hard-coded), `CodeSize` (inline code as a share of the text, CSS's 0.85em), `CodeRadius` and `CodeLink` (a code span that is a link in its own colour). With a leading, a list's marker is a browser's disc, circle or square, a third of an em wide, 0.32 em over the baseline, in place of the small "•" glyph. `BubbleRecipe.Line` sets a chat bubble's.
- **Letter-spacing** (`text.FontDesc.Tracking`, `theme.TextSpec.Tracking`, in ems): on macOS CoreText's kern attribute in the font's attributes, so runs and paragraphs both carry it; on Windows and Linux the shaped run's pens and advance move by it after every cluster (`trackRun`), and the basic paragraph layout shapes with those runs.
- **Lines in points** (`theme.Lines.Hairline` above 0.5 pt): a web border of 1 CSS px is 2 device pixels at 2×; the hairline was always one. 0.5 pt still resolves to 1 px up to 3×.
- **Focus rings** of a theme's `Lines.FocusWidth` in the tabs too (they used the AppKit constant).
- **Flat forms** (`FormRecipe.Flat`, `CardOpts.Flat`): a grouped form's sections without the box, rows flush with the edges and a line under each, the last too: a web app's settings rows.
- **Select chevrons** (`SelectRecipe.Chevron`): a web pill's chevron quieter than its text.
- **`theme/a3lab`** turns them on for A3 Lab's apps: antialiased text, the `:focus-visible` outline (2 pt, 1 pt off; rust at 45 %, or rust's text colour at 50 % in dark, as `--rust-line`), 1 pt hairlines, `--r-xl` dialogs (12) and the icon buttons in `--fg-50`, `--fg` under the pointer.

**Why.** Adam, 2026-11-05: the web version "seems quite a bit better than the native version by some little details like font, padding, component proportions, active borders… much more soothing to the eye". The heavier glyphs and the reading text's 17 pt lines against the web's 22.75 were the largest; the rest were proportions the app could set once the framework had the knob.

**Not done.** Inline code's side padding (CSS's 0.35em each side) needs room in the paragraph layout on both engines (CoreText's typesetter and the basic layouter); the fill stays as wide as the code. A scale transform for a list marker's exact Chrome geometry is not attempted.

**Size.** The stripped linux/amd64 gallery grew 2.7 KB and crossed a 4 KB page (263 bytes over the budget). `format.Locale`, `theme.Theme` and four rexui recipes (`BubbleRecipe`, `CardRecipe`, `FormRecipe`, `SelectRecipe`) and `Card`/`Form` became non-comparable, as D97 and D99 did: nothing compares them, and `Locale`'s generated `==` alone was about 2 KB. The gallery is 10,481,927 bytes again, as on main (3,833 under).

**Checked.** `TestRichTextLineHeightAndHuggingFills` (lines of 30 px, the code fill 18 px about the drawn baseline), `TestTrackRun` and `TestTracking` (runs and paragraphs on macOS and Windows), `TestMarkdownLeadingAndDiscs`, `TestFlatFormIsAWebList` (fails without the line under the last row), `TestApplyTextAndLines`, and a3lab's colour roles. Every default stays as it was: no golden of the framework changed.

## D102. Scrolling a document does not stop at what is inside it (2026-11-06)

**Decision.** A wheel or a trackpad gesture that scrolls a document (a chat transcript) keeps scrolling it over the boxes inside, unless the gesture clearly means one of them:
- **Sideways boxes.** A wheel's notches over a box that scrolls only sideways (a code block) scroll it sideways only when no box around it scrolls vertically: a strip of tabs still takes them, a code block in a transcript leaves them to the transcript. A trackpad gesture that starts over such a box, inside a vertical scroller, waits 8 px to choose its axis and goes sideways only within about 27° of horizontal (`sidewaysMin`, `sidewaysBias`); a gesture over a box that scrolls both ways keeps the predominant-axis rule.
- **`ui.Context.PassWheel`.** A scroll box that scrolls only when the app or a reveal moves it: the wheel and the trackpad over it, and over the scroll boxes inside it, scroll the box around it. `base.VList`'s pile (the items it keeps against the view's end) is one. Before, a gesture over a code block in a list that sat at its end latched to the pile, which the list sets again every frame, so the list did not move at all.
- **`platform.HostOptions.PassScroll`, `webview.Options.PassScroll` (macOS).** Over a hosted view that passes scrolling, a wheel and a gesture whose first event is more vertical than sideways go to ui, and AppKit does not see them; sideways gestures stay the host's. A page shown inside a scrolling document (a3-app's agent visuals) no longer takes the document's scrolling.

**Why.** Adam, 2026-11-06, about a3-app's conversation: scrolling "simply stops scrolling the page and scrolls the component (sometimes horizontally) instead" at code blocks, tables and HTML visuals. Each of the three cases above was one of those stops.

**Not done.** Windows' WebView2 is a child window in another process and still takes the wheel over a visual. A vertical scroller inside a document (none in a3-app's transcript) still keeps the gesture it latched, as NSScrollView does.

**Size.** linux/amd64 gallery crossed two 4 KB pages; `gesture`, `scrollPhys`, `rubber` and `menu.Strings` became non-comparable (nothing compares them; `menu.Strings`' == over 27 strings was 1.9 KB). The gallery is 10,481,927 bytes, as on main; windows/amd64 −1.5 KB, darwin/arm64 +64 bytes.

**Checked.** `TestSidewaysBoxInADocument` and `TestPassWheel` (each fails on main: the wheel scrolled the code sideways, the gesture moved the pile and not the document), `TestPassScrollHostLeavesVerticalToUI` (real NSEvents in a window: every event of a vertical gesture and a wheel reaches ui, none reaches AppKit). In a3-app, `TestWheelOverCodeScrollsTheConversation` fails on main and passes here.

## D103. Controls answer the hand at once; strict AppKit is the opt-in (2026-11-11)

**Decision.** A control's states follow the pointer as a web page's and Rex's do, and arrive in the frame of the event:
- **Hover in at once, out on a fade.** `ui.Rates` has a rate each way: `HotIn` and `ActiveIn` (0, the default, is at once) and `Hot` and `Active`, now the fade out and the release (`theme.Motion.HotIn`, `ActiveIn` beside them; Rex's 50 is 95 % in 86 ms, Zap's `SetDurations` Micro 0.1 s). Moving across neighbours lights the new one fully while the old one fades. Reduce Motion makes all of them at once.
- **The press shows in its own frame and follows the pointer.** `ui.Context.Begin` steps the boxes' hover, press and focus values after it has applied the frame's pointer and buttons, so the build reads them as of this frame; `End` only asks for another frame for a value short of its target. The press target is "the button is held on this box and the pointer is over it", the rule a release uses to click: dragging off lets the look go, dragging back presses again. Drag controls (a slider, a scroll bar, a splitter) keep their press while held, wherever the pointer goes (`base.Kit.HeldDown`).
- **A scroll cancels a held press.** When the frame's scrolling moves a box around the box the left button is held on, and the pointer is still within the drag threshold of where it went down, the press ends without a release: letting go clicks nothing.
- **Hover holds while content moves under a still pointer.** A hit test that finds another box only because a scroll moved the content (the pointer has not moved, no button is down, scroll events this frame or an offset or stretch that moved in the last) keeps the last hover; it moves once the scrolling stops or the pointer moves.
- **A value that starts to move takes no gap.** A value at rest that gets a new target (an `AnimateValue`, a box's hover, press or focus) steps by at most one display interval in its first frame (`ui.Context.FrameInterval`, which the app learns as the shortest of the last 16 steps of a running animation); so does a scroll glide after a frame that left nothing moving, and the app's own `frameDT` gives a frame after such a frame one interval. Values already moving still take a late frame's whole time.
- **Hover is on by default.** `base.Hover`'s zero value is now `HoverAuto`: the component shows its hover look. `theme.Theme.StrictAppKit` restores AppKit's static controls for an app that wants them: `HoverAuto` does not hover and hover and press change at once both ways. `HoverOn` hovers under both (toolbar and borderless buttons, menu items and scroll bars hover in AppKit too); `HoverOff` never does.

**Why.** Adam found apps on the framework "raw" beside the same app on Rune; the research (`polish-interaction.md`, `polish-motion.md`) traced it to controls answering late. A press was 0 in the frame of the mouse-down and reached 95 % six frames later at 60 Hz (100 ms), eleven at 120 Hz, from an eased value read one frame late, and stayed lit while dragged off; hover eased both ways, so two neighbours were half lit; a popover opened 50 ms after the last frame was at 63 % in its first frame (83 % after 90 ms), where the same fade at 120 Hz starts at 15 %. Rune, GPUI, AppKit's press highlight and the web's `:hover`/`:active` all arrive at once; Rune fades hover out over 0.1 s, which the theme's Micro duration already is.

**Replaces.** D39's motion tokens (`docs/design/rex-design-system.md` §2.5, from the native audit's problem 7): "**Hover:** `HoverOn` is a per-component token, off by default on macOS", with `widget/base`'s "The zero value is HoverOff, the macOS default". That was AppKit fidelity for its own sake; D79 already made Rex's look the default and AppKit's the opt-in, and this does the same for behaviour. The hover in D97's rows ("Hover fades at the theme's `Motion.Hot`") now fades only out.

**Not done.** Rex's recipes still pass `HoverOff` explicitly, and the default, primary and destructive buttons have no hover fill: the default shows nothing new until the Rex pass adopts it (its list is in `polish-impl-response.md`). `rexui.ListOpts.Hover` keeps lists without hover by asking for `HoverOff`. Layout glides (an `AnimateValue` moving boxes) do not hold the hover; that needs a box to say it glides. Selection autoscroll (`ui/selection.go`, `ui/textfield.go`) integrates `dt` itself and takes a late frame's time.

**Checked.** `ui`: `TestFreshAnimationIgnoresTheGapBeforeIt`, `TestFreshBoxAndScrollStepsIgnoreTheGap`, `TestPressShowsInItsOwnFrame`, `TestPressFollowsThePointer`, `TestHoverInAtOnceOutFades`, `TestStateRatesEachWay`, `TestScrollCancelsAHeldPress`, `TestHoverHoldsWhileContentScrollsUnderAStillPointer` (each fails before), `TestResponsiveStatesZeroAlloc`, and `TestMeasureResponsiveness`: mouse-down to a pressed look of 0.95 is 0 frames at 60 and 120 Hz, and a fresh overlay fade's first frame is 0.153 after an 8 ms, 50 ms or 90 ms gap. `app`: `TestFrameDTAfterIdleIsOneInterval`. `widget/base`: `TestDefaultHoverAndStrictAppKit`, `TestRangeStaysPressedWhileDragged`. A hover out and a release stop asking for frames within 12 frames at 60 Hz. Tests that pinned the old behaviour were changed to the new: `TestAnimationConvergence` (hover in is at once; the fade out and a set `HotIn` still converge in 5 to 14 frames), `TestTextInputHoverOffAsksForNoFrames` and `app`'s `TestAnimationRecordsTheBoxKey` (they watch the fade out, since hover in asks for no frames), rexlook's `TestHoverTab` (likewise), and `rexui`'s `TestTooltipParentRecoveryRequestedFrames` (a drawn tooltip's fade no longer takes the 0.5 s delay as its first step, so it settles in about 15 frames; the bound is 30).

## D104. A box's border is drawn over its fill (2026-11-11)

**Decision.** In a `ModeShape` quad with a fill and a border, the ring between the shape's edge and the border's inner edge is the border composited over the fill, no longer the border in the fill's place. All three shaders change the same line (premultiplied colours, `col` the fill at the pixel, solid or interpolated from the four corners, `bc` the border, `inner` the coverage inside the border, `outer` the shape's):
- before: `col = mix(bc, col, inner)`, then `res = col * outer`;
- after: `col = mix(bc + col * (1 - bc.a), col, inner)`, then `res = col * outer`.

With `o = outer`, `i = inner` and the ring `r = o - i`, this is `F·o + r·(B - B.a·F)` (fill `F` at the shape's coverage, the border over it at the ring's) wherever a pixel is not cut by both edges at once, which a border of 1 px or more never is: a pixel with `i > 0` has `o = 1`. Under 1 px the coverage stays separable, as before. The cost is one subtraction and one fused multiply-add on four channels per fragment, on bordered shapes only. These cases are unchanged: an opaque border (`bc.a = 1` gives the old expression), a border with no fill (`col = 0`), a fill with no border (the border branch is skipped), shadows (`Soft > 0` has no border) and both corner shapes (the SDF is the same). A gradient fill goes through the same expression per pixel.

**Why.** A translucent border let through what was drawn before the box, usually its own shadow: `ui` leaves the shadow under the ring (its opaque hole is inset by the radius and border width). Rex's floating surfaces are edged with the label colour at 10 % (`polish-rendering.md`, "Borders"); in dark mode a popover's ring read 49 at the side and 42–43 at the bottom over a fill of 46. It now reads 64 at both.

**Not done.** The precompiled Metal library was not regenerated: this machine has the Command Line Tools and not Xcode's Metal toolchain. Until the `metallib` workflow's artifact is committed, `tools/metallib -check` fails and the renderer compiles the source (one stderr line), which draws the fix. No `rexui/` or `theme/` recipe was retuned. The AppKit comparisons in `rexui` measure a CPU model of the quad (`visible` in `appkit_test.go`) that still puts the border in the fill's place. No compared recipe has a translucent border over a fill, so none moves.

**Checked.** `TestTranslucentBorderOverFill` (gpu, darwin) draws a 10 % white border on a fill of 46 over black and white halves, square, round and continuous, 1 and 2 px: it fails before (the ring 26 over black, 255 over white) and reads 67 on both after. On the arc, the box lets through the background only where the shape does not cover the pixel. `TestBorderHairline` (opaque border, and outline with no fill) is unchanged. Fourteen goldens changed in their rings alone and were rewritten with `-update`: rexui's context menu, dropdown, palette, text area, markdown and its code-block crop, and the webdemo, light and dark. Direct3D 11 and OpenGL were changed and only compiled.

## D105. Text that does not fit is cut with an ellipsis by default (2026-11-11)

**Decision.** A box's one line of display text that is wider than the box is cut to the box and ends in "…", without the author asking (`ui.TextCut`, zero value `CutTail`). It replaces the opt-in `EllipsisOverflowX` flag (which had no decision of its own) and makes D98's `LabelOpts.Truncate` the default for every line of text, not a title's option:
- **The cut.** The text is cut in logical order at a grapheme boundary, measured with the advances of its shaped glyphs; the spaces next to the cut are dropped; what is kept is shaped again with the font's "…" (shaped and measured, never three periods), so a mixed-direction line keeps the shaper's order and a contextual script its forms, and a kept line still too wide after shaping is cut further. A text of a single grapheme (a symbol drawn as text in a square, a terminal's cell) is drawn whole. A run without cluster information gets the fade.
- **The choices**, one call each before the box (`NextTextCut`, `PushTextCut`/`PopTextCut`): `CutTail` (the default), `CutMiddle` (keeps a file name's extension whole when it fits: "Quarterl…sion.pdf"), `CutHead`, `CutFade` (what `FadeOverflowX` does), `CutClip`, and `CutNone`, the old behaviour, for text meant to run past its box. The flags `FadeOverflowX` and `EllipsisOverflowX` keep working and win over the style. A cut line keeps the box's alignment.
- **Layout.** Such a line of text sized by its text gives way when its row is too small, after every other box that can (`NextShrinkFirst`, then strictness), rather than running the row past its parent's end; across a column it is cut to the column. Boxes of a fixed size and boxes sized by their children keep their size. `NextMinSize` still bounds it. Wrapped and rich text keep the strictness rule.
- **Rich text.** `RichOpts.MaxLines` ends the last line kept with "…" unless `NoEllipsis` (it was `Ellipsis`, opt-in; every caller in the repository set it).
- **Reporting.** `Context.Truncated(id)` says whether the last layout cut a box's text (a line wider than its box, or `MaxLines`), so a tooltip with the whole text is shown only when it was cut. One comparison per text box in the X violations walk.
- **The scroll edge.** `NextScrollFade(w)` fades a sideways scroller's end while its content goes on past it. A vertical scroller's edges, and the start of a sideways one, need a fade the renderer does not have (below).

**Why.** Adam found apps on the framework "raw", and the polish research (`polish-layout.md`) traced the in-flow overlap to this default: a label that shrank kept drawing its glyphs past its box over its neighbour unless the author remembered a flag, the common flag (Fade) fades mid-word, and nothing in a row could give way (text is strictness 1), so a row too small ran its badge past its end. Rune couples "may shrink" and "is cut with …" in one call (`truncate()`), GPUI's `.truncate()` likewise; here it needs no call.

**Not the research's finding.** The research said the shrink pass takes fixed-size children to zero; it does not (`Px` is strictness 1 and `give` is 0). What it does is let nothing shrink, so the row overflows. `TestRowGivesWayWithItsTextFirst` pins that (icon 20, label 88 → 48, badge 32 in a row of 100).

**Cost.** A frame that changes no text, font or width cuts nothing again: the cut is cached per box in the sparse truncation cache (`truncCache`: the run, the kept run, the width, the kind), its scratch is kept, and nothing allocates once warm (`TestCutTextAllocatesNothing`, 500 rows cut again at three widths in turn; `TestRealTextCut` with CoreText). `BenchmarkCutRows500` (M4, fake shaper, a whole frame of 500 rows of 34 characters): cut and cached 307 ns a row, cut again every frame (a live resize) 459, whole and uncut 468 (more glyphs to emit). `BenchmarkListScroll1M` (513 boxes, its text cut by its own `FadeOverflowX`): 76.7 µs before, 75.4 after, 0 allocations.

**Renderer work for the other scroll edges, not started.** `gpu.Quad.FadeX` fades only towards +x (×1 at `FadeX[0]` to ×0 at `FadeX[1]`). A top, bottom or left fade needs either a `FadeY [2]float32` and a direction bit, or one `Fade [4]float32` (start and end on each axis, signed by the order of the two values); the quad grows from 108 to 116 bytes (the stride assertion in `drawlist.go`, the Metal, HLSL and GLSL instance layouts and their `QFADEX` input element), the three fragment shaders multiply by the second ramp as they do by the first, and `gpu.Cover` and `gpu.DamageTracker`'s bounds take the vertical fade end into account. `ui`'s `emitFade` then carries both axes, and `NextScrollFade` covers every edge of any scroller.

**Checked.** `TestTextIsCutWithAnEllipsisByDefault`, `TestRowGivesWayWithItsTextFirst` and `TestLabelWiderThanItsColumnIsCut` fail before (glyphs past the box; a badge past its row's end; a label past its column) and pass after; `TestTextCutKinds` (every kind, the old flags, a combining mark kept with its letter, a single symbol drawn whole), `TestCutTextKeepsItsAlignment`, `TestPushTextCutAndNoneKeepsTheWidth`, `TestTruncatedReportsTheCut`, `TestScrollFadeOnlyWhileMoreFollows`, and `TestRealTextCut` (Hebrew in Latin, Arabic, a path, a file name, with CoreText). The layout audit's text ink follows the cut: `TestAuditColumnsNarrow` and `TestAuditCoveredFadedText` now ask for `CutNone` where they meant text drawn past its box.

## D106. Overlays stay in the window's usable area and are placed against this frame's anchor (2026-11-11)

**Decision.** `ui` places popups and tooltips by one rule. It extends commit b55a1da8 (popups 8 pt from the window's sides, no decision entry) and replaces the plain clamp to the window that `placeOverlay` did since phase 5:
- **Usable area.** The window less 8 pt and less the insets: `Context.SetOverlayInsets(l, t, r, b)` (a band the app draws), and at least the bottom of the system's window buttons (`SystemButtons`, the traffic lights under a custom titlebar), which `app` already reports every frame, so nothing opens over them in any app without a call.
- **Side.** On the `Placement`'s side of the anchor, `OverlayOpts.Gap` away; flipped to the other side when its own has no room and the other has; when neither has, the larger. An overlay that fits on its side stays against its anchor (the margin is for its far edge), and so does one that fits only up to the window's edge (an owner that sized it to that room: the composer's completion list keeps off its field); one that fits nowhere is shifted into the area, and with `OverlayOpts.Fit` its length is bounded to the room instead, so its scroll view scrolls (`Pct`, `Grow` or `Children(0)` content gives).
- **Along the anchor.** `OverlayOpts.Align` (`OverlayStart`, the old behaviour; `OverlayCenter`; `OverlayEnd`); an alignment that runs out flips to the other end when that fits, then shifts; and the overlay keeps touching its anchor, into the margin but never into the insets. One too large for the area keeps the insets, then the window.
- **Same frame.** `BeginOverlayOn(key, kind, anchorID, place)` places the overlay against the rectangle layout gives the anchor in this frame (the anchor is built before it, so the positioning walk has placed it). `BeginOverlay` with `c.Rect(id)` reads the last frame's, so an anchor that moves leaves its popup a frame late (`TestOverlayOnTheAnchorOfThisFrame` shows both). Fit's bound is reckoned from the anchor's last rectangle, because sizes are resolved before positions; a frame is asked for when it moved.
- **Everyone.** Nested popups and tooltips take the same rules (Align, Gap and Fit are any overlay's; Dismiss, NoFocus and AvoidHosts stay a popup's). A dialog and `PlaceCenter` are only kept in the window. `OverlaySignal.Flipped` reports that the last frame put it on the other side (an arrow points the other way).

**Why.** The research found popovers rising over the traffic lights, an account menu hanging from y 0 over the title, and the GIF picker flush with the window's edge (IMP-KIT-6, IMP-CL-5); `rexui.BeginPopover` re-derives the clamp from the last frame's body to aim its arrow, and guesses its first frame.

**Changed defaults.** Popups and tooltips now keep 8 pt from the top and bottom too (they kept it from the sides since b55a1da8); `TestOverlayPlacement`'s "right clamps y" case moves from y 240 to 232 deliberately. An overlay that fits on neither side goes to the larger (it kept its own and was shifted).

**Checked.** `TestPopupKeepsOutOfTheWindowButtons` and `TestPopupFlipsToTheLargerSideAndKeepsTheMargin` fail on the old placement (above at y 20 over the buttons; flush at y 0) and pass; `TestOverlayNearEveryEdge` (anchors at the corners, edges and centre, four sides, three alignments, popup and tooltip, with and without a top inset: 432 placements inside the area, on a side with the gap, touching the anchor), `TestOverlayAlignAndGap`, `TestOverlayFitBoundsItsLength`, `TestOverlayOnTheAnchorOfThisFrame`, `TestNestedOverlaysFollowTheRules`, `TestOverlayInsets`; the existing overlay suite and `TestOverlaysAllocateNothing`.

## D107. Every Rex control answers the pointer; contrast and borders are floors (2026-11-11)

**Decision.** Rex adopts D103's default in every drawn control, and puts floors under the contrast an app's palette can reach:
- **A state matrix of tokens.** Each drawn control has a rest, hover, pressed, focused, disabled and inactive look, and a selected one where it has a selection, each a colour role or a recipe field (the table in `docs/design/rex-design-system.md` §2.5). A hover is quiet: one step up the fill scale for a neutral control (`Fill2` → `Fill1`; a control already at `Fill1` → the new role `FillHover`, the label's colour at 13 %), half way to the pressed colour for an accent control (the new role `AccentHover`, derived from the accent as `AccentPressed` is; red at 32 % between a destructive button's 25 and 40 %). A press is laid over the hover (`stateFill`) and is never lighter than it. A selected row, chosen segment or chosen toggle's selection does not change under the pointer.
- **The controls.** Push buttons (`ButtonRecipe.FillHover`, and `FillHoverInactive` for a window that is not key), toggle, checkbox, radio, switch, disclosure, segmented control, slider, stepper (each half), select and combobox, colour well and its swatches, help button, tokens, path bar, pressable avatars and the send button pass `base.HoverAuto` where they passed `HoverOff`. A text field's hover is its outline strengthening (`FieldRecipe.BorderHover`, the label at 25 % / 16 % for `FieldOutline`'s 15 % / 9 %): the fill stays, as a web or Fluent field's does and as the I-beam already says "type here"; AppKit's fields do not react, so strict shows the outline unchanged. The fields keep `HoverOff` for ui's own overlay on the field's fill.
- **Rows.** List, table and outline rows hover by default (`ListOpts`, `TableOpts`, `OutlineOpts`: `Hover` keeps it under strict AppKit, `NoHover` turns it off), with `RowHover` arriving at once and fading out per row (`hoverT`, one `AnimateValue` per built row); sidebar rows and chat rows take `RowHover` and `RowPressed` inset and rounded as their selection. It replaces the opt-in `ListOpts.Hover` ("AppKit's tables have none: off by default").
- **Motion of a state the user caused.** The check mark and the radio dot fade in over `Micro` (they appeared at once); the switch's knob crosses over `Short` (it took `Standard`); strict AppKit, Reduce Motion and a box out of view make the mark and the dot immediate, and strict keeps the knob's `Standard`, which is what it drew before. New tokens: `theme.Duration` (`DurMicro` … `DurLong`, `Motion.Of`), so a recipe names a duration.
- **Thresholds.** `rexui.Link`'s hover underline fades with `max(Hot, Ring)` (it switched at 0.5); the combobox button's press is interpolated (it switched at 0.5); the terminal feeds a pane first while its focus is above 0 (it waited for 0.5).
- **The rim.** An unchecked box, a radio not chosen and an empty switch track (fading out as the knob travels on) have a rim of `Lines.Rim` (1 pt) in the new role `ControlRim`: black at 43 % in light, white at 36 % in dark, 3.11:1 and 3.32:1 on the window (the box's `Fill1` alone is 1.25:1 and 1.34:1), 3.04:1 at worst on the light sidebar. A disabled one's rim is `Label4`. Strict AppKit draws none. A slider's empty track has none either (`SliderLook.Rim` is `None`): on a track 4 pt high a 1 pt rim leaves 2 pt of fill between two lines and reads as a hollow tube, as Zap's theme editor showed, and the knob and the filled part already say where the slider is.
- **The contrast guard.** `Theme.Resolve` moves `Label2` and `Placeholder` that read under 4.5:1, and `Label3` and `ControlRim` under 3:1 (`FloorText`, `FloorIndicator`), on the window, panes, lists, text backgrounds, fields, the raised surface, the sidebar and group boxes, toward `Label` in steps of 5 % until they pass. It runs once per resolve on the theme's own roles. It skips a System role the system supplies (`SystemColors` and not `Own`) and one left at AppKit's measured value; `Theme.ExactColors` and `StrictAppKit` turn it off. Rex's own roles come out unchanged in both modes; a3lab's `Placeholder` moves from 36 % to 58 % of its ink in light (to 52 % in dark) and its rim a little. A role is also left as the app gave it when the label itself reads under that role's floor on those surfaces: moving toward a label that cannot be read mends nothing (`TestContrastGuardLeavesAPaletteItCannotMend`).
- **Roles that follow the labels.** A theme's `RoleBasis` (Rex's roles for Rex, `Measured` otherwise) says which values its roles were chosen with. When an app changes a label and leaves a follower at its basis value, the follower is derived from the app's label: `PaneButton` from `Label2`; `PaneButtonHover` and `PaneButtonChip` (opaque) from `Label`; `RowHover`, `RowPressed`, `RowSelectedInactive`, `FillHover` and `ControlRim` take `Label`'s colour at their own strength.
- **Text.** Rex names and titles end in "…" (D105): `Label` and `LabelBytes` (the fade is now `LabelOpts.Fade`), the chat row's title, banners, empty states, the toolbar's title and subtitle, the title bar, menus' and tables' cells, the kit's `Text`; the redundant `EllipsisOverflowX` flags are gone. Tab titles keep their fade, the designed look of Rex's tabs. The composer's attachment chips cut a file's name in the middle and their strip fades its end while more follow (`NextScrollFade`). A sidebar row's and a chat row's title, and a chip's name, show the whole text in a tooltip only when it was cut (`Truncated`), as AppKit's expansion tooltips do.

**Why.** Adam found apps on the framework "raw". The research (`polish-kit.md`, improvements 1 and 2) found Rex's States gallery's Hover column identical to Normal on every row, 18 components passing `HoverOff`, push buttons with no hover fill, an unchecked box at 1.2:1 with no border, and app palettes free to set secondary text at 3.78:1 and tertiary at 1.86:1. Zap's toolbar and header icons read `PaneButton`, which its palette never set, so they kept Rex's blue-grey (`#96999B`, `#8A8EA1`) beside its own labels.

**Replaces.** D39's "hover off by default on macOS" as it stood in the design document (§2.5, now the rule above, not a struck-out note), `rexui.ListOpts.Hover`'s off default and D103's "Not done" on Rex's recipes. Strict AppKit keeps what Rex drew before: no hover, no rim, no guard, the mark and the dot at once, the knob over `Standard`, the borderless select and the chat row without a press fill.

**Checked.** `rexui`: `TestEveryControlAnswersThePointer` (21 controls, light and dark: hover differs from rest, press from hover, the frame does not move; it fails with the checkbox's `HoverOff` back), `TestStrictAppKitControlsIgnoreThePointer`, `TestOffControlsHaveARim`, `TestHoverAcrossControlsAllocatesNothingAndSettles` (0 allocations per warmed frame hovering across four buttons and four rows; a pointer resting on a button and on a row stops asking for frames), and the goldens `testdata/states-{light,dark}.png`. The AppKit comparisons run strict: a rig with AppKit's controls is a strict AppKit rig (`rig_test.go`); their measured values are unchanged. `theme`: `TestContrastGuardRaisesAnAppsFaintRoles` (a warm palette: `Label2` 2.53 → 4.64:1, `Placeholder` 1.87 → 4.52, `Label3` 1.46 → 3.08, `ControlRim` 1.32 → 3.22), `TestContrastGuardStaysOff`, `TestContrastGuardKeepsAppKitsOwn`, `TestRolesFollowTheLabels`, `TestContrastGuardCostsNoFrame`; `theme/rex`: `TestContrastGuardLeavesRexAlone`.

**Not done.** Row hover does not hold under a still pointer while the list scrolls (D103's hold is at the box level; a list's rows are not boxes the hit test finds). The checked mark fades in only: unchecking removes it at once (an exit needs the later presence tranche). The segment and tab plate do not slide. A field's outline hover is in text fields, search fields and comboboxes, not in the token field or the text area.

## D108. Floating surfaces take one lift from a short scale, are placed by ui's positioner, and open from the theme's ladder (2026-11-11)

**Decision.** Rex's menus, popovers, tooltips, pickers, the completion list, dialogs, the palette and toasts share three things:
- **A lift scale** (`theme.Lift`, `theme.Lifts`, `theme/elevation.go`): each surface takes one named step, a pair of a contact shadow (tight under the edge, which draws the outline where the backdrop is the surface's own colour) and an ambient one (how high it stands), and an edge of the label colour's RGB. Points; alphas light / dark:

  | Lift | Contact (y, σ, alpha) | Ambient (y, σ, spread, alpha) | Edge |
  |---|---|---|---|
  | `LiftControl` (a raised control) | 0.5, 0.75, 14 % / 45 % | 1, 2, 0, 6 % / 25 % | 0.5 pt, 6 % / 6 % |
  | `LiftMenu` (menus, popovers, pickers, a select's list, completion, tooltips) | 1, 1.5, 12 % / 45 % | 8, 12, −4, 16 % / 50 % | 1 pt, 8 % / 7 % |
  | `LiftDialog` (dialogs, sheets, the palette) | 1, 1.5, 12 % / 45 % | 16, 24, −8, 22 % / 60 % | 1 pt, 8 % / 7 % |
  | `LiftToast` (toasts, floating banners, the copied pill) | 1, 1.5, 12 % / 45 % | 4, 10, −2, 14 % / 45 % | 1 pt, 8 % / 7 % |

  Dark mode darkens the contact layer and lets the edge be a faint light rim, rather than lengthening the blur, which a dark window hardly shows. `rexui.NextSurface(k, radius, lift)` applies a lift; `NextOverlaySurface` is it at `OverlayLook.Lift` (`LiftMenu`). A floating banner keeps its level's hairline and takes the toast's shadows.
- **Strict keeps what Rex drew.** Under `Resolved.StrictAppKit` every surface draws its recipe's earlier values: `OverlayLook.Shadows` and `Edge` (T3's 16/σ20/−18 at 55 / 80 % with 1/σ2 at 6 / 30 %, label at 10 %) for menus, popovers, the completion list, dialogs and the palette; `ElevRaised`'s one shadow and a `Separator` hairline for toasts and tooltips (and no shadow for the copied pill, which never drew one). A popover with an arrow keeps NSPopover's measured radius, fill, opaque edge and arrow in both looks; only its shadows follow the lift.
- **Placement.** Every surface is placed by D106's positioner. `BeginPopover` is an overlay centred on its anchor (`OverlayCenter`), the arrow's room as its `Gap`, with `Fit`; its arrow is aimed from the overlay's last rectangle and `Flipped` (the anchor's centre stands as far along the body's edge as it did, so it is exact while the popover moves with its anchor, and a frame behind only when ui shifts or flips it anew, a frame that is asked for); `BeginPopoverOn(k, label, anchorID, o)` places it against a box of this frame. Tooltips pass `Gap` and anchor on the control's box (`BeginOverlayOn`). `DropdownMenu`, submenus and `widget.Select`'s list anchor on the box of this frame; drawn menus have `Fit` and scroll in a window too short for them; the completion list has `Fit` and cuts its rows at the panel's edge.
- **Opening.** From the theme's ladder (`Motion.Micro`, `Motion.Short`; `DefaultDurations` when a theme has none), each from its start value (D103): menus, the completion list and tooltips fade over Micro without travel; popovers fade over Short with `OverlayLook.Rise`; dialogs and the palette fade and slide over Short; toasts fade over Short. The system's Reduce Motion keeps the fades and drops the travel (a popover's rise, a dialog's slide), as D98 decided and as macOS does when it replaces motion with a crossfade; toasts stay still under it, as before. The kit's `ReduceMotion` (still renders) and strict AppKit put every surface in place at once.

**Replaces.** D98's surface values as the default (they are the strict recipe now); the toasts' `ElevRaised` shadow with a `Separator` hairline (D39) as the default; `BeginPopover`'s own side choice (`popoverSide`), its clamp re-derived from the last frame's body, its guessed first frame and the frame it asked for every time it had none; the tooltip's anchor widened by its gap; the dialog's slide over `Motion.Sheet` (0.3 s), the palette's fade at `Motion.Fade` and the floating banner's at `Motion.Dismiss`; the menus' rise (`NextOffset` on an overlay root, which ui never applied).

**Why.** Adam found apps on the framework "raw"; `polish-rendering.md` traced part of it to the floating surfaces: one long shadow pulled under the surface by a −18 pt spread left a dialog's or a toast's edge undefined against a backdrop of its own colour, where the other framework draws a contact shadow plus an ambient one; after D104 the dark ring (label at 10 %) read 64 over a fill of 46, strong for a rim.

**Cost.** Two shadow layers per surface, as before (toasts go from one to two). `BenchmarkMenuAndPopoverOpenFrame` (M4, a menu and an arrow popover open, at rest): 69 quads both ways, 16 of them shadow bands, 4.3–4.5 µs a frame default and 4.3 µs strict, 0 allocations; the shadow quads cover 278,092 px default against 338,456 strict (−18 %). `ui` still shades the shadow under an opaque surface's ring and corners (the hole is inset by radius + border + 1): with D104 the ring is opaque there, so it is shaded fill no one sees; it is left as it is. A dialog's glass sheet has no hole (a backdrop fill is not opaque), so its own ambient shadow shows through the glass: lighter now (an interior of 245 against 238 in light).

**Not done.** Exits: every surface still goes in the frame the app stops building it (a later tranche adds presence). The completion list's rows are still sized to the room by the composer (`popupRoom`), `Fit` only bounds it where the composer's reckoning misses the insets, and its keyboard highlight can then sit under the cut. A drawn menu does not scroll its focused item into view. `widget`'s popups keep their own surface (`widget/menus.go` `popupSurface`).

**Checked.** `TestPopoverNearEveryEdge` (36 placements at the corners, edges and centre on four sides, flipped ones included: inside the usable area, the arrow on the anchor), `TestPopoverFollowsAScrolledAnchorInTheSameFrame` (a row of a scrolled list: the body 13 pt from it and the arrow on it in every frame of the scroll; after a shift at the window's top the arrow is aimed in the frame asked for), `TestLongMenuScrollsInTheUsableArea`, `TestTooltipKeepsItsGapWhenFlipped`, `TestPopoverShadowsAreTheLiftsOrStrict`, `TestSurfaceEdgeIsTheLiftsOrStrict`, `TestSurfacesOpenFromTheirStart`, `TestOpenPopoverAndMenuAllocateNothingAndIdle`. The tooltip, menu and scrolled-popover tests fail on the old code (flush on the control; a menu 1940 px long in a 400 px window; the arrow 18 px off, a frame late). `TestPopoverMatchesAppKit` and `TestDialogMatchesAppKitSheets` run strict with their measured numbers, and on the default theme beside it. The CPU model of a quad in `rexui/appkit_test.go` (`visible`) draws the border over the fill, as D104's shaders do; the AppKit comparisons pass. Goldens rewritten (shadows and edges only, positions unchanged): context menu, dropdown, palette and the four sheets.

## D109. The 10 MiB binary budget is removed (2026-11-11)

**Decision.** CI no longer fails a stripped binary over 10 MiB (`MAX_BINARY_BYTES` and its three checks are gone from `ci.yml`'s cross job). The job still builds the spike, the gallery and the notes example stripped for every target and writes their sizes to the summary and to `dist/sizes.jsonl`, so growth stays visible; nothing gates on it. This replaces the 10 MiB gate of phase 1 and the rule D97, D99 and their neighbours kept ("the budget stays").

**Why.** Adam's call. D103 to D108 (responsive controls, text cut with an ellipsis, the overlay positioner, the lift scale, the contrast guard) add about 49 KB, which put the stripped linux/amd64 gallery at 10,531,079 bytes, 45 KB over; it had been 3.8 KB under, and each of the last three features had to buy its room by making structs non-comparable or leaving Linux out. The gallery is the kit's whole catalogue in one binary and is not what an app ships: the notes example is 9.4 MiB on linux/amd64 and 7.3 on darwin/arm64, the spike 4.0 to 4.2.

**Sizes with D103 to D108** (stripped, `-trimpath -ldflags="-s -w"`, Go 1.27.2; before → after): darwin/arm64 gallery 8,287,458 → 8,337,650, notes 7,230,946 → 7,264,562; windows/amd64 gallery 7,945,728 → 7,993,856, notes 6,722,048 → 6,765,568; linux/amd64 gallery 10,481,927 → 10,531,079, notes 9,384,199 → 9,429,255; linux/arm64 gallery 9,634,055 → 9,699,591; the spike is unchanged on all of them.

## D110. Work that was done last frame is not done again (2026-12-21)

**Decision.** Four caches, each keyed by everything its result depends on, and each compared in a test with the work it replaces.

- **A line of text drawn again copies its glyphs** (`ui/glyphlines.go`): the run or the stretch of a paragraph, its generation, the pen's exact x, the smoothing and the atlas's generation. Rich text goes through it too, a stretch of one style at a time. The quads are the same bits. Whoever replaces the atlas's textures drops it (`AtlasSync` and `ShareAtlas` do).
- **A streamed paragraph is typeset from its last lines on** (macOS, `text/resume_darwin.go`), where nothing before can change what CoreText makes of the text after: a line that starts with an ASCII letter after a space or a newline, no right-to-left line, no bidi control. A streamed Markdown list is parsed from its last item on.
- **Rows out of view can be left out of a `NavList`** (`NavListOpts.Version`, `NavList.Shown`, `base.ListNav.BeginRows`). `VList` places its items itself; here the app builds rows of any height, so a row's room is what it took when it was last built, and a run of them is one empty box. The keys, paging, type-to-find and reveals go on as if all were there. The row under the pointer, the pressed one and the one with the focus stay built. The app's version says when heights, names or order changed; that frame builds them all.
- **The damage diff** compares bytes in blocks (D92, amended).

**Numbers** (M4). Glyph lines: listbench −21 % instructions a frame, a finder −25 %, rexlook at rest −19 %; streamed prose a third less on top. Appending 4 bytes to a paragraph of 2 KB, 3.4M → 0.22M cycles; 13 bytes to a list of 8 KB, 227 → 6 µs. A sidebar of 200 conversations, whole frame: at rest 430 → 100 µs, scrolling 690 → 240.

**Checked.** `TestGlyphLineIsItsGlyphs`, `TestGlyphLinesNeverStale`, `TestResumedLayout` (35,000 layouts of twelve scripts), `TestStreamingMatchesWhole`, `TestNavListShownDrawsTheSame` (a random session on two lists, one whole, compared frame by frame).

## D111. Memory that is not in use is given back (2026-12-21)

**Decision.** An app with a window allocates in bursts and then rests, and `phys_footprint` is what the person sees of it. So:

- **The collector is fitted to the app** (`internal/heaptrim`, started by `Run`): the garbage allowed between two collections is half the live heap (at least 8 MB), and once none has run for 2 s, one collection returns the free pages if 4 MB or more can come back. No timer runs while the app does not allocate. `GOGC` in the environment keeps the first from it. A benchmark counts its own collections and does not start it; `app.FitCollector` is for a program that measures an app offscreen.
- **Large arrays without pointers live outside the Go heap** (`internal/slab`): the text caches, their scratch and the atlas's pixels. In the heap a reservation costs its size again in garbage left lying, whether or not it is ever written; outside, a page costs memory when written, and growing is in place. A `System` frees them in `Close`: no view of its text may be used after.
- **The textures of images out of view are lent to the system** (`gpu.Renderer.SetPurgeable`, `img/lend.go`; macOS). They count toward the image budget, not in the footprint, and come back in 2 µs with their pixels unless the system ran short, which is an eviction like any other. The back buffer of partial frames rests the same way (D92).
- **A composer or a text area has room for what people type** (4,000 bytes), not for the longest text it allows.
- **macOS's allocator gives back large blocks when they are freed:** `gnui package` sets `MallocLargeCache=0` in `LSEnvironment`. It keeps them otherwise, and nothing takes them back: a program that allocated and freed 80 MB in blocks of five sizes rests at 81 MB, at 2.8 with the setting (macOS 27.3, a signed and hardened bundle opened by LaunchServices). `malloc_zone_pressure_relief`, the documented call, returns 0 there and frees nothing. In A3's session it takes 15 to 40 MB off what the app rests at and 30 to 40 off its peak, for no CPU we could measure.

**Numbers.** 1,500 messages and 400 photos, offscreen, at rest: 248 → 100 MB, peak 360 → 203. A3's client in a scripted session (200 conversations, one of 5,000 items): 162 → 115 MB at rest with the last two merges and 94 to 99 with the allocator's setting, 14 of them the harness's. Zap on a synthetic account of 3,000 chats and 200,000 messages: at rest 145 → 107, after a launch 188 → 131, its peak while 120 chats are opened 479 → 226.

**What is left.** The driver charges 50 to 56 MB for about a second after any render pass, whatever it drew, and a window that draws holds 3 or 4 drawables (15 MB each at 2400×1560): an app that is drawing in a large window is over 100 MB whatever else it does. A swap chain of our own IOSurfaces would have fewer and smaller buffers; it needs its pacing measured on a 120 Hz display first. Direct3D has the operation for lent textures (`OfferResources`), not used yet.

## D112. What a release is made of (2026-12-21)

**Decision.** `gnui package` (macOS, Windows) compiles with a profile of the framework's own frames (`cmd/gnui/frames.pgo`, renewed by `tools/pgo.sh`); an app's own `default.pgo` wins, and `GOFLAGS=-pgo=off` builds without. A macOS executable's list of pointers is rewritten as chained fixups (`internal/fixchain`), the form Apple's linker writes: the kernel applies them a page at a time as pages are read, and dyld no longer dirties all of `__DATA_CONST` at launch. It reads its result back, and ships the executable as Go linked it when it meets anything it does not know. A program that never measures does not carry the runtime's memory profiler (`allocsite.Link`).

**Numbers.** Profile: −2 to −4 % instructions a frame. Fixups: 3.8 MB less at rest in an app of 32 MB, 1 MB less file.

## D113. The highlighter runs chroma's rules, not chroma (2026-12-21)

**Decision.** `highlight/rules.go` is generated from chroma's compiled rules for the 16 languages; the rules of a lexer state run at once as an automaton made as text needs it, with a small backtracker for groups and for the 9 rules with back references or long lookaheads. chroma is a test dependency, and what the `gnui_chroma_full` tag uses.

**Why.** A token cost a try of each of a state's 30 or so expressions and an allocation for each that failed: 14.4 ms and 98,000 allocations for 8 KB of Go. Now 0.093 ms and none, and 0.7 MB less binary.

**Checked.** The tokens are chroma's: real sources, their prefixes, spliced sources and a fuzz target, in every language.

## D114. An app hears of a wake that finds no frame (2026-12-21)

**Decision.** `app.Unseener`, optional: when the window owes a frame and has none to draw into (minimised, covered, the display asleep), `Unseen` runs on the main thread in the place of `Build`, once for each wake of a window known to be hidden. The retries of a window that nothing reported as hidden wait twice as long each time, from 50 ms up to a second (D18's rules otherwise).

**Why.** Such a window builds nothing, and rightly: nobody sees it, and `Build` with no frame would tell the app it was looked at. But an app that posts its notifications in `Build` posted them when the window showed, and one whose cores wait for `Build` to drain them let messages pile up (Zap, behind a lock screen). The retries were 20 a second for as long as the screen stayed so.

**Checked.** `TestWakeWithoutFramesReachesTheUnseener` on the loop's logic with a virtual clock. Not on a covered window on screen: the test Mac was locked with its display awake, where windows went on drawing.
