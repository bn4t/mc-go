package blackbox

import (
	"bytes"
	"reflect"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

func TestConfigurationDialogWireParity(t *testing.T) {
	const operator = "DialogOperator"
	const viewer = "DialogConfig"
	var host *server.Server
	targets, debugPort := requireNativePacketTargets(t, map[string]string{"ops.json": opsJSONFor(operator)}, func(s *server.Server) { host = s })
	defer targets.cleanup()
	uuid := server.DashUUID(server.OfflineUUID(viewer))
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, operator)
			conn, reader, writer := loginStart(t, target.addr, viewer)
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
				if sent, err := host.ShowConfigurationDialog(viewer, []byte{nbt.TagCompound, nbt.TagEnd, nbt.TagEnd}); err == nil || sent {
					t.Fatalf("dialog with trailing data: queued=%v error=%v", sent, err)
				}
			}
			var payload bytes.Buffer
			for _, sample := range []struct {
				snbt  string
				title any
			}{
				{`{type:"minecraft:notice",title:"Config notice"}`, "Config notice"},
				{`{type:"minecraft:notice",title:{text:"Config compound",color:"gold"}}`, map[string]any{"text": "Config compound", "color": "gold"}},
			} {
				want := map[string]any{"type": "minecraft:notice", "title": sample.title}
				if target.name == "vanilla" {
					if err := peer.Command("debugconfig dialog " + uuid + " " + sample.snbt); err != nil {
						t.Fatal(err)
					}
				} else {
					payload.Reset()
					if err := nbt.WriteUnnamed(&payload, want); err != nil {
						t.Fatal(err)
					}
					if ok, err := host.ShowConfigurationDialog(viewer, payload.Bytes()); err != nil || !ok {
						t.Fatalf("queue Configuration dialog: queued=%v error=%v", ok, err)
					}
				}
				p := waitForWirePacket(t, reader, server.IDConfigShowDialog)
				r := bytes.NewReader(p.Data)
				got, err := nbt.ReadUnnamed(r)
				if err != nil || r.Len() != 0 || !reflect.DeepEqual(got, want) {
					t.Fatalf("Configuration dialog %#v, want %#v, trailing bytes %d: %v", got, want, r.Len(), err)
				}
			}
			if target.name == "vanilla" {
				invokeNativePacket(t, debugPort, "clear-dialog", uuid)
			} else if !host.ClearConfigurationDialog(viewer) {
				t.Fatal("clear dialog was not queued")
			}
			if p := waitForWirePacket(t, reader, server.IDConfigClearDialog); len(p.Data) != 0 {
				t.Fatalf("Configuration clear dialog body %x, want empty", p.Data)
			}
			sendKnownPacks(t, writer, "26.2")
			receiveFinishConfiguration(t, reader)
			if target.name == "mc-go" {
				if sent, err := host.ShowConfigurationDialog(viewer, payload.Bytes()); err != nil || sent {
					t.Fatalf("show after Finish: queued=%v error=%v", sent, err)
				}
				if host.ClearConfigurationDialog(viewer) {
					t.Fatal("queued dialog clear after Finish Configuration")
				}
			}
			if err := writer.WritePacket(server.IDConfigFinishAck, nil); err != nil {
				t.Fatal(err)
			}
			p, err := reader.ReadPacket()
			if err != nil || p.ID != server.IDPlayJoinGame {
				t.Fatalf("expected Join Game after Finish, got %#x: %v", p.ID, err)
			}
		})
	}
}
