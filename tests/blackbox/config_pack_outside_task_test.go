//go:build blackbox

package blackbox

import (
	"bytes"
	"errors"
	"io"
	"syscall"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestJavaConfigurationPackResponseAfterFinishParity(t *testing.T) {
	const settings = "view-distance=2\nsimulation-distance=2\nnetwork-compression-threshold=-1\n"
	targets := requireBlackboxCfg(t, map[string]string{
		"view-distance": "2", "simulation-distance": "2", "network-compression-threshold": "-1",
	}, blackboxProperties(t, settings))
	defer targets.cleanup()

	for _, target := range []struct{ name, addr string }{{"official", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			for _, row := range []struct {
				name     string
				send     bool
				action   int32
				trailing bool
				holdAck  bool
				want     string
			}{
				{name: "NoPackControl", want: "Play"},
				{name: "NoPackLoaded", send: true, action: resourcePackLoaded, want: "Play"},
				{name: "NoPackEnum", send: true, action: 8, want: "Closed"},
				{name: "NoPackTrailing", send: true, action: resourcePackLoaded, trailing: true, want: "Closed"},
				{name: "NoPackHeldAck", send: true, action: 8, holdAck: true, want: "Closed"},
			} {
				t.Run(row.name, func(t *testing.T) {
					peer := configurationIPv4Pending(t, target.addr, "127.0.0.2", row.name)
					defer peer.conn.Close()
					if row.send {
						var response protocol.Buffer
						response.UUID(offlineUUIDBlackbox(row.name))
						response.VarInt(row.action)
						if row.trailing {
							response.Byte(0)
						}
						appearanceWrite(t, peer, server.IDConfigResourcePack, response.Bytes())
					}
					var ackErr error
					if !row.holdAck {
						ackErr = peer.pw.WritePacket(server.IDConfigFinishAck, nil)
					}
					if got := readUnsolicitedPackOutcome(t, peer, ackErr); got != row.want {
						t.Errorf("result = %s, want %s", got, row.want)
					}
				})
			}
		})
	}
}

func readUnsolicitedPackOutcome(t *testing.T, peer playSession, ackErr error) string {
	t.Helper()
	packet, err := peer.pr.ReadPacket()
	if errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET) {
		t.Logf("closed before first terminal frame, error=%v ack-write=%v", err, ackErr)
		return "Closed"
	}
	if err != nil {
		t.Fatalf("read after resource pack response and Finish ACK: %v (ack write %v)", err, ackErr)
	}
	switch packet.ID {
	case server.IDPlayJoinGame:
		id, err := protocol.NewPacketReader(packet.Data).Int()
		if err != nil || id <= 0 {
			t.Fatalf("invalid first Play Join body %x, %v", packet.Data, err)
		}
		visibilityPing(t, peer, 9852, nil)
		t.Logf("Play Join %#x entity=%d then Pong after the unsolicited Configuration response", packet.ID, id)
		return "Play"
	case server.IDConfigDisconnect, server.IDPlayDisconnect:
		body := bytes.NewReader(packet.Data)
		reason, err := nbt.ReadUnnamed(body)
		if err != nil || body.Len() != 0 {
			t.Fatalf("decode disconnect %#x %x: %v", packet.ID, packet.Data, err)
		}
		next, err := peer.pr.ReadPacket()
		if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
			t.Fatalf("after Disconnect next=%#x err=%v", next.ID, err)
		}
		t.Logf("Disconnect id=%#x body=%x typed=%#v then %v", packet.ID, packet.Data, reason, err)
		return "Disconnect"
	default:
		t.Fatalf("first packet %#x body=%x after Finish ACK", packet.ID, packet.Data)
		return ""
	}
}
