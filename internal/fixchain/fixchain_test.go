package fixchain

import (
	"bytes"
	"errors"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

// hello is a Go executable for macOS, built once; any host can link it.
var hello = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "fixchain")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	exe := filepath.Join(dir, "hello")
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags=-s -w", "-o", exe, "../../cmd/gnui/testdata/hello")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=darwin", "GOARCH=arm64")
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, errors.New(string(out))
	}
	return os.ReadFile(exe)
})

// TestRewrite converts an executable (Rewrite checks every pointer against
// the original's) and, on a Mac, signs and runs it.
func TestRewrite(t *testing.T) {
	exe, err := hello()
	if err != nil {
		t.Fatal(err)
	}
	in := bytes.Clone(exe)
	out, st, err := Rewrite(in)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(in, exe) {
		t.Error("Rewrite changed its input")
	}
	if st.Rebases < 1000 || st.Binds < 10 || st.After >= st.Before {
		t.Errorf("stats %+v", st)
	}
	if _, _, err := Rewrite(out); !errors.Is(err, ErrNotNeeded) {
		t.Errorf("a second time: %v, want ErrNotNeeded", err)
	}
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("running the result needs a Mac")
	}
	path := filepath.Join(t.TempDir(), "hello")
	if err := os.WriteFile(path, out, 0o755); err != nil {
		t.Fatal(err)
	}
	if b, err := exec.Command("codesign", "-s", "-", path).CombinedOutput(); err != nil {
		t.Fatalf("codesign: %v\n%s", err, b)
	}
	b, err := exec.Command(path, "a", "b").Output()
	if err != nil || string(b) != "hello build=1 args=a,b env=\n" {
		t.Errorf("the converted program printed %q, %v", b, err)
	}
	if b, err := exec.Command("go", "version", "-m", path).CombinedOutput(); err != nil || !bytes.Contains(b, []byte("GOARCH=arm64")) {
		t.Errorf("its build information: %v\n%s", err, b)
	}
}

// TestVerifyNoticesDamage: a chain that lost or changed a pointer is refused.
func TestVerifyNoticesDamage(t *testing.T) {
	exe, err := hello()
	if err != nil {
		t.Fatal(err)
	}
	m, err := parse(bytes.Clone(exe))
	if err != nil {
		t.Fatal(err)
	}
	var want []uint64
	for _, f := range m.fixups {
		at, _ := m.fileOffset(f.addr)
		want = append(want, le.Uint64(m.b[at:]))
	}
	out, err := m.rewrite()
	if err != nil {
		t.Fatal(err)
	}
	if err := verify(out, m, want); err != nil {
		t.Fatal(err)
	}
	at, _ := m.fileOffset(m.fixups[len(m.fixups)/2].addr)
	for name, bit := range map[string]uint64{"target": 1 << 4, "chain": 1 << nextShift} {
		bad := bytes.Clone(out)
		le.PutUint64(bad[at:], le.Uint64(bad[at:])^bit)
		if verify(bad, m, want) == nil {
			t.Errorf("a changed %s was not noticed", name)
		}
	}
}

// TestRewriteDamagedInput: a damaged file is an error or a checked result,
// never a panic.
func TestRewriteDamagedInput(t *testing.T) {
	exe, err := hello()
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{0, 3, headerSize, 200, len(exe) / 2} {
		if _, _, err := Rewrite(exe[:n]); err == nil {
			t.Errorf("the first %d bytes were accepted", n)
		}
	}
	m, err := parse(bytes.Clone(exe))
	if err != nil {
		t.Fatal(err)
	}
	r := rand.New(rand.NewPCG(1, 2))
	opcodes := int(le.Uint32(exe[m.info+8:]))
	for range 60 {
		b := bytes.Clone(exe)
		for range 1 + r.IntN(3) {
			at := headerSize + r.IntN(m.cmds)
			if r.IntN(2) == 0 {
				at = opcodes + r.IntN(4000)
			}
			b[at] = byte(r.Uint32())
		}
		Rewrite(b)
	}
}
