package server

import (
	"bytes"
	"errors"
	"sync"
	"testing"
	"time"

	"mc-go/internal/protocol"
)

func TestOutboundPageTurnover(t *testing.T) {
	s := simulationTestServer(t)
	const limit = outboundPageSize*3 + 29
	s.OutboundPacketLimit = limit
	q, _ := outboundPipe(t, s, false)
	if cap(q.sendCh) != outboundPageSize || q.outFirst != nil || q.outLast != nil {
		t.Fatal("unexpected initial storage")
	}
	push := func(i int) {
		t.Helper()
		if err := q.enqueue(sendPkt{id: int32(i), charge: 5}); err != nil {
			t.Fatal(i, err)
		}
	}
	pop := func(want int) {
		t.Helper()
		select {
		case pkt := <-q.sendCh:
			if pkt.id != int32(want) {
				t.Fatalf("packet %d overtook %d", pkt.id, want)
			}
			q.retireOutbound(pkt)
		default:
			t.Fatal("stalled at", want)
		}
	}
	for i := range limit {
		push(i)
	}
	if q.outFirst == nil || q.outFirst == q.outLast {
		t.Fatal("burst did not span pages")
	}
	for i := range limit * 3 {
		pop(i)
		push(i + limit)
		if q.outPackets != limit || q.outBytes != 5*limit {
			t.Fatal("lost budget", i)
		}
	}
	for i := range limit {
		pop(3*limit + i)
	}
	if q.outFirst != nil || q.outLast != nil || len(q.sendCh) != 0 || q.outPackets != 0 || q.outBytes != 0 {
		t.Fatal("queue retained after drain")
	}
}

func TestOutboundPageLimits(t *testing.T) {
	for _, bytesFirst := range []bool{false, true} {
		s := simulationTestServer(t)
		const count = outboundPageSize*2 + 17
		s.OutboundPacketLimit = count
		if bytesFirst {
			s.OutboundPacketLimit++
			s.OutboundByteLimit = count * 3
		}
		q, _ := outboundPipe(t, s, false)
		for range count {
			if err := q.enqueue(sendPkt{id: 1, data: []byte{2, 3}, charge: 3}); err != nil {
				t.Fatal(err)
			}
		}
		if err := q.enqueue(sendPkt{id: 1, data: []byte{2, 3}, charge: 3}); !errors.Is(err, ErrOutboundLimit) {
			t.Fatal("overflow", bytesFirst, err)
		}
		if q.outPackets != count || q.outBytes != count*3 || q.outFirst == nil {
			t.Fatal("bad retention")
		}
		// Retirement after failure must walk every page, even with no client.
		q.wg.Add(1)
		go q.writeLoop()
		q.wg.Wait()
		if q.outPackets != 0 || q.outBytes != 0 || q.outFirst != nil || q.outLast != nil {
			t.Fatal("retained after close")
		}
	}
}

func TestOutboundPageChunkBoundary(t *testing.T) {
	s := simulationTestServer(t)
	q, c := outboundPipe(t, s, false)
	ids := q.ids()
	if err := c.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	const n = outboundPageSize - 1
	for i := range n {
		if err := q.write(ids.PlayUpdateTime, []byte{byte(i)}); err != nil {
			t.Fatal(i, err)
		}
	}
	if err := q.writePacket(sendPkt{id: ids.PlayChunkBatchStart, chunkStart: true}); err != nil {
		t.Fatal(err)
	}
	if err := q.write(ids.PlayChunkData, []byte("data")); err != nil {
		t.Fatal(err)
	}
	if err := q.write(ids.PlayChunkBatchDone, []byte{1}); err != nil {
		t.Fatal(err)
	}
	q.setWriteThreshold(1)
	receipt := make(chan struct{})
	if err := q.writePacket(sendPkt{id: ids.PlayUpdateTime, data: []byte{99}, delivered: receipt}); err != nil {
		t.Fatal(err)
	}
	if q.outFirst == nil {
		t.Fatal("missing continuation")
	}
	q.wg.Add(1)
	go q.writeLoop()
	r := protocol.NewReader(c)
	read := func(id int32, want []byte) {
		t.Helper()
		p, err := r.ReadPacket()
		if err != nil || p.ID != id || !bytes.Equal(p.Data, want) {
			t.Fatalf("want %d %x, got %d %x %v", id, want, p.ID, p.Data, err)
		}
	}
	for i := range n {
		read(ids.PlayUpdateTime, []byte{byte(i)})
	}
	read(ids.PlayChunkBatchStart, nil)
	read(ids.PlayChunkData, []byte("data"))
	read(ids.PlayChunkBatchDone, []byte{1})
	select {
	case <-receipt:
		t.Fatal("early receipt")
	default:
	}
	r.SetThreshold(1)
	read(ids.PlayUpdateTime, []byte{99})
	select {
	case <-receipt:
	case <-time.After(time.Second):
		t.Fatal("missing receipt")
	}
	q.flush(time.Second)
	if packets, size := outboundPending(q); packets != 0 || size != 0 {
		t.Fatal(packets, size)
	}
}

func TestOutboundPageConcurrency(t *testing.T) {
	s := simulationTestServer(t)
	q, c := outboundPipe(t, s, false)
	if err := c.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	id := q.ids().PlayUpdateTime
	const writers = 4
	const count = 500
	var ready, done sync.WaitGroup
	ready.Add(writers)
	resume := make(chan struct{})
	for w := range writers {
		done.Go(func() {
			reached := false
			defer func() {
				if !reached {
					ready.Done()
				}
			}()
			for i := range count {
				if i == outboundPageSize {
					reached = true
					ready.Done()
					<-resume
				}
				if err := q.write(id, []byte{byte(w), byte(i >> 8), byte(i)}); err != nil {
					t.Errorf("writer %d: %v", w, err)
					return
				}
			}
		})
	}
	ready.Wait()
	q.wg.Add(1)
	go q.writeLoop()
	close(resume)
	defer done.Wait()
	r := protocol.NewReader(c)
	var seen [writers]int
	for i := range writers * count {
		p, err := r.ReadPacket()
		if err != nil || p.ID != id || len(p.Data) != 3 || p.Data[0] >= writers {
			t.Fatalf("packet %d: %v %v", i, p, err)
		}
		w := p.Data[0]
		seq := int(p.Data[1])*256 + int(p.Data[2])
		if seen[w] != seq {
			t.Fatalf("writer %d got %d want %d", w, seq, seen[w])
		}
		seen[w]++
	}
	for _, n := range seen {
		if n != count {
			t.Fatal(seen)
		}
	}
	q.flush(time.Second)
	if packets, size := outboundPending(q); packets != 0 || size != 0 {
		t.Fatal(packets, size)
	}
}

func BenchmarkOutboundStorage(b *testing.B) {
	var q Session
	for _, mode := range []string{"reserve", "paged"} {
		b.Run(mode, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if mode == "reserve" {
					q.sendCh = make(chan sendPkt, defaultOutboundPackets)
				} else {
					q.initOutbound()
				}
			}
			b.ReportMetric(float64(cap(q.sendCh)), "initialSlots")
		})
	}
}
