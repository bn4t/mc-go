package blackbox

import (
	"bytes"
	"context"
	"os"
	"reflect"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

var dialogWireSamples = []struct {
	snbt string
	want map[string]any
}{
	{`{type:"minecraft:notice",title:"Config notice"}`,
		map[string]any{"type": "minecraft:notice", "title": "Config notice"}},
	{`{type:"minecraft:notice",title:{text:"Config compound",color:"gold"}}`,
		map[string]any{"type": "minecraft:notice", "title": map[string]any{"text": "Config compound", "color": "gold"}}},
	{`{type:"minecraft:notice",title:"Body",body:{type:"minecraft:plain_message",contents:"Text",width:199}}`,
		map[string]any{"type": "minecraft:notice", "title": "Body",
			"body": map[string]any{"type": "minecraft:plain_message", "contents": "Text", "width": int32(199)}}},
	{`{type:"minecraft:confirmation",title:"Confirm",yes:{label:"Continue",width:160},no:{label:"Back"}}`,
		map[string]any{"type": "minecraft:confirmation", "title": "Confirm",
			"yes": map[string]any{"label": "Continue", "width": int32(160)}, "no": map[string]any{"label": "Back"}}},
	{`{type:"minecraft:multi_action",title:"Options",actions:[{label:"First",width:111},{label:"Second"}],columns:3}`,
		map[string]any{"type": "minecraft:multi_action", "title": "Options", "columns": int32(3),
			"actions": nbt.List{Elem: nbt.TagCompound, Items: []any{
				map[string]any{"label": "First", "width": int32(111)}, map[string]any{"label": "Second"},
			}}}},
	{`{type:"minecraft:server_links",title:"Links",button_width:201,columns:4}`,
		map[string]any{"type": "minecraft:server_links", "title": "Links", "button_width": int32(201), "columns": int32(4)}},
	{`{type:"minecraft:dialog_list",title:"More",dialogs:[{type:"minecraft:notice",title:"Nested"}],columns:4,button_width:120,exit_action:{label:"Back"}}`,
		map[string]any{"type": "minecraft:dialog_list", "title": "More", "columns": int32(4), "button_width": int32(120),
			"dialogs": map[string]any{"type": "minecraft:notice", "title": "Nested"}, "exit_action": map[string]any{"label": "Back"}}},
}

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
			for _, sample := range dialogWireSamples {
				if target.name == "vanilla" {
					if err := peer.Command("debugconfig dialog " + uuid + " " + sample.snbt); err != nil {
						t.Fatal(err)
					}
				} else {
					payload.Reset()
					if err := nbt.WriteUnnamed(&payload, sample.want); err != nil {
						t.Fatal(err)
					}
					if ok, err := host.ShowPlayDialog(viewer, payload.Bytes()); err != nil || ok {
						t.Fatalf("Play Show during Configuration: queued=%v error=%v", ok, err)
					}
					if ok, err := host.ShowConfigurationDialog(viewer, payload.Bytes()); err != nil || !ok {
						t.Fatalf("queue Configuration dialog: queued=%v error=%v", ok, err)
					}
				}
				p := waitForWirePacket(t, reader, server.IDConfigShowDialog)
				r := bytes.NewReader(p.Data)
				got, err := nbt.ReadUnnamed(r)
				if err != nil || r.Len() != 0 || !reflect.DeepEqual(got, sample.want) {
					t.Fatalf("Configuration dialog %#v, want %#v, trailing bytes %d: %v", got, sample.want, r.Len(), err)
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

func TestDirectPlayDialogWireParity(t *testing.T) {
	if os.Getenv(targetProp) != "" {
		t.Skipf("%s mode: this test calls the embedded server", targetProp)
	}
	const name = "PlayDialogWire"
	var host *server.Server
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, func(s *server.Server) { host = s })
	defer targets.cleanup()
	ids := server.LatestVersion().IDs
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			next := func(id int32) []byte {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
				defer cancel()
				packet, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == id })
				if err != nil {
					t.Fatalf("waiting for dialog packet %#x: %v", id, err)
				}
				return packet.Data
			}
			if target.name == "mc-go" {
				if sent, err := host.ShowPlayDialog(name, []byte{nbt.TagCompound, nbt.TagEnd, nbt.TagEnd}); err == nil || sent {
					t.Fatalf("Play dialog with trailing data: queued=%v error=%v", sent, err)
				}
			}
			for _, sample := range dialogWireSamples {
				if target.name == "vanilla" {
					if err := peer.Command("dialog show @s " + sample.snbt); err != nil {
						t.Fatal(err)
					}
				} else {
					var payload bytes.Buffer
					if err := nbt.WriteUnnamed(&payload, sample.want); err != nil {
						t.Fatal(err)
					}
					if ok, err := host.ShowConfigurationDialog(name, payload.Bytes()); err != nil || ok {
						t.Fatalf("Configuration Show during Play: queued=%v error=%v", ok, err)
					}
					if ok, err := host.ShowPlayDialog(name, payload.Bytes()); err != nil || !ok {
						t.Fatalf("queue Play dialog: queued=%v error=%v", ok, err)
					}
				}
				body := next(ids.PlayShowDialog)
				if len(body) < 2 || body[0] != 0 {
					t.Fatalf("Play Show Dialog body %x lacks the inline holder ID zero", body)
				}
				r := bytes.NewReader(body[1:])
				got, err := nbt.ReadUnnamed(r)
				if err != nil || r.Len() != 0 || !reflect.DeepEqual(got, sample.want) {
					t.Fatalf("Play dialog %#v, want %#v, trailing bytes %d: %v", got, sample.want, r.Len(), err)
				}
			}
			if target.name == "vanilla" {
				if err := peer.Command("dialog clear @s"); err != nil {
					t.Fatal(err)
				}
			} else if !host.ClearPlayDialog(name) {
				t.Fatal("Play clear dialog was not queued")
			}
			if body := next(ids.PlayClearDialog); len(body) != 0 {
				t.Fatalf("Play Clear Dialog body %x, want empty", body)
			}
		})
	}
}
