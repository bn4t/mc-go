package protocol

import (
	"bytes"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

type recordingDeadlineSetter struct {
	mu        sync.Mutex
	deadlines []time.Time
	err       error
}

func (s *recordingDeadlineSetter) SetWriteDeadline(t time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deadlines = append(s.deadlines, t)
	return s.err
}

func (s *recordingDeadlineSetter) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.deadlines)
}

func (s *recordingDeadlineSetter) last() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.deadlines) == 0 {
		return time.Time{}
	}
	return s.deadlines[len(s.deadlines)-1]
}

type deadlineBufferConn struct {
	bytes.Buffer
	recordingDeadlineSetter
	failNextWrite error
}

func (c *deadlineBufferConn) Write(p []byte) (int, error) {
	if c.failNextWrite != nil {
		err := c.failNextWrite
		c.failNextWrite = nil
		return 0, err
	}
	return c.Buffer.Write(p)
}

func TestWriteDeadlineCacheAmortizationAndBoundaries(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	setter := &recordingDeadlineSetter{}
	cache := NewWriteDeadlineCache(setter)
	cache.now = func() time.Time { return now }

	// First write arms immediately.
	gotNow, err := cache.Refresh(10 * time.Second)
	if err != nil || !gotNow.Equal(now) {
		t.Fatalf("first refresh: now=%v err=%v", gotNow, err)
	}
	if setter.count() != 1 || !setter.last().Equal(now.Add(10*time.Second)) {
		t.Fatalf("after first refresh: count=%d last=%v", setter.count(), setter.last())
	}

	// 1,000 rapid writes over 499ms must reuse the armed deadline (no extra calls).
	for range 1000 {
		now = now.Add(499 * time.Microsecond)
		if _, err := cache.Refresh(10 * time.Second); err != nil {
			t.Fatal(err)
		}
	}
	if setter.count() != 1 {
		t.Fatalf("expected 1 deadline call within 499ms window, got %d", setter.count())
	}

	// Crossing the 500ms refresh cap refreshes immediately.
	now = now.Add(2 * time.Millisecond) // total elapsed > 500ms
	if _, err := cache.Refresh(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	if setter.count() != 2 || !setter.last().Equal(now.Add(10*time.Second)) {
		t.Fatalf("after 500ms refresh: count=%d last=%v", setter.count(), setter.last())
	}

	// Tightening the timeout from 10s -> 1s must update immediately.
	now = now.Add(5 * time.Millisecond)
	if _, err := cache.Refresh(time.Second); err != nil {
		t.Fatal(err)
	}
	if setter.count() != 3 || !setter.last().Equal(now.Add(time.Second)) {
		t.Fatalf("tightened timeout did not update immediately: count=%d last=%v", setter.count(), setter.last())
	}

	// For 1s timeout, refresh interval is min(1s/4, 500ms) = 250ms.
	now = now.Add(200 * time.Millisecond)
	if _, err := cache.Refresh(time.Second); err != nil {
		t.Fatal(err)
	}
	if setter.count() != 3 {
		t.Fatalf("unexpected refresh at 200ms of 1s timeout: count=%d", setter.count())
	}
	now = now.Add(50 * time.Millisecond)
	if _, err := cache.Refresh(time.Second); err != nil {
		t.Fatal(err)
	}
	if setter.count() != 4 {
		t.Fatalf("expected refresh at 250ms of 1s timeout: count=%d", setter.count())
	}

	// Widening from 1s -> 10s must update immediately.
	now = now.Add(5 * time.Millisecond)
	if _, err := cache.Refresh(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	if setter.count() != 5 || !setter.last().Equal(now.Add(10*time.Second)) {
		t.Fatalf("widened timeout did not update immediately: count=%d last=%v", setter.count(), setter.last())
	}

	// Widening by <2x (10s -> 15s) within the 500ms window must also update immediately.
	now = now.Add(5 * time.Millisecond)
	if _, err := cache.Refresh(15 * time.Second); err != nil {
		t.Fatal(err)
	}
	if setter.count() != 6 || !setter.last().Equal(now.Add(15*time.Second)) {
		t.Fatalf("<2x widened timeout (10s->15s) did not update immediately: count=%d last=%v", setter.count(), setter.last())
	}

	// Short timeouts (< 500ms) must ALWAYS call SetWriteDeadline on every write.
	for _, short := range []time.Duration{1 * time.Millisecond, 50 * time.Millisecond, 499 * time.Millisecond} {
		before := setter.count()
		for range 5 {
			now = now.Add(100 * time.Microsecond)
			if _, err := cache.Refresh(short); err != nil {
				t.Fatal(err)
			}
		}
		if setter.count()-before != 5 {
			t.Fatalf("short timeout %v amortized unexpectedly: calls=%d want 5", short, setter.count()-before)
		}
	}

	// Explicit zero/negative timeout clears immediately and forces re-arm on next write.
	beforeClear := setter.count()
	if _, err := cache.Refresh(0); err != nil {
		t.Fatal(err)
	}
	if setter.count() != beforeClear+1 || !setter.last().IsZero() {
		t.Fatalf("Refresh(0) did not clear deadline: count=%d last=%v", setter.count(), setter.last())
	}
	if _, err := cache.Refresh(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	if setter.count() != beforeClear+2 {
		t.Fatalf("first write after clear did not re-arm: count=%d", setter.count())
	}

	// Clear() resets immediately.
	if err := cache.Clear(); err != nil {
		t.Fatal(err)
	}
	if !setter.last().IsZero() {
		t.Fatalf("Clear() last deadline=%v want zero", setter.last())
	}

	// Error from SetWriteDeadline must not populate the cache.
	setter.err = errors.New("boom")
	if _, err := cache.Refresh(10 * time.Second); err == nil {
		t.Fatal("expected error from failing setter")
	}
	setter.err = nil
	beforeRetry := setter.count()
	if _, err := cache.Refresh(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	if setter.count() != beforeRetry+1 {
		t.Fatalf("retry after error did not re-arm: count=%d", setter.count())
	}

	// Invalidate forces re-arm on next write without calling SetWriteDeadline.
	beforeInv := setter.count()
	cache.Invalidate()
	if setter.count() != beforeInv {
		t.Fatal("Invalidate should not call SetWriteDeadline")
	}
	if _, err := cache.Refresh(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	if setter.count() != beforeInv+1 {
		t.Fatalf("Refresh after Invalidate did not re-arm")
	}
}

func TestWriterDeadlineStrictShortTimeoutAndClear(t *testing.T) {
	// Real net.Pipe with no reader: short timeout must trigger promptly on
	// both WritePacket and WriteBatch.
	for _, batched := range []bool{false, true} {
		name := "WritePacket"
		if batched {
			name = "WriteBatch"
		}
		t.Run(name, func(t *testing.T) {
			client, server := net.Pipe()
			defer client.Close()
			defer server.Close()

			w := NewWriter(server)
			if err := w.SetWriteTimeout(30 * time.Millisecond); err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			var err error
			if batched {
				err = w.WriteBatch([]Packet{{ID: 1, Data: []byte("ab")}, {ID: 2, Data: []byte("cd")}})
			} else {
				err = w.WritePacket(1, []byte("ab"))
			}
			elapsed := time.Since(start)
			var ne net.Error
			if !errors.As(err, &ne) || !ne.Timeout() {
				t.Fatalf("expected timeout error, got %v", err)
			}
			if elapsed > 2*time.Second {
				t.Fatalf("short deadline took too long: %v", elapsed)
			}

			// Clearing the write timeout removes the expired deadline so a
			// subsequent write succeeds once the peer drains.
			if err := w.SetWriteTimeout(0); err != nil {
				t.Fatal(err)
			}
			readErr := make(chan error, 1)
			go func() {
				r := NewReader(client)
				p, e := r.ReadPacket()
				if e == nil && (p.ID != 7 || string(p.Data) != "ok") {
					e = errors.New("unexpected packet")
				}
				readErr <- e
			}()
			if err := w.WritePacket(7, []byte("ok")); err != nil {
				t.Fatalf("write after clearing deadline failed: %v", err)
			}
			if err := <-readErr; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestWriterDeadlineLongTimeoutStallSynctest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, server := net.Pipe()
		defer client.Close()
		defer server.Close()

		var deadlineCalls int
		setter := &recordingDeadlineSetter{}
		w := NewWriter(server)
		// Wrap server's SetWriteDeadline so we count real calls AND forward them.
		w.SetWriteDeadlineSetter(deadlineFunc(func(dl time.Time) error {
			deadlineCalls++
			_ = setter.SetWriteDeadline(dl)
			return server.SetWriteDeadline(dl)
		}))
		if err := w.SetWriteTimeout(5 * time.Second); err != nil {
			t.Fatal(err)
		}

		// Drain 20 rapid writes over 200ms: only 1 SetWriteDeadline call.
		stopDrain := make(chan struct{})
		drainDone := make(chan struct{})
		go func() {
			defer close(drainDone)
			r := NewReader(client)
			for range 20 {
				if _, err := r.ReadPacket(); err != nil {
					return
				}
			}
			<-stopDrain
		}()

		for range 20 {
			if err := w.WritePacket(1, []byte("move")); err != nil {
				t.Fatal(err)
			}
			time.Sleep(10 * time.Millisecond)
		}
		if deadlineCalls != 1 {
			t.Fatalf("expected 1 SetWriteDeadline call across 20 writes in 200ms, got %d", deadlineCalls)
		}

		// Now peer stops reading: next write must time out at the armed 5s deadline.
		errCh := make(chan error, 1)
		go func() {
			errCh <- w.WritePacket(2, []byte("stalled"))
		}()
		time.Sleep(5 * time.Second)
		synctest.Wait()
		err := <-errCh
		var ne net.Error
		if !errors.As(err, &ne) || !ne.Timeout() {
			t.Fatalf("stalled long-timeout write got %v, want timeout", err)
		}
		close(stopDrain)
		<-drainDone
	})
}

type deadlineFunc func(time.Time) error

func (f deadlineFunc) SetWriteDeadline(t time.Time) error { return f(t) }

func TestWriterDeadlineEncryptedStreamAndErrorInvalidation(t *testing.T) {
	conn := &deadlineBufferConn{}
	secret := bytes.Repeat([]byte{0x42}, 16)
	_, cw, err := CipherStreams(bytes.NewReader(nil), conn, secret)
	if err != nil {
		t.Fatal(err)
	}
	w := NewWriter(cw)
	if err := w.SetWriteTimeout(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	for range 50 {
		if err := w.WritePacket(3, []byte("encrypted")); err != nil {
			t.Fatal(err)
		}
	}
	if conn.count() != 1 {
		t.Fatalf("encrypted Writer SetWriteDeadline calls = %d, want 1", conn.count())
	}

	// Simulate write error: deadline cache must invalidate and re-arm next write.
	conn.failNextWrite = errors.New("transient write failure")
	if err := w.WritePacket(3, []byte("fail")); err == nil {
		t.Fatal("expected write error")
	}
	if err := w.WritePacket(3, []byte("recover")); err != nil {
		t.Fatal(err)
	}
	if conn.count() != 2 {
		t.Fatalf("expected re-arm after write error: calls=%d want 2", conn.count())
	}
}

func TestWriterDeadlineConcurrentRace(t *testing.T) {
	conn := &deadlineBufferConn{}
	w := NewWriter(conn)
	if err := w.SetWriteTimeout(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Add(1)
		go func(id int32) {
			defer wg.Done()
			for range 50 {
				if err := w.WritePacket(id, []byte("payload")); err != nil {
					t.Error(err)
					return
				}
				if err := w.WriteBatch([]Packet{{ID: id, Data: []byte("a")}, {ID: id, Data: []byte("b")}}); err != nil {
					t.Error(err)
					return
				}
				if _, err := w.RefreshWriteDeadline(5 * time.Second); err != nil {
					t.Error(err)
					return
				}
			}
		}(int32(i))
	}
	wg.Wait()
	if err := w.ClearWriteDeadline(); err != nil {
		t.Fatal(err)
	}
}

func TestWriterSmallBatchUsesEmbeddedHeaderAndGrows(t *testing.T) {
	var sink batchSink
	w := NewWriter(&sink)
	small := []Packet{{ID: 1, Data: []byte("hello")}, {ID: 2, Data: []byte("world")}}
	if err := w.WriteBatch(small); err != nil {
		t.Fatal(err)
	}
	if w.batch != nil {
		t.Fatalf("small batch unexpectedly allocated w.batch (cap=%d)", cap(w.batch))
	}
	if len(sink.writes) != 1 {
		t.Fatalf("small batch writes=%v want 1 write", sink.writes)
	}

	// Medium batch (> 512B, <= 4096B) allocates 4 KiB rather than 64 KiB.
	med := []Packet{{ID: 3, Data: make([]byte, 600)}, {ID: 4, Data: make([]byte, 600)}}
	if err := w.WriteBatch(med); err != nil {
		t.Fatal(err)
	}
	if cap(w.batch) != initialBatchBufferSize {
		t.Fatalf("medium batch cap=%d want %d", cap(w.batch), initialBatchBufferSize)
	}

	// Decode all 4 packets and verify exact stream integrity.
	r := NewReader(&sink)
	for _, want := range append(small, med...) {
		got, err := r.ReadPacket()
		if err != nil || got.ID != want.ID || !bytes.Equal(got.Data, want.Data) {
			t.Fatalf("mismatch got id=%d len=%d err=%v, want id=%d len=%d", got.ID, len(got.Data), err, want.ID, len(want.Data))
		}
	}
}

func TestReaderBufferedSlabIsolationAndRace(t *testing.T) {
	var wire bytes.Buffer
	w := NewWriter(&wire)
	w.SetThreshold(256)

	const total = 400
	expected := make([]Packet, total)
	for i := range total {
		switch i % 4 {
		case 0: // empty payload
			expected[i] = Packet{ID: 0x0c}
		case 1: // small movement payload (slab-carved)
			b := bytes.Repeat([]byte{byte(i)}, 33)
			expected[i] = Packet{ID: 0x1e, Data: b}
		case 2: // compressed payload (> threshold)
			b := bytes.Repeat([]byte{byte(i), byte(i ^ 0x55)}, 200)
			expected[i] = Packet{ID: 0x15, Data: b}
		case 3: // medium uncompressed payload (> slab item max if threshold raised, here 120B slab)
			b := bytes.Repeat([]byte{byte(i + 7)}, 120)
			expected[i] = Packet{ID: 0x20, Data: b}
		}
		if err := w.WritePacket(expected[i].ID, expected[i].Data); err != nil {
			t.Fatal(err)
		}
	}

	r := NewReader(bytes.NewReader(wire.Bytes()))
	r.SetServerboundThreshold(256)
	r.EnableReadAhead()

	ch := make(chan Packet, 64)
	done := make(chan error, 1)
	go func() {
		defer close(done)
		idx := 0
		for got := range ch {
			want := expected[idx]
			if got.Data == nil {
				done <- errors.New("got nil Data; want non-nil slice")
				return
			}
			if got.ID != want.ID || !bytes.Equal(got.Data, want.Data) {
				done <- errors.New("packet data mismatch or corruption")
				return
			}
			// Appending to returned Data must never corrupt adjacent slab slices.
			_ = append(got.Data, 0xff, 0xee)
			idx++
		}
		if idx != total {
			done <- errors.New("missing packets")
		}
	}()

	for range total {
		p, err := r.ReadPacket()
		if err != nil {
			t.Fatal(err)
		}
		ch <- p
	}
	close(ch)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestPacketReaderAndBufferParity(t *testing.T) {
	var b Buffer
	b.VarInt(0)
	b.VarInt(127)
	b.VarInt(128)
	b.VarInt(16384)
	b.VarInt(-1)
	b.VarLong(0)
	b.VarLong(127)
	b.VarLong(1<<40 + 7)
	b.VarLong(-9999999999)
	b.Byte(0xfe)
	b.Bool(false)
	b.Bool(true)
	b.Short(-12345)
	b.UShort(54321)
	b.Int(-987654321)
	b.Long(0x0102030405060708)
	b.Float(-12.5)
	b.Double(12345.625)
	b.Position(-1234, -64, 5678)
	var uuid [16]byte
	for i := range uuid {
		uuid[i] = byte(i + 1)
	}
	b.UUID(uuid)
	b.String("")
	b.String("hello minecraft 26.2")
	b.VarInt(3)
	b.Raw([]byte{9, 8, 7})
	b.Bool(false)
	b.Bool(true)
	b.VarInt(777)
	// LpVec3 zero + non-zero with continuation VarInt
	b.Byte(0)
	b.Byte(0x07) // scale low bits=3, continuation bit=4
	b.Byte(0x11)
	b.Raw([]byte{0x22, 0x33, 0x44, 0x55})
	b.VarInt(2)

	r := NewPacketReader(b.Bytes())
	checkVarInt := func(want int32) {
		t.Helper()
		if got, err := r.VarInt(); err != nil || got != want {
			t.Fatalf("VarInt got %d err %v, want %d", got, err, want)
		}
	}
	checkVarInt(0)
	checkVarInt(127)
	checkVarInt(128)
	checkVarInt(16384)
	checkVarInt(-1)
	for _, want := range []int64{0, 127, 1<<40 + 7, -9999999999} {
		if got, err := r.VarLong(); err != nil || got != want {
			t.Fatalf("VarLong got %d err %v, want %d", got, err, want)
		}
	}
	if got, err := r.Byte(); err != nil || got != 0xfe {
		t.Fatalf("Byte got %x err %v", got, err)
	}
	if got, err := r.Bool(); err != nil || got {
		t.Fatalf("Bool false got %v err %v", got, err)
	}
	if got, err := r.Bool(); err != nil || !got {
		t.Fatalf("Bool true got %v err %v", got, err)
	}
	if got, err := r.Short(); err != nil || got != -12345 {
		t.Fatalf("Short got %d err %v", got, err)
	}
	if got, err := r.UShort(); err != nil || got != 54321 {
		t.Fatalf("UShort got %d err %v", got, err)
	}
	if got, err := r.Int(); err != nil || got != -987654321 {
		t.Fatalf("Int got %d err %v", got, err)
	}
	if got, err := r.Long(); err != nil || got != 0x0102030405060708 {
		t.Fatalf("Long got %x err %v", got, err)
	}
	if got, err := r.Float(); err != nil || got != -12.5 {
		t.Fatalf("Float got %v err %v", got, err)
	}
	if got, err := r.Double(); err != nil || got != 12345.625 {
		t.Fatalf("Double got %v err %v", got, err)
	}
	if x, y, z, err := r.Position(); err != nil || x != -1234 || y != -64 || z != 5678 {
		t.Fatalf("Position got %d,%d,%d err %v", x, y, z, err)
	}
	if got, err := r.UUID(); err != nil || got != uuid {
		t.Fatalf("UUID got %x err %v", got, err)
	}
	if got, err := r.String(); err != nil || got != "" {
		t.Fatalf("empty String got %q err %v", got, err)
	}
	if got, err := r.String(); err != nil || got != "hello minecraft 26.2" {
		t.Fatalf("String got %q err %v", got, err)
	}
	if got, err := r.ByteArray(); err != nil || !bytes.Equal(got, []byte{9, 8, 7}) {
		t.Fatalf("ByteArray got %x err %v", got, err)
	}
	if _, ok, err := r.OptionalVarInt(); err != nil || ok {
		t.Fatalf("OptionalVarInt absent got ok=%v err=%v", ok, err)
	}
	if v, ok, err := r.OptionalVarInt(); err != nil || !ok || v != 777 {
		t.Fatalf("OptionalVarInt present got %d %v %v", v, ok, err)
	}
	if x, y, z, err := r.ReadLpVec3(); err != nil || x != 0 || y != 0 || z != 0 {
		t.Fatalf("LpVec3 zero got %v,%v,%v err %v", x, y, z, err)
	}
	if _, _, _, err := r.ReadLpVec3(); err != nil {
		t.Fatalf("LpVec3 non-zero err %v", err)
	}
	if r.Remaining() != 0 {
		t.Fatalf("remaining=%d want 0", r.Remaining())
	}

	// Exact EOF vs ErrUnexpectedEOF checks.
	if _, err := NewPacketReader(nil).Double(); !errors.Is(err, io.EOF) {
		t.Fatalf("empty Double err=%v want EOF", err)
	}
	if _, err := NewPacketReader([]byte{1, 2, 3}).Double(); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("short Double err=%v want ErrUnexpectedEOF", err)
	}
	if _, err := NewPacketReader([]byte{5, 'a', 'b'}).String(); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("short String err=%v want ErrUnexpectedEOF", err)
	}
	if _, err := NewPacketReader([]byte{5}).String(); !errors.Is(err, io.EOF) {
		t.Fatalf("empty String body err=%v want EOF", err)
	}
	if _, err := NewPacketReader([]byte{0x80, 0x80, 0x80, 0x80, 0x80}).VarInt(); !errors.Is(err, ErrVarIntTooBig) {
		t.Fatalf("oversize VarInt err=%v want ErrVarIntTooBig", err)
	}
	if _, err := NewPacketReader([]byte{2}).Bool(); !errors.Is(err, ErrBoolInvalid) {
		t.Fatalf("invalid Bool err=%v want ErrBoolInvalid", err)
	}
}
