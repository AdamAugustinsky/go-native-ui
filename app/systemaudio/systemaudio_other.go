//go:build !darwin

package systemaudio

// No capture of the system's sound on this OS yet.

type osNone struct{}

var osBackend backend = osNone{}

func (osNone) supported() bool               { return false }
func (osNone) open(*feeder) (capture, error) { return nil, ErrUnsupported }
