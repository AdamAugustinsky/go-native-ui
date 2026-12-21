package systemaudio_test

import (
	"errors"
	"log"
	"time"

	"gonativeui/app/systemaudio"
)

// Capture what the computer plays for a while, as 16-bit stereo samples.
func Example() {
	s, err := systemaudio.Start(func(pcm []byte, rate, channels int) {
		// send pcm on; the slice is reused after this returns
	}, func(err error) {
		log.Print("the capture ended: ", err)
	})
	if errors.Is(err, errors.ErrUnsupported) {
		return // this system cannot capture its own sound
	}
	if err != nil {
		log.Fatal(err)
	}
	defer s.Close()
	time.Sleep(time.Second)
	if s.Stats().Peak == 0 {
		log.Print("only silence so far: nothing plays, or the user refused")
	}
}
