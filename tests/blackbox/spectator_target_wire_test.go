//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestSpectatorCameraTargetWireParity(t *testing.T) {
	const viewer, subject = "CameraViewer", "CameraSubject"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "3", "simulation-distance": "3"},
		map[string]string{"ops.json": opsJSONFor(viewer, subject)}, nil)
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			peer := openChatTestPeer(t, host.addr, viewer)
			movingBorderReply(t, capturePlayCommand(t, peer, "tick freeze"), "commands.tick.status.frozen")
			movingBorderReply(t, capturePlayCommand(t, peer, "gamemode spectator"), "commands.gamemode.success.self")
			home := func() {
				t.Helper()
				for _, p := range capturePlayCommand(t, peer, "tp @s 0.5 -60 0.5 0 0", server.IDPlaySyncPos) {
					if p.ID == server.IDPlaySyncPos {
						x, y, z, ok := parseSyncPos(p.Data)
						if ok && x == 0.5 && y == -60 && z == 0.5 {
							return
						}
					}
				}
				t.Fatal("missing viewer position")
			}
			home()
			spawn := func(kind string, x, z float64, data string) int32 {
				t.Helper()
				id, ok := server.EntityTypeID(kind)
				if !ok {
					t.Fatalf("unknown entity %s", kind)
				}
				if err := peer.Command(fmt.Sprintf("summon %s %g -60 %g %s", kind, x, z, data)); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				var entity int32
				waitNoteUsePacket(t, ctx, peer, "camera target "+kind, func(p conformance.Packet) bool {
					if p.ID != server.IDPlaySpawnEntity {
						return false
					}
					r := protocol.NewPacketReader(p.Data)
					e, a := r.VarInt()
					_, b := r.UUID()
					typ, c := r.VarInt()
					if a != nil || b != nil || c != nil || typ != id {
						return false
					}
					entity = e
					return true
				})
				return entity
			}

			cameraID := server.LatestVersion().IDs.PlaySetCamera
			var tx int32
			check := func(label string, entity int32, x, z float64, want bool) {
				t.Helper()
				var request, query protocol.Buffer
				request.VarInt(entity + 1)
				sendChatWirePacket(t, peer, server.IDPlaySpectatorActionSB, request.Bytes())
				// A target query follows the action on the packet owner. Check that
				// even a silent selection addressed a live, nearby entity.
				tx++
				query.VarInt(tx)
				query.VarInt(entity)
				sendChatWirePacket(t, peer, server.IDPlayEntityTagQuerySB, query.Bytes())
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				var updates []conformance.Packet
				reply := waitNoteUsePacket(t, ctx, peer, label, func(p conformance.Packet) bool {
					if p.ID == cameraID || p.ID == server.IDPlaySyncPos {
						updates = append(updates, p)
					}
					return p.ID == server.IDPlayTagQueryCB
				})
				buf := bytes.NewReader(reply.Data)
				got, a := protocol.ReadVarInt(buf)
				value, b := nbt.ReadUnnamed(buf)
				tag, ok := value.(map[string]any)
				pos := nbt.List{Elem: nbt.TagDouble, Items: []any{x, -60.0, z}}
				if a != nil || b != nil || got != tx || !ok || buf.Len() != 0 || !reflect.DeepEqual(tag["Pos"], pos) {
					t.Fatalf("%s target %d query %d got tx=%d position=%#v errors=%v/%v", label, entity, tx, got, tag["Pos"], a, b)
				}
				t.Logf("%s: target %d at %v, updates=%d", label, entity, pos.Items, len(updates))
				if len(updates) == 0 {
					if want {
						t.Errorf("%s: missing position and camera", label)
					}
					return
				}
				var camera protocol.Buffer
				camera.VarInt(entity)
				if len(updates) != 2 || updates[0].ID != server.IDPlaySyncPos || updates[1].ID != cameraID || !bytes.Equal(updates[1].Data, camera.Bytes()) {
					t.Fatalf("%s: unexpected updates %+v", label, updates)
				}
				px, py, pz, ok := parseSyncPos(updates[0].Data)
				if !ok || px != x || py != -60 || pz != z {
					t.Fatalf("%s: position %x", label, updates[0].Data)
				}
				if !want {
					t.Errorf("%s: unexpectedly attached", label)
				}
				movingBorderReply(t, capturePlayCommand(t, peer, "spectate"), "commands.spectate.success.stopped")
				home()
			}
			// Each pig stays fixed while the border changes. Its block
			// coordinate can differ from the point and from the nearest face.
			const pig = "{NoAI:1b,NoGravity:1b}"
			east := spawn("pig", 3.75, 0.5, pig)
			resize := func(size int) {
				t.Helper()
				movingBorderReply(t, capturePlayCommand(t, peer, fmt.Sprintf("worldborder set %d", size)), "commands.worldborder.set.immediate")
			}
			resize(6)
			check("east exclusive", east, 3.75, 0.5, false)
			// The explicit command can select the out-of-border target.
			packets := capturePlayCommand(t, peer, "spectate @e[type=pig,limit=1]", cameraID)
			movingBorderReply(t, packets, "commands.spectate.success.started")
			var commandCamera protocol.Buffer
			commandCamera.VarInt(east)
			var attached bool
			for _, p := range packets {
				if p.ID == cameraID && bytes.Equal(p.Data, commandCamera.Bytes()) {
					attached = true
				}
			}
			if !attached {
				t.Fatal("missing command camera for the same pig")
			}
			movingBorderReply(t, capturePlayCommand(t, peer, "spectate"), "commands.spectate.success.stopped")
			home()

			d := movingBorderDriver{t: t, ctx: t.Context(), client: peer}
			age := d.age()
			movingBorderUpdate(t, d.command("worldborder set 10 4t"), borderLerpState{6, 10, 4})
			d.step(age, 1)
			check("grow tick 1", east, 3.75, 0.5, false)
			d.step(age+1, 1)
			check("grow tick 2", east, 3.75, 0.5, true)
			d.step(age+2, 2)
			movingBorderUpdate(t, d.command("worldborder set 2 4t"), borderLerpState{10, 2, 4})
			d.step(age+4, 2)
			check("shrink tick 2", east, 3.75, 0.5, true)
			d.step(age+6, 1)
			check("shrink tick 3", east, 3.75, 0.5, false)
			d.step(age+7, 1)
			resize(64)
			west := spawn("pig", -3.25, 0.5, pig)
			south := spawn("pig", 0.5, 3.75, pig)
			resize(6)
			check("south exclusive", south, 0.5, 3.75, false)
			resize(7)
			check("east fractional", east, 3.75, 0.5, true)
			check("south fractional", south, 0.5, 3.75, true)
			check("west floor", west, -3.25, 0.5, false)
			resize(8)
			check("west inclusive", west, -3.25, 0.5, true)

			for _, tc := range []struct {
				kind, data string
				allow      bool
			}{
				{"item", `{Item:{id:"minecraft:stone",count:1},NoGravity:1b}`, false},
				{"experience_orb", "{Value:1s}", false},
				{"armor_stand", "{NoGravity:1b,Marker:1b}", false},
				{"armor_stand", "{NoGravity:1b,Invisible:1b}", true},
				{"text_display", `{text:"probe"}`, false},
				{"interaction", "{}", true},
				{"snowball", "{}", false},
				{"fireball", "{}", true},
				{"oak_boat", "{NoGravity:1b}", true},
				{"end_crystal", "{ShowBottom:0b}", true},
			} {
				check(tc.kind+tc.data, spawn(tc.kind, 2.5, 0.5, tc.data), 2.5, 0.5, tc.allow)
			}

			other := openChatTestPeer(t, host.addr, subject)
			capturePlayCommand(t, other, "tp @s 2.5 -60 1.5 0 0", server.IDPlaySyncPos)
			movingBorderReply(t, capturePlayCommand(t, other, "gamemode spectator"), "commands.gamemode.success.self")
			check("spectator", other.EntityID, 2.5, 1.5, false)
			movingBorderReply(t, capturePlayCommand(t, other, "gamemode survival"), "commands.gamemode.success.self")
			check("survival", other.EntityID, 2.5, 1.5, true)
		})
	}
}
