package blackbox

import (
	"errors"
	"fmt"
	"io"
	"syscall"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestRepeatedKnownPacksReplyParity(t *testing.T) {
	props := map[string]string{"enable-code-of-conduct": "true", "resource-pack": resourcePackProbeURL}
	files := map[string]string{"codeofconduct/en_us.txt": "Read the rules.\n"}
	setup := blackboxPropertiesWithFiles(t, "enable-code-of-conduct=true\nresource-pack="+resourcePackProbeURL+"\n", files)
	targets := requireBlackboxFiles(t, props, files, setup)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		for _, tc := range []struct {
			phase string
			extra int
		}{
			{"conduct", 0}, {"conduct", 1},
			{"resource_pack", 0}, {"resource_pack", 2},
			{"after_finish", 0}, {"after_finish", 1},
		} {
			t.Run(fmt.Sprintf("%s/%s/%d", target.name, tc.phase, tc.extra), func(t *testing.T) {
				c, reader, writer := loginStart(t, target.addr, "RepeatPacks")
				defer c.Close()
				if err := c.SetDeadline(time.Now().Add(45 * time.Second)); err != nil {
					t.Fatal(err)
				}
				send := func(id int32, body []byte) {
					t.Helper()
					if err := writer.WritePacket(id, body); err != nil {
						t.Fatal(err)
					}
				}
				readPack := func() [16]byte {
					t.Helper()
					pack := waitForWirePacket(t, reader, packPushID)
					id, err := protocol.NewPacketReader(pack.Data).UUID()
					if err != nil {
						t.Fatal(err)
					}
					return id
				}
				readLoginSuccess(t, reader, writer, target.name)
				send(server.IDLoginAcknowledged, nil)
				send(server.IDConfigClientInformation, localizedClientInformationBody("en_us", 2))
				scanConfigForKnownPacks(t, target.name, reader)
				sendKnownPacks(t, writer, "26.2")
				waitForWirePacket(t, reader, configConductID)
				var packID [16]byte
				if tc.phase != "conduct" {
					send(configAcceptConductID, nil)
					packID = readPack()
				}
				if tc.phase == "after_finish" {
					sendPackAction(t, writer, packID, resourcePackDeclined)
					receiveFinishConfiguration(t, reader)
				}
				send(server.IDConfigKnownPacks, make([]byte, 1+tc.extra))
				if tc.phase == "after_finish" {
					p, err := reader.ReadPacket()
					if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
						t.Fatalf("want connection close after Finish, got packet %#x, %v", p.ID, err)
					}
					return
				}
				if tc.extra > 0 {
					p, err := reader.ReadPacket()
					if err != nil || p.ID != server.IDConfigDisconnect {
						t.Fatalf("want Configuration Disconnect before registries, got packet %#x, %v", p.ID, err)
					}
					reason := assertWireDisconnect(t, reader, p.Data, false, "disconnect.genericReason")
					assertCommonPacketDecodeDetail(t, reason, "configuration", "select_known_packs", "ServerboundSelectKnownPacks", tc.extra)
					return
				}
				readRepeatedRegistryData(t, reader, send)
				if tc.phase == "conduct" {
					send(configAcceptConductID, nil)
					packID = readPack()
				}
				sendPackAction(t, writer, packID, resourcePackDeclined)
				receiveFinishConfiguration(t, reader)
				send(server.IDConfigFinishAck, nil)
				drainToJoinBlackbox(t, target.name, reader)
			})
		}
	}
}

func readRepeatedRegistryData(t *testing.T, reader *protocol.Reader, send func(int32, []byte)) {
	t.Helper()
	registries := make(map[string]bool)
	for {
		p, err := reader.ReadPacket()
		if err != nil {
			t.Fatal(err)
		}
		switch p.ID {
		case server.IDConfigRegistryData:
			shape := readRegistryWireShape(t, p.Data)
			if registries[shape.key] {
				t.Fatalf("duplicate registry %s in replay", shape.key)
			}
			registries[shape.key] = true
			for _, entry := range shape.entries {
				if !entry.inline {
					t.Errorf("empty Known Packs list omitted %s/%s", shape.key, entry.name)
				}
			}
		case server.IDConfigUpdateTags:
			if len(registries) != 29 || len(p.Data) == 0 {
				t.Fatalf("got %d registries and %d tag bytes, want 29 registries followed by populated tags", len(registries), len(p.Data))
			}
			return
		case server.IDConfigKeepAliveCB:
			send(server.IDConfigKeepAliveSB, p.Data)
		default:
			t.Fatalf("unexpected packet %#x during registry replay", p.ID)
		}
	}
}
