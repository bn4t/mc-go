//go:build blackbox

package blackbox

import (
	"cmp"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// A death gives the same network ID a new tracking clock. Withhold
// movement through the first periodic position refresh on each body.
func TestRespawnTrackerWireParity(t *testing.T) {
	const name = "BodyReturn"
	withRespawnPeers(t, name, "BodyWatch", func(a, w *entityReachProbe, p *respawnGraceProbe) {
		t, c := p.t, p.c
		ids := server.LatestVersion().IDs
		for _, phase := range []string{"creative", "modified", "survival"} {
			mode := byte(server.GameModeCreative)
			if phase == "modified" {
				for _, field := range []string{"movement_speed base set 0.3", "block_interaction_range base set 6", "entity_interaction_range base set 7", "scale base set 1.5", "armor base set 4"} {
					movingBorderReply(t, w.command("attribute "+name+" minecraft:"+field), "commands.attribute.base_value.set.success")
				}
			}
			if phase == "survival" {
				mode = server.GameModeSurvival
				movingBorderReply(t, w.command("gamemode survival "+name), "commands.gamemode.success.other")
			}
			if phase != "creative" {
				movingBorderReply(t, w.command("tp "+name+" 12.5 -60 8.5 40 12"), "commands.teleport.success.location.single")
			}
			a.query(c.EntityID, p.observe)
			end := p.frame + 6
			p.wait("old body frames", func(conformance.Packet) bool { return p.frame >= end })

			var owner, viewer []string
			var wf int32
			removed, bundled := false, false
			watch := func(packet conformance.Packet) {
				r := protocol.NewPacketReader(packet.Data)
				switch packet.ID {
				case server.IDPlayUpdateScore:
					who, x := r.String()
					objective, y := r.String()
					score, z := r.VarInt()
					if x != nil || y != nil || z != nil {
						t.Fatal("invalid score")
					}
					if who == name && objective == frozenGateObjective {
						if wf != 0 && score != wf+1 {
							t.Fatalf("viewer clock %d after %d", score, wf)
						}
						wf = score
					}
				case server.IDPlayRemoveEntity:
					n, err := r.VarInt()
					if err != nil || n < 0 || int(n) > r.Remaining() {
						t.Fatalf("bad removal %x", packet.Data)
					}
					for range n {
						id, err := r.VarInt()
						if err != nil {
							t.Fatal(err)
						}
						if id == c.EntityID {
							removed = true
							viewer = append(viewer, fmt.Sprintf("%d:remove", wf-p.respawnFrame))
						}
					}
				case ids.PlayBundleDelimiter:
					bundled = !bundled
				}
			}
			w.query(c.EntityID, watch)
			observe := func(dst *[]string, frame int32, pair bool, packet conformance.Packet) {
				r := protocol.NewPacketReader(packet.Data)
				add := func(value string) {
					if pair {
						value = "paired " + value
					}
					*dst = append(*dst, fmt.Sprintf("%d:%s", frame-p.respawnFrame, value))
				}
				switch packet.ID {
				case server.IDPlaySetHealth:
					add(fmt.Sprintf("vitals %x", packet.Data))
					return
				case server.IDPlayUpdateAttributes, server.IDPlayEntityMetadata, server.IDPlaySpawnEntity, ids.PlayMoveEntityPos, ids.PlayMoveEntityPosRot, ids.PlayMoveEntityRot, ids.PlayRotateHead, server.IDPlayEntityTeleportCB, ids.PlaySetEntityMotion:
				default:
					return
				}
				id, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				if id != c.EntityID {
					return
				}
				body := packet.Data[len(packet.Data)-r.Remaining():]
				switch packet.ID {
				case server.IDPlaySpawnEntity:
					uuid, x := r.UUID()
					typ, y := r.VarInt()
					player, _ := server.EntityTypeID("player")
					if x != nil || y != nil || uuid != server.OfflineUUID(name) || typ != player {
						t.Fatalf("bad replacement identity %x", body)
					}
					for _, want := range []float64{8.5, -59.9, 3.5} {
						if v, err := r.Double(); err != nil || v != want {
							t.Fatalf("replacement position %x", body)
						}
					}
					// Zero LpVec3, pitch, body yaw, constructor head yaw and data.
					tail := packet.Data[len(packet.Data)-r.Remaining():]
					if len(tail) != 5 || tail[0] != 0 || tail[1] != 0 || tail[2] != 120 || tail[3] > 4 || tail[4] != 0 {
						t.Errorf("spawn tail %x", tail)
					}
					add("spawn")
				case server.IDPlayEntityMetadata:
					add(fmt.Sprintf("data %x", body))
				case server.IDPlayUpdateAttributes:
					got := parseModeAttrs(t, packet.Data)
					slices.SortFunc(got, func(a, b modeAttr) int { return cmp.Compare(a.id, b.id) })
					base := []modeAttr{{8, 4.5, nil}, {13, 3, nil}, {26, float64(float32(.1)), nil}}
					block, entity := 4.5, 3.0
					if phase != "creative" {
						block, entity = 6, 7
						base = []modeAttr{{1, 4, nil}, {8, block, nil}, {13, entity, nil}, {26, .3, nil}, {30, 1.5, nil}}
					}
					reach := []modeAttr{{8, block, []modeMod{{"minecraft:creative_mode_block_range", .5, 0}}}, {13, entity, []modeMod{{"minecraft:creative_mode_entity_range", 2, 0}}}}
					switch {
					case reflect.DeepEqual(got, base):
						add("bases")
					case reflect.DeepEqual(got, reach):
						add("reach")
					default:
						t.Errorf("%s unexpected attributes %+v", phase, got)
					}
				case ids.PlayMoveEntityPos:
					add(fmt.Sprintf("move %x", body))
				case ids.PlayRotateHead:
					add(fmt.Sprintf("head %x", body))
				default:
					add(fmt.Sprintf("unexpected %#x %x", packet.ID, body))
				}
			}
			own := func(packet conformance.Packet) { observe(&owner, p.frame, false, packet) }
			p.onReplacement = own
			p.respawnInMode(phase, [3]float64{8.5, -59.9, 3.5}, mode)
			read := func(packet conformance.Packet) { p.observe(packet); own(packet) }
			waitNoteUsePacket(t, p.ctx, c, "periodic position", func(packet conformance.Packet) bool { read(packet); return p.frame >= p.respawnFrame+65 })
			a.query(c.EntityID, read)
			w.query(c.EntityID, func(packet conformance.Packet) {
				watch(packet)
				if removed {
					observe(&viewer, wf, bundled, packet)
				}
			})
			wantOwner := []string{"0:data 090341a00000ff", "0:bases", "1:vitals 41a000001440a00000"}
			wantViewer := []string{"0:remove", "0:paired spawn", "0:paired data 090341a00000ff", "0:paired bases", "0:move 00000000000000", "0:data 090341a00000ff", "0:bases"}
			if mode == server.GameModeCreative {
				wantOwner = append(wantOwner, "2:reach")
				wantViewer = append(wantViewer, "2:reach")
			}
			wantViewer = append(wantViewer, "2:head 78", "60:move 00000000000000")
			t.Logf("%s owner %v viewer %v", phase, owner, viewer)
			if !slices.Equal(owner, wantOwner) || !slices.Equal(viewer, wantViewer) || wf-p.respawnFrame < 65 || bundled || !p.resident {
				t.Errorf("%s want owner %v viewer %v, viewer age %d bundled %t resident %t", phase, wantOwner, wantViewer, wf-p.respawnFrame, bundled, p.resident)
			}
			sendChatWirePacket(t, c, server.IDPlayPlayerLoadedSB, nil)
		}
	})
}
