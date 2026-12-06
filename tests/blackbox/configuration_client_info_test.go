package blackbox

import (
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestLateConfigurationClientDistanceWireParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			c, pr, pw := loginStart(t, target.addr, "LateView")
			defer c.Close()
			readLoginSuccess(t, pr, pw, target.addr)
			write := func(id int32, body []byte) {
				t.Helper()
				if err := pw.WritePacket(id, body); err != nil {
					t.Fatalf("write packet %#x: %v", id, err)
				}
			}
			write(server.IDLoginAcknowledged, nil)
			write(server.IDConfigClientInformation, clientInformationBody(2))
			scanConfigForKnownPacks(t, target.addr, pr)
			write(server.IDConfigKnownPacks, []byte{0})
			for {
				p, err := pr.ReadPacket()
				if err != nil {
					t.Fatalf("waiting for Finish Configuration: %v", err)
				}
				if p.ID == server.IDConfigFinish {
					break
				}
			}
			// The newest settings travel in the configuration state with the
			// same connection's finish acknowledgement directly behind them.
			write(server.IDConfigClientInformation, clientInformationBody(3))
			write(server.IDConfigFinishAck, nil)

			// Bound a stalled transfer without imposing a cold-window speed target.
			if err := c.SetDeadline(time.Now().Add(45 * time.Second)); err != nil {
				t.Fatal(err)
			}
			var center [2]int32
			haveCenter := false
			columns := map[[2]int32]bool{}
			for {
				p, err := pr.ReadPacket()
				if err != nil {
					t.Fatalf("initial window delivered %d of 81 columns: %v", len(columns), err)
				}
				r := protocol.NewPacketReader(p.Data)
				switch p.ID {
				case server.IDPlayJoinGame:
					write(server.IDPlayPlayerLoadedSB, nil)
				case server.IDPlayKeepAliveCB:
					write(server.IDPlayKeepAliveSB, p.Data)
				case server.IDPlayDisconnect:
					t.Fatalf("disconnected during initial window: %s", chatTextBlackbox(t, p.Data))
				case server.IDPlaySyncPos:
					id, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					write(server.IDPlayTeleportConfirmSB, protocol.AppendVarInt(nil, id))
				case server.IDPlaySetCenterChunk:
					x, xErr := r.VarInt()
					z, zErr := r.VarInt()
					if xErr != nil || zErr != nil || r.Remaining() != 0 || haveCenter && center != [2]int32{x, z} {
						t.Fatalf("invalid or changed chunk center: %x", p.Data)
					}
					center, haveCenter = [2]int32{x, z}, true
				case server.IDPlayChunkData:
					x, xErr := r.Int()
					z, zErr := r.Int()
					col := [2]int32{x, z}
					if xErr != nil || zErr != nil || !haveCenter || columns[col] {
						t.Fatalf("invalid or duplicate column %v", col)
					}
					if dx, dz := x-center[0], z-center[1]; dx < -4 || dx > 4 || dz < -4 || dz > 4 {
						t.Fatalf("column %v outside the 9-by-9 window around %v", col, center)
					}
					columns[col] = true
				case server.IDPlayChunkBatchDone:
					if err := ackChunkBatch(pw); err != nil {
						t.Fatal(err)
					}
					if len(columns) == 81 {
						t.Logf("received all 81 columns around %v", center)
						return
					}
				}
			}
		})
	}
}
