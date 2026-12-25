package ws

import (
	"errors"
	"sync"
	"testing"
	"time"

	"gonativeui/internal/objc"
)

// A server that refuses with a close frame as soon as the connection opens,
// and leaves: a client that writes before it reads still reads the close code,
// and its write returns. NSURLSession lost the code when no receive was
// pending as the write failed, and never completed some of the writes.
func TestRefusedBeforeTheFirstRead(t *testing.T) {
	s := newServer(t)
	s.handlers["/refuse"] = func(p *peer) { p.sendClose(4404, "nothing there") }
	for i := range 200 {
		c := dial(t, s.url+"/refuse", Options{})
		wrote := make(chan struct{})
		go func() { c.WriteMessage(Binary, []byte("hello")); close(wrote) }()
		select {
		case <-wrote:
		case <-time.After(10 * time.Second):
			t.Fatalf("connection %d: the write never returned", i)
		}
		_, _, err := c.ReadMessage(nil)
		var ce *CloseError
		if !errors.As(err, &ce) || ce.Code != 4404 || ce.Reason != "nothing there" {
			t.Fatalf("connection %d: read %v, want the CloseError 4404", i, err)
		}
		c.Close(CloseNormal, "")
	}
}

// The message received as the connection opened comes in the caller's buffer
// when it fits (ReadMessage's contract), and whole when it does not.
func TestFirstReadUsesTheCallersBuffer(t *testing.T) {
	s := newServer(t)
	s.handlers["/hello"] = func(p *peer) {
		p.write(Binary, []byte("first"))
		p.write(Binary, []byte("second"))
		p.read(nil)
	}
	for _, room := range []int{0, 2, 5, 64} {
		c := dial(t, s.url+"/hello", Options{})
		time.Sleep(20 * time.Millisecond) // the first message is in before the read
		buf := make([]byte, 0, room)
		for _, want := range []string{"first", "second"} {
			_, msg, err := c.ReadMessage(buf)
			if err != nil || string(msg) != want {
				t.Fatalf("room %d: read %q, %v, want %q", room, msg, err, want)
			}
			if room >= len(want) && &msg[0] != &buf[:1][0] {
				t.Errorf("room %d: %q did not come in the caller's buffer", room, want)
			}
		}
		c.Close(CloseNormal, "")
	}
}

// Connections nobody reads, as many as there are per-request blocks in the
// process: their writes still find one, and closing gives all of them back.
func TestIdleConnectionsLeaveBlocks(t *testing.T) {
	live := func() int { return int(objc.Leaks().Blocks) }
	before := live()
	s := newServer(t)
	s.handlers["/silent"] = func(p *peer) {
		for {
			if _, _, err := p.read(nil); err != nil {
				return
			}
		}
	}
	conns := make([]*Conn, objc.MaxBlocks+8)
	for i := range conns {
		conns[i] = dial(t, s.url+"/silent", Options{})
	}
	t.Logf("%d idle connections hold %d of %d blocks", len(conns), live()-before, objc.MaxBlocks)
	for i, c := range conns {
		if err := c.WriteMessage(Binary, []byte("hello")); err != nil {
			t.Errorf("connection %d of %d: write: %v", i, len(conns), err)
			break
		}
	}
	var wg sync.WaitGroup
	for _, c := range conns {
		wg.Go(func() { c.Close(CloseNormal, "") })
	}
	wg.Wait()
	if !waitFor(5*time.Second, func() bool { return live() <= before }) {
		t.Errorf("%d blocks in use after closing every connection, %d before", live(), before)
	}
}
