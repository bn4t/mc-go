package blackbox

import (
	"bytes"
	"errors"
	"os"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestChunkBatchRepeatedAcknowledgementsWireParity(t *testing.T) {
	const account = "ChunkCredit"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(account)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			conn, reader, writer := joinPlayQuiet(t, target.addr, account)
			defer conn.Close()
			if err := conn.SetWriteDeadline(time.Now().Add(45 * time.Second)); err != nil {
				t.Fatal(err)
			}
			sendClientInfo(t, writer, 3)
			peer := playSession{conn: conn, pr: reader, pw: writer}
			acknowledge := func(rate float32) {
				t.Helper()
				var body protocol.Buffer
				body.Float(rate)
				if err := writer.WritePacket(server.IDPlayChunkBatchRecvSB, body.Bytes()); err != nil {
					t.Fatal(err)
				}
			}
			var batches int
			var active bool
			var columns int
			read := func(budget time.Duration) error {
				t.Helper()
				if err := conn.SetReadDeadline(time.Now().Add(budget)); err != nil {
					t.Fatal(err)
				}
				for {
					p, err := reader.ReadPacket()
					if err != nil {
						return err
					}
					switch p.ID {
					case server.IDPlayChunkBatchStart:
						if active || len(p.Data) != 0 {
							t.Fatalf("unexpected batch opening body %x", p.Data)
						}
						active = true
						columns = 0
					case server.IDPlayChunkData:
						if !active {
							t.Fatal("chunk arrived outside a batch")
						}
						columns++
					case server.IDPlayChunkBatchDone:
						want := 1
						if batches == 0 {
							want = 9
						}
						if !active || columns != want || len(p.Data) != 1 || p.Data[0] != byte(want) {
							t.Fatalf("batch %d completed after %d columns with body %x, want %d", batches, columns, p.Data, want)
						}
						active = false
						batches++
						return nil
					default:
						answerLiveness(t, peer, p)
					}
				}
			}
			for batches < 13 {
				if err := read(5 * time.Second); err != nil {
					t.Fatalf("batch %d did not arrive: %v", batches, err)
				}
				if batches == 1 || batches == 4 || batches == 7 {
					acknowledge(1)
				}
			}
			if err := read(time.Second); !errors.Is(err, os.ErrDeadlineExceeded) || active || batches != 13 {
				t.Fatalf("received more than the opening batch and twelve funded batches: %d, active %v, error %v", batches, active, err)
			}
			acknowledge(1)
			if err := read(5 * time.Second); err != nil {
				t.Fatalf("acknowledgement did not release one more batch: %v", err)
			}
			if err := read(time.Second); !errors.Is(err, os.ErrDeadlineExceeded) || active || batches != 14 {
				t.Fatalf("one acknowledgement released more than one batch: %d, active %v, error %v", batches, active, err)
			}
			if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
				t.Fatal(err)
			}
			sendCommand(t, writer, "tick rate 5")
			for {
				p, err := reader.ReadPacket()
				if err != nil {
					t.Fatalf("waiting for five-tick rate: %v", err)
				}
				if p.ID == server.IDPlayTickingState && bytes.Equal(p.Data, []byte{0x40, 0xa0, 0, 0, 0}) {
					break
				}
				if p.ID == server.IDPlayChunkBatchStart || p.ID == server.IDPlayChunkBatchDone {
					t.Fatalf("a batch arrived without acknowledgement while changing the server rate: %#x %x", p.ID, p.Data)
				}
				answerLiveness(t, peer, p)
			}
			acknowledge(.25)
			if err := read(400 * time.Millisecond); !errors.Is(err, os.ErrDeadlineExceeded) || active || batches != 14 {
				t.Fatalf("fractional acknowledgement sent a batch before its chunk quota filled: %d, active %v, error %v", batches, active, err)
			}
			if err := read(4 * time.Second); err != nil || batches != 15 {
				t.Fatalf("fractional acknowledgement failed to release the next batch: %d, error %v", batches, err)
			}
			if err := read(time.Second); !errors.Is(err, os.ErrDeadlineExceeded) || active || batches != 15 {
				t.Fatalf("fractional acknowledgement released more than one batch: %d, active %v, error %v", batches, active, err)
			}
		})
	}
}
