package server

import (
	"fmt"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

// The listener is private to the TCP workload. Preserve the concrete
// TCP methods including CloseWrite and count completed calls at the
// socket boundary, after framing and compression.
type capacityWriteListener struct{ net.Listener }

func (l capacityWriteListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	tcp, ok := conn.(*net.TCPConn)
	if !ok {
		_ = conn.Close()
		return nil, fmt.Errorf("expected TCP connection, got %T", conn)
	}
	return &capacityWriteConn{TCPConn: tcp}, nil
}

type capacityWriteConn struct {
	*net.TCPConn
	mu     sync.Mutex
	totals capacityWrites
}

type capacityWrites struct {
	calls, small, bytes int64
}

func (c *capacityWriteConn) Write(payload []byte) (int, error) {
	n, err := c.TCPConn.Write(payload)
	c.mu.Lock()
	c.totals.calls++
	if n <= 128 {
		c.totals.small++
	}
	c.totals.bytes += int64(n)
	c.mu.Unlock()
	return n, err
}

// Sample one client at a time without holding a lock across socket
// I/O or sharing a counter between busy connections.
func (run *capacityTCPRun) writes(t *testing.T) capacityWrites {
	t.Helper()
	var total capacityWrites
	for _, c := range run.clients {
		w, ok := c.session.conn.(*capacityWriteConn)
		if !ok {
			t.Fatalf("missing write counters for %s", c.name)
		}
		w.mu.Lock()
		total.calls += w.totals.calls
		total.small += w.totals.small
		total.bytes += w.totals.bytes
		w.mu.Unlock()
	}
	return total
}

func (after capacityWrites) report(before capacityWrites) string {
	calls := after.calls - before.calls
	bytes := after.bytes - before.bytes
	return fmt.Sprintf("serverWrites=%d writesUpTo128=%d wireBytes=%d bytesPerWrite=%.2f", calls, after.small-before.small, bytes, float64(bytes)/float64(max(1, calls)))
}

func TestCapacityWriteCounters(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	deadline := time.Now().Add(5 * time.Second)
	if err := ln.(*net.TCPListener).SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	var run capacityTCPRun
	var readers []net.Conn
	for i := range 2 {
		c, err := net.DialTimeout("tcp", ln.Addr().String(), time.Until(deadline))
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		conn, err := (capacityWriteListener{ln}).Accept()
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if err := conn.SetDeadline(deadline); err != nil {
			t.Fatal(err)
		}
		if err := c.SetDeadline(deadline); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Write(make([]byte, 1+i)); err != nil {
			t.Fatal(err)
		}
		readers = append(readers, c)
		run.clients = append(run.clients, &capacityClient{session: &Session{conn: conn}})
	}
	before := run.writes(t)
	if got := before.report(before); got != "serverWrites=0 writesUpTo128=0 wireBytes=0 bytesPerWrite=0.00" {
		t.Fatal(got)
	}
	for i, c := range run.clients {
		if _, err := c.session.conn.Write(make([]byte, 128+i)); err != nil {
			t.Fatal(err)
		}
		if err := c.session.conn.(interface{ CloseWrite() error }).CloseWrite(); err != nil {
			t.Fatal(err)
		}
		if buf, err := io.ReadAll(readers[i]); err != nil || len(buf) != 129+2*i {
			t.Fatal(len(buf), err)
		}
	}
	after := run.writes(t)
	if got := after.report(before); got != "serverWrites=2 writesUpTo128=1 wireBytes=257 bytesPerWrite=128.50" {
		t.Fatal(got)
	}
	if after != (capacityWrites{calls: 4, small: 3, bytes: 260}) {
		t.Fatal(after)
	}
}
