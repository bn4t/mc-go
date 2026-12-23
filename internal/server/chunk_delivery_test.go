package server

import (
	"bytes"
	"errors"
	"io"
	"testing"
	"testing/synctest"
	"time"

	"mc-go/internal/protocol"
)

type chunkWriteProbe struct {
	io.Writer
	calls int
}

func (w *chunkWriteProbe) Write(p []byte) (int, error) {
	w.calls++
	return w.Writer.Write(p)
}

func startChunkDelivery(t *testing.T, sess *Session) *chunkFuture {
	t.Helper()
	ids := sess.ids()
	if err := sess.writePacket(sendPkt{id: ids.PlayChunkBatchStart, chunkStart: true}); err != nil {
		t.Fatal(err)
	}
	f := &chunkFuture{done: make(chan struct{})}
	if err := sess.writeChunkFuture(ids.PlayChunkData, f); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestChunkBatchWaitsForReadyColumns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sess, client := outboundPipe(t, &Server{}, false)
		w := &chunkWriteProbe{Writer: sess.conn}
		sess.pw = protocol.NewWriter(w)
		sess.setWriteThreshold(256)
		sess.wg.Add(1)
		go sess.writeLoop()
		ids := sess.ids()
		f := startChunkDelivery(t, sess)
		if err := sess.write(ids.PlayChunkBatchDone, []byte{1}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if w.calls != 0 || len(sess.sendCh) != 0 {
			t.Fatalf("before encoder release: %d writes, %d queued", w.calls, len(sess.sendCh))
		}
		body := bytes.Repeat([]byte{37}, 8192)
		f.complete(body, nil)
		synctest.Wait()
		if n, charge := outboundPending(sess); n != 3 || charge != int64(len(body)+4) || w.calls != 1 {
			t.Fatalf("active write: %d packets, %d bytes, %d writes", n, charge, w.calls)
		}
		// net.Pipe returns up to one underlying write per read.
		var raw [512]byte
		n, err := client.Read(raw[:])
		if err != nil {
			t.Fatal(err)
		}
		r := protocol.NewReader(bytes.NewReader(raw[:n]))
		r.SetThreshold(256)
		var packets []protocol.Packet
		for range 3 {
			p, err := r.ReadPacket()
			if err != nil {
				t.Fatal(err)
			}
			packets = append(packets, p)
		}
		assertPumpBatch(t, packets, 1)
		if !bytes.Equal(packets[1].Data, body) {
			t.Fatal("compressed column changed")
		}
		synctest.Wait()
		if n, charge := outboundPending(sess); n != 0 || charge != 0 || w.calls != 1 {
			t.Fatalf("after delivery: %d packets, %d bytes, %d writes", n, charge, w.calls)
		}
	})
}

func TestChunkBatchInterruptionPreservesReceipts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sess, client := outboundPipe(t, &Server{}, true)
		f := startChunkDelivery(t, sess)
		ids := sess.ids()
		receipt := make(chan struct{})
		if err := sess.writePacket(sendPkt{id: ids.PlayKeepAliveCB, data: make([]byte, 8), delivered: receipt}); err != nil {
			t.Fatal(err)
		}
		if err := sess.write(ids.PlayChunkBatchDone, []byte{1}); err != nil {
			t.Fatal(err)
		}
		f.complete([]byte{9}, nil)
		r := protocol.NewReader(client)
		for i, id := range []int32{ids.PlayChunkBatchStart, ids.PlayChunkData, ids.PlayKeepAliveCB, ids.PlayChunkBatchDone} {
			p, err := r.ReadPacket()
			if err != nil || p.ID != id {
				t.Fatalf("packet %d: got %#x, want %#x, error %v", i, p.ID, id, err)
			}
			synctest.Wait()
			select {
			case <-receipt:
				if i < 2 {
					t.Fatal("keepalive receipt before write")
				}
			default:
				if i >= 2 {
					t.Fatal("missing keepalive receipt")
				}
			}
		}
	})
}

func TestChunkBatchCancellationRetiresCharges(t *testing.T) {
	for _, kind := range []string{"encoder", "disconnect", "deadline", "budget"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				sess, _ := outboundPipe(t, &Server{OutboundByteLimit: 64}, true)
				f := startChunkDelivery(t, sess)
				if err := sess.write(sess.ids().PlayChunkBatchDone, []byte{1}); err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				switch kind {
				case "encoder":
					f.complete(nil, io.ErrUnexpectedEOF)
				case "disconnect":
					sess.closeQueue()
				case "deadline":
					f.complete([]byte{9}, nil)
					time.Sleep(defaultWriteTimeout + time.Second)
				case "budget":
					f.complete(make([]byte, 60), nil)
					synctest.Wait()
					if err := sess.write(sess.ids().PlayKeepAliveCB, make([]byte, 8)); !errors.Is(err, ErrOutboundLimit) {
						t.Fatalf("budget error = %v", err)
					}
				}
				synctest.Wait()
				if n, b := outboundPending(sess); n != 0 || b != 0 || !f.retired || f.data != nil || !sess.gone() {
					t.Fatalf("retained %d packets, %d bytes, retired=%t gone=%t", n, b, f.retired, sess.gone())
				}
			})
		})
	}
}
