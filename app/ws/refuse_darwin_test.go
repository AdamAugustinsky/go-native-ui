package ws

import (
	"errors"
	"testing"
	"time"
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
