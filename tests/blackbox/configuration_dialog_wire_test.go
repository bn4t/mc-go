package blackbox

import (
	"bytes"
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

func TestConfigurationDialogWireParity(t *testing.T) {
	t.Setenv("JAVA_TOOL_OPTIONS", os.Getenv("JAVA_TOOL_OPTIONS")+" -DMC_DEBUG_ENABLED=true -DMC_DEBUG_DEV_COMMANDS=true")
	const operator = "DialogOperator"
	const viewer = "DialogConfig"
	var host *server.Server
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(operator)}, func(s *server.Server) { host = s })
	defer targets.cleanup()
	id := server.OfflineUUID(viewer)
	uuid := fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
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
			if err := conn.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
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
			sendKnownPacks(t, writer, "26.2")
			receiveFinishConfiguration(t, reader)
			if target.name == "mc-go" {
				if sent, err := host.ShowConfigurationDialog(viewer, payload.Bytes()); err != nil || sent {
					t.Fatalf("show after Finish: queued=%v error=%v", sent, err)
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
