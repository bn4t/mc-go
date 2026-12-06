package blackbox

import (
	"errors"
	"os"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestChunkThrottleWhileFrozenParity(t *testing.T) {
	const name = "FrozenChunks"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			conn, reader, writer := joinPlayQuiet(t, target.addr, name)
			defer conn.Close()
			sendClientInfo(t, writer, 3)
			if err := conn.SetDeadline(time.Now().Add(45 * time.Second)); err != nil {
				t.Fatal(err)
			}
			peer := playSession{conn: conn, pr: reader, pw: writer}
			// The opening receipt establishes that no acknowledgement is
			// necessary for the first nine columns.
			for {
				p, err := reader.ReadPacket()
				if err != nil {
					t.Fatalf("missing opening chunk batch: %v", err)
				}
				if p.ID == server.IDPlayChunkBatchDone {
					if len(p.Data) != 1 || p.Data[0] != 9 {
						t.Fatalf("opening chunk batch body %x, want 09", p.Data)
					}
					break
				}
				answerLiveness(t, peer, p)
			}
			sendCommand(t, writer, "tick freeze")
			readUntil(t, target.addr, peer, func(p protocol.Packet) bool {
				return p.ID == server.IDPlayTickingState && len(p.Data) == 5 && p.Data[4] == 1
			})

			var ack protocol.Buffer
			ack.Float(1)
			if err := writer.WritePacket(server.IDPlayChunkBatchRecvSB, ack.Bytes()); err != nil {
				t.Fatal(err)
			}
			if err := conn.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
				t.Fatal(err)
			}
			var chunks, batches int
			for {
				p, err := reader.ReadPacket()
				if err != nil {
					if !errors.Is(err, os.ErrDeadlineExceeded) || chunks != 10 || batches != 10 {
						t.Fatalf("frozen chunk stream after %d columns and %d batches: %v", chunks, batches, err)
					}
					break
				}
				switch p.ID {
				case server.IDPlayChunkData:
					chunks++
				case server.IDPlayChunkBatchDone:
					batches++
					if len(p.Data) != 1 || p.Data[0] != 1 || batches > 10 {
						t.Fatalf("batch %d body %x, want one column and ten batches maximum", batches, p.Data)
					}
					if batches == 10 {
						if err := conn.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
							t.Fatal(err)
						}
					}
				case server.IDPlayKeepAliveCB:
					answerLiveness(t, peer, p)
				}
			}
		})
	}
}
