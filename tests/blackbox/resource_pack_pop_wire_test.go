package blackbox

import (
	"bytes"
	"context"
	"os"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestResourcePackPopWireParity(t *testing.T) {
	t.Setenv("JAVA_TOOL_OPTIONS", os.Getenv("JAVA_TOOL_OPTIONS")+" -DMC_DEBUG_ENABLED=true -DMC_DEBUG_DEV_COMMANDS=true")
	const operator = "PackOperator"
	const packUUID = "01234567-89ab-cdef-8123-456789abcdef"
	packID := [16]byte{1, 35, 69, 103, 137, 171, 205, 239, 129, 35, 69, 103, 137, 171, 205, 239}
	var host *server.Server
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(operator)}, func(s *server.Server) { host = s })
	defer targets.cleanup()
	ids := server.LatestVersion().IDs
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, operator)
			conn, reader, writer := loginStart(t, target.addr, "PackConfig")
			defer conn.Close()
			readLoginSuccess(t, reader, writer, target.name)
			if err := writer.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
				t.Fatal(err)
			}
			scanConfigForKnownPacks(t, target.name, reader)
			if err := conn.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
				t.Fatal(err)
			}
			checkPlay := func(want []byte) {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
				defer cancel()
				p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == ids.PlayResourcePackPop })
				if err != nil || !bytes.Equal(p.Data, want) {
					t.Fatalf("Play resource pack pop body %x, want %x: %v", p.Data, want, err)
				}
			}
			checkConfig := func(want []byte) {
				t.Helper()
				p := waitForWirePacket(t, reader, ids.ConfigResourcePackPop)
				if !bytes.Equal(p.Data, want) {
					t.Fatalf("Configuration resource pack pop body %x, want %x", p.Data, want)
				}
			}
			var selected protocol.Buffer
			selected.Bool(true)
			selected.UUID(packID)
			if target.name == "vanilla" {
				if err := peer.Command("serverpack pop " + packUUID); err != nil {
					t.Fatal(err)
				}
			} else {
				host.PopResourcePack(&packID)
			}
			checkPlay(selected.Bytes())
			checkConfig(selected.Bytes())
			if target.name == "mc-go" {
				// The official command only emits the UUID-present variant.
				host.PopResourcePack(nil)
				checkPlay([]byte{0})
				checkConfig([]byte{0})
			}
			sendKnownPacks(t, writer, "26.2")
			receiveFinishConfiguration(t, reader)
			if target.name == "mc-go" {
				host.PopResourcePack(&packID)
				checkPlay(selected.Bytes())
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
