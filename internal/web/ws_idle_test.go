package web

import (
	"bufio"
	"net"
	"testing"
	"time"
)

// A browser that answers the pings stays connected while nobody types; one
// that falls silent is dropped after the idle time.
func TestWebsocketIdleCountsPongs(t *testing.T) {
	srv, cli := net.Pipe()
	defer cli.Close()
	ws := &wsConn{conn: srv, br: bufio.NewReader(srv), maxMsg: 1 << 10}
	ws.SetIdle(150 * time.Millisecond)
	c := &wsClient{c: cli, br: bufio.NewReader(cli)}

	got := make(chan error, 1)
	go func() {
		msg, err := ws.ReadBinary()
		if err == nil && string(msg) != "hi" {
			err = errWSProtocol
		}
		got <- err
	}()
	// 500 ms of nothing but pongs, every 50 ms: more than three idle times.
	for i := 0; i < 10; i++ {
		time.Sleep(50 * time.Millisecond)
		if err := c.sendRaw(true, wsPong, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.sendRaw(true, wsBinary, []byte("hi")); err != nil {
		t.Fatal(err)
	}
	if err := <-got; err != nil {
		t.Fatalf("closed although the browser answered: %v", err)
	}

	// Then silence: the read ends.
	go func() { _, err := ws.ReadBinary(); got <- err }()
	select {
	case err := <-got:
		if err == nil {
			t.Fatal("a silent browser kept the terminal")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a silent browser was never dropped")
	}
}
