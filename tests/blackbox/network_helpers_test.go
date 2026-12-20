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
