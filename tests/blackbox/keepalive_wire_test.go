package blackbox

import (
	"bytes"
	"context"
	"errors"
	"io"
	"syscall"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestPlayKeepAliveReplyBodyParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()

	for _, target := range []struct{ name, address string }{
		{"vanilla", targets.vanilla},
		{"mc-go", targets.mcgo},
	} {
		t.Run(target.name, func(t *testing.T) {
			peer, err := conformance.OpenPlay(t.Context(), conformance.Config{
				Endpoint: target.address, Protocol: server.ProtocolVersion, Username: "KeepAliveWire",
				Timeout: 25 * time.Second,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			challenge, err := peer.WaitPacket(t.Context(), func(p conformance.Packet) bool {
				return p.ID == server.IDPlayKeepAliveCB
			})
			if err != nil {
				t.Fatalf("waiting for keepalive challenge and valid echo: %v", err)
			}
			// WaitPacket already sent the normal eight-byte echo. The
			// second echo should fail the frame decoder before ID matching.
			if err := peer.SendPacket(server.IDPlayKeepAliveSB, append(challenge.Data, 0)); err != nil {
				t.Fatal(err)
			}

			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			disconnect, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
				return p.ID == server.IDPlayDisconnect
			})
			if err != nil {
				t.Fatalf("waiting for Play Disconnect: %v", err)
			}
			reason := assertPlayDecodeDisconnect(t, ctx, peer, disconnect)
			assertCommonPacketDecodeDetail(t, reason, "play", "keep_alive", "ServerboundKeepAlivePacket", 1)
		})
	}
}

func assertPlayDecodeDisconnect(t *testing.T, ctx context.Context, peer *conformance.PlayClient, disconnect conformance.Packet) map[string]any {
	t.Helper()
	if disconnect.ID != server.IDPlayDisconnect {
		t.Fatalf("want Play Disconnect, got packet %#x", disconnect.ID)
	}
	payload := bytes.NewReader(disconnect.Data)
	root, err := nbt.ReadUnnamed(payload)
	reason, _ := root.(map[string]any)
	if err != nil || payload.Len() != 0 || reason["translate"] != "disconnect.genericReason" {
		t.Fatalf("invalid Play Disconnect reason: %#v, %v", root, err)
	}
	if packet, err := peer.ReadPacket(ctx); !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
		t.Fatalf("want close after Play Disconnect, got packet %#x, %v", packet.ID, err)
	}
	return reason
}

func TestPlayKeepAliveWrongChallengeParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()

	for _, target := range []struct{ name, address string }{
		{"vanilla", targets.vanilla},
		{"mc-go", targets.mcgo},
	} {
		t.Run(target.name, func(t *testing.T) {
			peer := joinPlayOp(t, target.address, "KeepAliveID")
			defer peer.conn.Close()
			if err := peer.conn.SetDeadline(time.Now().Add(24 * time.Second)); err != nil {
				t.Fatal(err)
			}
			challenge := readUntilFirstKeepAlive(t, peer)
			var wrong protocol.Buffer
			wrong.Long(^challenge)
			if err := peer.pw.WritePacket(server.IDPlayKeepAliveSB, wrong.Bytes()); err != nil {
				t.Fatal(err)
			}
			if err := peer.conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
				t.Fatal(err)
			}
			packet := readUntil(t, target.address, peer, func(packet protocol.Packet) bool {
				return packet.ID == server.IDPlayDisconnect
			})
			assertPlayKeepAliveTimeout(t, peer, packet)
		})
	}
}

func TestPlayKeepAlivePendingTimeoutParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()

	for _, target := range []struct{ name, address string }{
		{"vanilla", targets.vanilla},
		{"mc-go", targets.mcgo},
	} {
		t.Run(target.name, func(t *testing.T) {
			peer := joinPlayOp(t, target.address, "KeepAliveIdle")
			defer peer.conn.Close()
			if err := peer.conn.SetDeadline(time.Now().Add(24 * time.Second)); err != nil {
				t.Fatal(err)
			}
			readUntilFirstKeepAlive(t, peer)
			started := time.Now()
			if err := peer.conn.SetDeadline(started.Add(22 * time.Second)); err != nil {
				t.Fatal(err)
			}
			// Keep the connection active with successful Play pings, while
			// deliberately withholding the one Keep Alive echo.
			done := make(chan struct{})
			defer close(done)
			var ping protocol.Buffer
			ping.Long(1234)
			go func() {
				ticker := time.NewTicker(2 * time.Second)
				defer ticker.Stop()
				for {
					select {
					case <-done:
						return
					case <-ticker.C:
						if err := peer.pw.WritePacket(server.IDPlayPingRequestSB, ping.Bytes()); err != nil {
							return
						}
					}
				}
			}()
			pongs := 0
			for {
				packet, err := peer.pr.ReadPacket()
				if err != nil {
					t.Fatalf("waiting for keepalive timeout: %v", err)
				}
				switch packet.ID {
				case server.IDPlayKeepAliveCB:
					t.Fatal("received a second challenge before answering the first")
				case server.IDPlayPongResponseCB:
					if !bytes.Equal(packet.Data, ping.Bytes()) {
						t.Fatalf("unexpected Play Pong body: %x", packet.Data)
					}
					pongs++
				case server.IDPlayDisconnect:
					if elapsed := time.Since(started); elapsed < 12*time.Second || pongs < 2 {
						t.Fatalf("timed out after %v with %d successful Play pings", elapsed, pongs)
					}
					assertPlayKeepAliveTimeout(t, peer, packet)
					return
				default:
					answerLiveness(t, peer, packet)
				}
			}
		})
	}
}

func readUntilFirstKeepAlive(t *testing.T, peer playSession) int64 {
	t.Helper()
	for {
		packet, err := peer.pr.ReadPacket()
		if err != nil {
			t.Fatalf("waiting for outstanding heartbeat: %v", err)
		}
		if packet.ID == server.IDPlayKeepAliveCB {
			challenge, err := protocol.NewPacketReader(packet.Data).Long()
			if err != nil {
				t.Fatal(err)
			}
			return challenge
		}
		answerLiveness(t, peer, packet)
	}
}

func assertPlayKeepAliveTimeout(t *testing.T, peer playSession, packet protocol.Packet) {
	t.Helper()
	payload := bytes.NewReader(packet.Data)
	root, err := nbt.ReadUnnamed(payload)
	reason, _ := root.(map[string]any)
	if err != nil || payload.Len() != 0 || reason["translate"] != "disconnect.timeout" {
		t.Fatalf("want keepalive timeout component, got %#v, %v", root, err)
	}
	if packet, err := peer.pr.ReadPacket(); !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
		t.Fatalf("want close after Play Disconnect, got packet %#x, %v", packet.ID, err)
	}
}

func TestConfigurationKeepAliveParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()
	for _, target := range []struct{ name, address string }{
		{"vanilla", targets.vanilla},
		{"mc-go", targets.mcgo},
	} {
		t.Run(target.name, func(t *testing.T) {
			conn, reader, writer := loginStart(t, target.address, "ConfigHeartbeat")
			defer conn.Close()
			readLoginSuccess(t, reader, writer, target.address)
			if err := writer.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
				t.Fatal(err)
			}
			scanConfigForKnownPacks(t, target.name, reader)
			echo := func(stage string) {
				if err := conn.SetDeadline(time.Now().Add(24 * time.Second)); err != nil {
					t.Fatal(err)
				}
				packet, err := reader.ReadPacket()
				if err != nil || packet.ID != server.IDConfigKeepAliveCB || len(packet.Data) != 8 {
					t.Fatalf("%s: want Configuration Keep Alive, got %#x, %d bytes, %v", stage, packet.ID, len(packet.Data), err)
				}
				if err := writer.WritePacket(server.IDConfigKeepAliveSB, packet.Data); err != nil {
					t.Fatal(err)
				}
			}
			echo("waiting for Known Packs")
			sendKnownPacks(t, writer, "99.9-test")
			for {
				packet, err := reader.ReadPacket()
				if err != nil {
					t.Fatalf("waiting for Finish Configuration: %v", err)
				}
				if packet.ID == server.IDConfigFinish {
					break
				}
			}
			if err := writer.WritePacket(server.IDConfigFinishAck, nil); err != nil {
				t.Fatal(err)
			}
			drainToJoinBlackbox(t, target.name, reader)
		})
	}
}

func TestPlayKeepAliveLatencySmoothingParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()
	const name = "LatencyWire"
	const hold = 800 * time.Millisecond
	for _, target := range []struct{ name, address string }{
		{"vanilla", targets.vanilla},
		{"mc-go", targets.mcgo},
	} {
		t.Run(target.name, func(t *testing.T) {
			peer := joinPlayOp(t, target.address, name)
			defer peer.conn.Close()
			if err := peer.conn.SetDeadline(time.Now().Add(40 * time.Second)); err != nil {
				t.Fatal(err)
			}
			challenge := readUntilFirstKeepAlive(t, peer)
			time.Sleep(hold)
			var echo protocol.Buffer
			echo.Long(challenge)
			if err := peer.pw.WritePacket(server.IDPlayKeepAliveSB, echo.Bytes()); err != nil {
				t.Fatal(err)
			}
			uuid := offlineUUIDBlackbox(name)
			packet := readUntil(t, target.address, peer, func(packet protocol.Packet) bool {
				id, ms, ok := latencyRow(packet)
				return ok && id == uuid && ms > 0
			})
			_, ms, _ := latencyRow(packet)
			// The first sample contributes one quarter of the delayed
			// round trip. Allow for socket and JVM scheduling jitter.
			if ms < 130 || ms > 420 {
				t.Fatalf("latency = %d ms after an %v controlled delay, want a smoothed sample", ms, hold)
			}
		})
	}
}

func TestPlayLatencyBroadcastCadenceParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()
	for _, target := range []struct{ name, address string }{
		{"vanilla", targets.vanilla},
		{"mc-go", targets.mcgo},
	} {
		t.Run(target.name, func(t *testing.T) {
			const subjectName = "ZLatency"
			const observerName = "ALatency"
			conn, pr, pw := joinPlayBlackbox(t, target.address, subjectName)
			defer conn.Close()
			sendClientInformation(t, pw)
			// Configuration can finish before the player is visible. Wait for
			// the first player's admission before opening the second connection.
			awaitPlayReadyBlackbox(t, subjectName, conn, pr, pw)
			subject := playSession{conn: conn, pr: pr, pw: pw}
			ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
			defer cancel()
			observer, err := conformance.OpenPlay(ctx, conformance.Config{
				Endpoint: target.address, Protocol: server.ProtocolVersion,
				Username: observerName, Timeout: 45 * time.Second,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer observer.Close()
			type result struct {
				packet conformance.Packet
				err    error
			}
			observed := make(chan result, 1)
			go func() {
				// The 601-tick clock starts at boot, so a broadcast can also
				// arrive before the subject answers its first keep-alive. Compare
				// the first one that carries the subject's measured latency.
				packet, err := observer.WaitPacket(ctx, func(p conformance.Packet) bool {
					if p.ID != server.IDPlayPlayerInfoUpdate || len(p.Data) == 0 || p.Data[0] != 0x10 {
						return false
					}
					id := offlineUUIDBlackbox(subjectName)
					row := bytes.Index(p.Data, id[:])
					return row < 0 || row+16 >= len(p.Data) || p.Data[row+16] != 0
				})
				observed <- result{packet, err}
			}()
			deadline, _ := ctx.Deadline()
			if err := subject.conn.SetDeadline(deadline); err != nil {
				t.Fatal(err)
			}
			challenge := readUntilFirstKeepAlive(t, subject)
			time.Sleep(500 * time.Millisecond)
			var body protocol.Buffer
			body.Long(challenge)
			if err := subject.pw.WritePacket(server.IDPlayKeepAliveSB, body.Bytes()); err != nil {
				t.Fatal(err)
			}
			if err := subject.pw.WritePacket(server.IDPlayPingRequestSB, body.Bytes()); err != nil {
				t.Fatal(err)
			}
			isLatency := func(p protocol.Packet) bool {
				return p.ID == server.IDPlayPlayerInfoUpdate && len(p.Data) != 0 && p.Data[0] == 0x10
			}
			first := readUntil(t, target.address, subject, func(p protocol.Packet) bool {
				return isLatency(p) || p.ID == server.IDPlayPongResponseCB
			})
			if first.ID != server.IDPlayPongResponseCB || !bytes.Equal(first.Data, body.Bytes()) {
				t.Fatalf("expected the ping barrier before any latency update, got %#x", first.ID)
			}
			batch := readUntil(t, target.address, subject, isLatency)
			other := <-observed
			if other.err != nil || !bytes.Equal(batch.Data, other.packet.Data) {
				t.Fatalf("players received different latency packets: %x versus %x, %v", batch.Data, other.packet.Data, other.err)
			}
			reader := protocol.NewPacketReader(batch.Data[1:])
			count, err := reader.VarInt()
			if err != nil || count != 2 {
				t.Fatalf("want two batched latency entries, got %d, %v", count, err)
			}
			for _, name := range []string{subjectName, observerName} {
				id, err := reader.UUID()
				if err != nil || id != offlineUUIDBlackbox(name) {
					t.Fatalf("want latency for %s in admission order, got %x, %v", name, id, err)
				}
				latency, err := reader.VarInt()
				if err != nil || latency < 0 || name == subjectName && latency == 0 {
					t.Fatalf("invalid latency for %s: %d, %v", name, latency, err)
				}
			}
			if reader.Remaining() != 0 {
				t.Fatalf("unexpected trailing latency data: %d bytes", reader.Remaining())
			}
		})
	}
}

// latencyRow reports whether p is an update-latency Player Info Update
// and returns its subject UUID and latency in milliseconds.
func latencyRow(p protocol.Packet) ([16]byte, int32, bool) {
	if p.ID != server.IDPlayPlayerInfoUpdate {
		return [16]byte{}, 0, false
	}
	r := protocol.NewPacketReader(p.Data)
	act, err := r.Byte()
	if err != nil || act != 0x10 {
		return [16]byte{}, 0, false
	}
	n, err := r.VarInt()
	if err != nil || n != 1 {
		return [16]byte{}, 0, false
	}
	u, err := r.UUID()
	if err != nil {
		return [16]byte{}, 0, false
	}
	ms, err := r.VarInt()
	return u, ms, err == nil && r.Remaining() == 0
}
