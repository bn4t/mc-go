package server

import (
	"bytes"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"mc-go/internal/protocol"
)

type countedOutbound struct {
	net.Conn
	writes  atomic.Int64
	started chan struct{}
}

func (c *countedOutbound) Write(p []byte) (int, error) {
	if c.writes.Add(1) == 1 {
		close(c.started)
	}
	return c.Conn.Write(p)
}

func TestOutboundReadyBurst(t *testing.T) {
	s := simulationTestServer(t)
	q, client := outboundPipe(t, s, false)
	counter := &countedOutbound{Conn: q.conn, started: make(chan struct{})}
	q.pw = protocol.NewWriter(counter)
	if err := client.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	const count = maxPlayWriteGroup*2 + 3
	id := q.ids().PlayUpdateTime
	for i := range count {
		if err := q.write(id, []byte{byte(i)}); err != nil {
			t.Fatal(err)
		}
	}
	q.wg.Add(1)
	go q.writeLoop()
	select {
	case <-counter.started:
	case <-time.After(2 * time.Second):
		t.Fatal("writer did not start")
	}
	if packets, size := outboundPending(q); packets != count || size != int64(count*(protocol.VarIntLen(id)+1)) {
		t.Fatalf("active charge %d/%d", packets, size)
	}
	r := protocol.NewReader(client)
	for i := range count {
		p, err := r.ReadPacket()
		if err != nil || p.ID != id || !bytes.Equal(p.Data, []byte{byte(i)}) {
			t.Fatalf("packet %d: %+v, %v", i, p, err)
		}
	}
	q.flush(time.Second)
	if writes := counter.writes.Load(); writes != 3 {
		t.Fatalf("got %d writes for %d packets", writes, count)
	}
	if packets, size := outboundPending(q); packets != 0 || size != 0 {
		t.Fatalf("retained charge %d/%d", packets, size)
	}
}

func TestOutboundGroupBoundaries(t *testing.T) {
	s := simulationTestServer(t)
	q, client := outboundPipe(t, s, false)
	if err := client.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	id := q.ids().PlayUpdateTime
	admit := func(p sendPkt) {
		t.Helper()
		if err := q.writePacket(p); err != nil {
			t.Fatal(err)
		}
	}
	group := func(from int) {
		for i := range 3 {
			admit(sendPkt{id: id, data: []byte{byte(from + i)}})
		}
	}
	group(0)
	q.setWriteThreshold(1)
	group(3)
	receipt := make(chan struct{})
	when := make(chan time.Time, 1)
	admit(sendPkt{id: id, data: []byte{6}, delivered: receipt, writtenAt: when})
	group(7)
	admit(sendPkt{id: q.ids().PlayDisconnect, data: literal("bye").content()})
	group(10) // no bytes may follow the terminal frame
	q.wg.Add(1)
	go q.writeLoop()
	r := protocol.NewReader(client)
	for i := range 10 {
		if i == 3 {
			r.SetThreshold(1)
		}
		if i == 6 {
			select {
			case <-receipt:
				t.Fatal("receipt before socket write")
			default:
			}
		}
		p, err := r.ReadPacket()
		if err != nil || p.ID != id || !bytes.Equal(p.Data, []byte{byte(i)}) {
			t.Fatalf("packet %d: %+v, %v", i, p, err)
		}
		if i == 6 {
			select {
			case <-receipt:
			case <-time.After(time.Second):
				t.Fatal("receipt delayed by following work")
			}
			select {
			case <-when:
			default:
				t.Fatal("missing delivery time")
			}
		}
	}
	p, err := r.ReadPacket()
	if err != nil || p.ID != q.ids().PlayDisconnect {
		t.Fatalf("terminal frame: %+v, %v", p, err)
	}
	if _, err := r.ReadPacket(); err != io.EOF {
		t.Fatalf("expected EOF: %v", err)
	}
	q.wg.Wait()
	if packets, size := outboundPending(q); packets != 0 || size != 0 {
		t.Fatalf("retained charge %d/%d", packets, size)
	}
}
