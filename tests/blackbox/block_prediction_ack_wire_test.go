package blackbox

import (
	"bytes"
	"os"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestBlockPredictionAckWireParity(t *testing.T) {
	if os.Getenv(targetProp) != "" {
		t.Skipf("%s mode: the batch fixture sets both compression thresholds", targetProp)
	}
	const name = "BlockAckProbe"
	const threshold = 256
	targets := requireBlackboxFiles(t, map[string]string{"network-compression-threshold": "256", "view-distance": "3"},
		map[string]string{"ops.json": opsJSONFor(name)}, func(s *server.Server) {
			s.NetworkCompressionThreshold = threshold
		})
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			conn, reader, writer := joinPlayQuietView(t, target.addr, name, 2)
			defer conn.Close()
			awaitPlayReadyBlackbox(t, target.name, conn, reader, writer)
			if err := conn.SetDeadline(time.Now().Add(25 * time.Second)); err != nil {
				t.Fatal(err)
			}
			next := func(id int32) []byte {
				t.Helper()
				for {
					p, err := reader.ReadPacket()
					if err != nil {
						t.Fatalf("waiting for %#x: %v", id, err)
					}
					switch p.ID {
					case id:
						return p.Data
					case server.IDPlayKeepAliveCB:
						if err := writer.WritePacket(server.IDPlayKeepAliveSB, p.Data); err != nil {
							t.Fatal(err)
						}
					case server.IDPlayDisconnect:
						t.Fatalf("unexpected disconnect while waiting for %#x: %x", id, p.Data)
					}
				}
			}
			sendCommand(t, writer, "tick rate 2")
			tickingState := []byte{0x40, 0, 0, 0, 0}
			for !bytes.Equal(next(server.LatestVersion().IDs.PlayTickingState), tickingState) {
				// Consume any join-time state before sending the batch.
			}
			use := func(sequence int32) []byte {
				var b protocol.Buffer
				b.VarInt(0)
				b.VarInt(sequence)
				b.Float(0)
				b.Float(0)
				return b.Bytes()
			}
			action := func(kind, sequence int32) []byte {
				var b protocol.Buffer
				b.VarInt(kind)
				b.Position(0, -61, 0)
				b.Byte(1)
				b.VarInt(sequence)
				return b.Bytes()
			}
			var combined bytes.Buffer
			batch := protocol.NewWriter(&combined)
			batch.SetThreshold(threshold)
			for _, sample := range []struct {
				id   int32
				body []byte
			}{
				{server.IDPlayUseItemSB, use(27)},
				{server.IDPlayPlayerActionSB, action(1, 300)},
				{server.IDPlayUseItemSB, use(12)},
				{server.IDPlayPlayerActionSB, action(4, 512)},
			} {
				if err := batch.WritePacket(sample.id, sample.body); err != nil {
					t.Fatal(err)
				}
			}
			wantAck := func(want []byte) {
				t.Helper()
				if got := next(server.IDPlayBlockChangedAck); !bytes.Equal(got, want) {
					t.Fatalf("block prediction acknowledgement %x, want %x", got, want)
				}
			}
			// The ticking-state packet announces the new rate, but it
			// can arrive partway through a connection tick. Observe one
			// complete prediction first, then send the prepared frames.
			if err := writer.WritePacket(server.IDPlayUseItemSB, use(17)); err != nil {
				t.Fatal(err)
			}
			wantAck([]byte{17})
			if n, err := conn.Write(combined.Bytes()); err != nil || n != combined.Len() {
				t.Fatalf("prediction batch: %d of %d bytes: %v", n, combined.Len(), err)
			}
			wantAck([]byte{0xac, 2})
			if err := writer.WritePacket(server.IDPlayUseItemSB, use(3)); err != nil {
				t.Fatal(err)
			}
			wantAck([]byte{3})
			if err := writer.WritePacket(server.IDPlayUseItemSB, use(-1)); err != nil {
				t.Fatal(err)
			}
			if err := writer.WritePacket(server.IDPlayUseItemSB, use(5)); err != nil {
				t.Fatal(err)
			}
			wantAck([]byte{5})
		})
	}
}
