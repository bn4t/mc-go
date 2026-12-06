package blackbox

import (
	"bytes"
	"context"
	"encoding/hex"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestStoreCookieWireParity(t *testing.T) {
	const playName, configName = "CookiePlay", "CookieConfig"
	var host *server.Server
	targets, debugPort := requireNativePacketTargets(t, nil, func(s *server.Server) { host = s })
	defer targets.cleanup()
	ids := server.LatestVersion().IDs
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			play := openChatTestPeer(t, target.addr, playName)
			conn, reader, writer := loginStart(t, target.addr, configName)
			defer conn.Close()
			readLoginSuccess(t, reader, writer, target.name)
			if err := writer.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
				t.Fatal(err)
			}
			scanConfigForKnownPacks(t, target.name, reader)
			if err := conn.SetDeadline(time.Now().Add(28 * time.Second)); err != nil {
				t.Fatal(err)
			}
			if target.name == "mc-go" {
				for _, invalid := range []struct {
					key  string
					data []byte
				}{{"Uppercase:key", nil}, {"example:key", make([]byte, 5121)}} {
					if queued, err := host.StoreClientCookie(configName, invalid.key, invalid.data); err == nil || queued {
						t.Fatalf("invalid cookie queued=%v error=%v", queued, err)
					}
				}
			}
			for _, sample := range []struct {
				key, canonical string
				data           []byte
			}{
				{"example:probe", "example:probe", []byte{0, 1, 127, 255}},
				{"empty", "minecraft:empty", nil},
				{"example:limit", "example:limit", bytes.Repeat([]byte{0xa2}, 5120)},
			} {
				if target.name == "vanilla" {
					invokeNativePacket(t, debugPort, "store-cookie", sample.key, hex.EncodeToString(sample.data))
				} else {
					for _, name := range []string{playName, configName} {
						if queued, err := host.StoreClientCookie(name, sample.key, sample.data); err != nil || !queued {
							t.Fatalf("cookie for %s queued=%v error=%v", name, queued, err)
						}
					}
				}
				var want protocol.Buffer
				want.String(sample.canonical)
				want.VarInt(int32(len(sample.data)))
				want.Raw(sample.data)
				ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
				p, err := play.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == ids.PlayStoreCookie })
				cancel()
				if err != nil || !bytes.Equal(p.Data, want.Bytes()) {
					t.Fatalf("Play cookie %s body length %d, want %d: %v", sample.key, len(p.Data), want.Len(), err)
				}
				if p := waitForWirePacket(t, reader, ids.ConfigStoreCookie); !bytes.Equal(p.Data, want.Bytes()) {
					t.Fatalf("Configuration cookie %s body length %d, want %d", sample.key, len(p.Data), want.Len())
				}
			}
			sendKnownPacks(t, writer, "26.2")
			receiveFinishConfiguration(t, reader)
			if target.name == "mc-go" {
				if queued, err := host.StoreClientCookie(configName, "example:late", nil); err != nil || queued {
					t.Fatalf("could not reject Store Cookie after Finish: queued=%v error=%v", queued, err)
				}
			}
			if err := writer.WritePacket(server.IDConfigFinishAck, nil); err != nil {
				t.Fatal(err)
			}
			p, err := reader.ReadPacket()
			if err != nil || p.ID != ids.PlayJoinGame {
				t.Fatalf("expected Join Game after Finish, got %#x: %v", p.ID, err)
			}
		})
	}
}
