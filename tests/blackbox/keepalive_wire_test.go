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
			assertPlayDecodeDisconnect(t, ctx, peer, disconnect)
		})
	}
}

func assertPlayDecodeDisconnect(t *testing.T, ctx context.Context, peer *conformance.PlayClient, disconnect conformance.Packet) {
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
			var challenge int64
			for {
				packet, err := peer.pr.ReadPacket()
				if err != nil {
					t.Fatalf("waiting for outstanding heartbeat: %v", err)
				}
				if packet.ID == server.IDPlayKeepAliveCB {
					challenge, err = protocol.NewPacketReader(packet.Data).Long()
					if err != nil {
						t.Fatal(err)
					}
					break
				}
				answerLiveness(t, peer, packet)
			}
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
			payload := bytes.NewReader(packet.Data)
			root, err := nbt.ReadUnnamed(payload)
			reason, _ := root.(map[string]any)
			if err != nil || payload.Len() != 0 || reason["translate"] != "disconnect.timeout" {
				t.Fatalf("want keepalive timeout component, got %#v, %v", root, err)
			}
			if packet, err = peer.pr.ReadPacket(); !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
				t.Fatalf("want close after Play Disconnect, got packet %#x, %v", packet.ID, err)
			}
		})
	}
}
