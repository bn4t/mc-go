package blackbox

import (
	"net"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func confirmLoadedBlackbox(t *testing.T, c net.Conn, pr *protocol.Reader, pw *protocol.Writer, id int32) {
	t.Helper()
	x, y, z := waitTeleportBlackbox(t, c, pr, pw, id)
	if err := sendMovePosRot(pw, x, y, z); err != nil {
		t.Fatal(err)
	}
	if err := pw.WritePacket(server.IDPlayPlayerLoadedSB, nil); err != nil {
		t.Fatal(err)
	}
}

// waitTeleportBlackbox confirms synchronization packets through want. Reads
// have a single outer deadline: a timeout aborts the framed stream rather than
// retrying after an unknown amount of a frame was consumed.
func waitTeleportBlackbox(t *testing.T, c net.Conn, pr *protocol.Reader, pw *protocol.Writer, want int32) (x, y, z float64) {
	t.Helper()
	_ = c.SetDeadline(time.Now().Add(30 * time.Second))
	defer c.SetDeadline(time.Time{})
	for {
		p, err := pr.ReadPacket()
		if err != nil {
			t.Fatalf("waiting for teleport %d: %v", want, err)
		}
		switch p.ID {
		case server.IDPlayKeepAliveCB:
			if err := pw.WritePacket(server.IDPlayKeepAliveSB, p.Data); err != nil {
				t.Fatal(err)
			}
		case server.IDPlayChunkBatchDone:
			if err := ackChunkBatch(pw); err != nil {
				t.Fatal(err)
			}
		case server.IDPlayDisconnect:
			t.Fatalf("disconnected while waiting for teleport %d: %x", want, p.Data)
		case server.IDPlaySyncPos:
			r := protocol.NewPacketReader(p.Data)
			id, err := r.VarInt()
			if err != nil {
				t.Fatal(err)
			}
			var ack protocol.Buffer
			ack.VarInt(id)
			if err := pw.WritePacket(server.IDPlayTeleportConfirmSB, ack.Bytes()); err != nil {
				t.Fatal(err)
			}
			if id != want {
				continue
			}
			if x, err = r.Double(); err != nil {
				t.Fatal(err)
			}
			if y, err = r.Double(); err != nil {
				t.Fatal(err)
			}
			if z, err = r.Double(); err != nil {
				t.Fatal(err)
			}
			return x, y, z
		}
	}
}

func joinTrackedWalker(t *testing.T, addr string, setup ...string) (*protocol.Writer, int32, *chatSink, *chatSink) {
	t.Helper()
	c, r, w, eid := joinPlayEid(t, addr, "Walker")
	t.Cleanup(func() { c.Close() })
	confirmLoadedBlackbox(t, c, r, w, 1)
	setupPlayerTickBarrierBB(t, w)
	sendCommand(t, w, "gamemode adventure @s")
	for _, cmd := range setup {
		sendCommand(t, w, cmd)
	}
	sendCommand(t, w, "tp @s 2.5 -60 0.5")
	waitTeleportBlackbox(t, c, r, w, 2)
	sink := newChatSinkTP(r, w)
	pc, pr, pw := joinPlayBlackboxView(t, addr, "Watcher", 2)
	t.Cleanup(func() { pc.Close() })
	confirmLoadedBlackbox(t, pc, pr, pw, 1)
	sendCommand(t, pw, "tp @s 5 -60 3")
	// The watcher may spawn in another chunk. Report the absolute
	// destination after confirmation so tracking follows the teleport.
	x, y, z := waitTeleportBlackbox(t, pc, pr, pw, 2)
	if err := sendMovePosRot(pw, x, y, z); err != nil {
		t.Fatal(err)
	}
	peer := newChatSinkTP(pr, pw)
	return w, eid, sink, peer
}

func sendFallMove(t *testing.T, w *protocol.Writer, x, y float64, ground bool) {
	t.Helper()
	var b protocol.Buffer
	b.Double(x)
	b.Double(y)
	b.Double(.5)
	b.Bool(ground)
	if err := w.WritePacket(server.IDPlayMovePosSB, b.Bytes()); err != nil {
		t.Fatal(err)
	}
}

// Answer the opening teleport and send a status packet after the
// first chunk batch. Retain every spawn and equipment packet even if
// it arrives before either receipt.
func initialTrackingReader(t *testing.T, pr *protocol.Reader, pw *protocol.Writer) func() (protocol.Packet, error) {
	started := false
	return func() (protocol.Packet, error) {
		t.Helper()
		p, err := pr.ReadPacket()
		if err != nil {
			return p, err
		}
		switch p.ID {
		case server.IDPlaySyncPos:
			id, err := protocol.NewPacketReader(p.Data).VarInt()
			if err != nil {
				t.Fatal(err)
			}
			err = pw.WritePacket(server.IDPlayTeleportConfirmSB, protocol.AppendVarInt(nil, id))
			if err != nil {
				t.Fatal(err)
			}
		case server.IDPlayChunkBatchDone:
			if err := ackChunkBatch(pw); err != nil {
				t.Fatal(err)
			}
			if !started {
				started = true
				if err := pw.WritePacket(server.IDPlayMoveStatusSB, []byte{1}); err != nil {
					t.Fatal(err)
				}
			}
		}
		return p, nil
	}
}
