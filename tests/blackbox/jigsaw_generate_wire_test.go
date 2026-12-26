//go:build blackbox

package blackbox

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// A one-cell template keeps the anchor independent of horizontal
// rotation. Its replacement block identifies whether keep was set.
func runSingleJigsaw(t *testing.T, run func(*entityReachProbe, []editorActor)) {
	t.Helper()
	xyz := func(n int32) nbt.List { return nbt.List{Elem: nbt.TagInt, Items: []any{n, n, n}} }
	native := map[string]any{
		"DataVersion": int32(4903), "size": xyz(1),
		"palette":  nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"Name": "minecraft:jigsaw", "Properties": map[string]any{"orientation": "up_north"}}}},
		"blocks":   nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"pos": xyz(0), "state": int32(0), "nbt": map[string]any{"name": "demo:anchor", "target": "minecraft:empty", "pool": "minecraft:empty", "joint": "rollable", "final_state": "minecraft:gold_block"}}}},
		"entities": nbt.List{Elem: nbt.TagEnd},
	}
	var raw bytes.Buffer
	zip := gzip.NewWriter(&raw)
	if err := nbt.WriteNamed(zip, "", native); err != nil {
		t.Fatal(err)
	}
	if err := zip.Close(); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"world/generated/demo/structure/cell.nbt":                         raw.String(),
		"world/datapacks/cell/pack.mcmeta":                                `{"pack":{"description":"Single anchor","min_format":[107,1],"max_format":[107,1]}}`,
		"world/datapacks/cell/data/demo/worldgen/template_pool/cell.json": `{"fallback":"minecraft:empty","elements":[{"weight":1,"element":{"element_type":"minecraft:single_pool_element","location":"demo:cell","processors":"minecraft:empty","projection":"rigid"}}]}`,
	}
	root := t.TempDir()
	for name, data := range files {
		path := filepath.Join(root, strings.TrimPrefix(name, "world/"))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	runEditorWorld(t, files, root, run)
}

func TestJigsawGeneratePacketParity(t *testing.T) {
	runSingleJigsaw(t, func(m *entityReachProbe, actors []editorActor) {
		t := m.t
		pos := [3]int32{8, -50, 8}
		run := func(a editorActor, orientation string, dest [3]int32, depth int32, keep byte, target, pool string, request [3]int32, want int32) {
			t.Helper()
			msg := fmt.Sprintf("%s %s depth %d keep %d target %s pool %s at %v", a.name, orientation, depth, keep, target, pool, request)
			m.command("fill 7 -52 7 9 -50 9 air")
			m.command(fmt.Sprintf(`setblock 8 -50 8 jigsaw[orientation=%s]{name:"demo:root",pool:"%s",target:"%s"}`, orientation, pool, target))
			installed := editorBlockTag(m, pos, nil)
			if installed["name"] != "demo:root" || installed["pool"] != pool || installed["target"] != target {
				t.Fatalf("%s controller %v", msg, installed)
			}
			at := fmt.Sprintf("%d %d %d", dest[0], dest[1], dest[2])
			if dest != pos {
				noteUseCondition(t, m.movingBorderDriver, "if block "+at+" minecraft:air")
			}
			waitInventoryFrames(m, func(conformance.Packet) {})
			var changes []world.Block
			var updates [][]byte
			watch := func(p conformance.Packet) {
				changes = appendNoteUseUpdate(t, changes, p, dest)
				if p.ID == server.IDPlayBlockEntityData {
					x, y, z, err := protocol.NewPacketReader(p.Data).Position()
					if err != nil {
						t.Fatal(err)
					}
					if [3]int32{x, y, z} == dest {
						updates = append(updates, p.Data)
					}
				}
			}
			sendChatWirePacket(t, a.client, server.IDPlayJigsawGenerateSB, jigGenerateBody(request, depth, keep))
			if a.client == m.client {
				editorReceipt(t, a.client, watch)
			} else {
				editorReceipt(t, a.client, nil)
			}
			waitInventoryFrames(m, watch)
			if want == 0 {
				if len(changes) != 0 || len(updates) != 0 {
					t.Fatalf("%s unexpected %v and %d data updates", msg, changes, len(updates))
				}
				noteUseCondition(t, m.movingBorderDriver, "if block "+at+" minecraft:air")
			} else {
				if len(changes) != 1 || int32(changes[0]) != want {
					t.Fatalf("%s got %v, want state %d", msg, changes, want)
				}
				if want == 2338 {
					if len(updates) != 0 {
						t.Fatalf("%s gold produced %d tags", msg, len(updates))
					}
					noteUseCondition(t, m.movingBorderDriver, "if block "+at+" minecraft:gold_block")
				} else {
					noteUseCondition(t, m.movingBorderDriver, "if block "+at+" minecraft:jigsaw")
					x := jigRequest{"demo:anchor", "empty", "empty", "minecraft:gold_block", "rollable", 0, 0}
					fields := x.fields()
					var data bytes.Buffer
					if err := nbt.WriteUnnamedSeq(&data, fields, []string{"joint", "name", "pool", "final_state", "placement_priority", "selection_priority", "target"}); err != nil {
						t.Fatal(err)
					}
					var body protocol.Buffer
					body.Position(dest[0], dest[1], dest[2])
					body.VarInt(31)
					body.Raw(data.Bytes())
					if len(updates) != 1 || !bytes.Equal(updates[0], body.Bytes()) {
						t.Fatalf("%s unexpected block entity data (%d packets)", msg, len(updates))
					}
					fields["components"] = map[string]any{}
					if got := editorBlockTag(m, dest, nil); !reflect.DeepEqual(got, fields) {
						t.Fatalf("%s anchor %v", msg, got)
					}
				}
			}
			if dest != pos {
				if got := editorBlockTag(m, pos, nil); !reflect.DeepEqual(got, installed) {
					t.Fatalf("%s altered the controller", msg)
				}
			}
		}
		const target, pool = "demo:anchor", "demo:cell"
		admin := actors[0]
		east := [3]int32{9, -51, 8}
		for _, x := range []struct {
			orientation string
			dest        [3]int32
			depth       int32
			keep        byte
			state       int32
		}{
			{"east_up", east, 0, 0, 0}, {"east_up", east, -1, 0, 0}, {"east_up", east, 1, 0, 2338}, {"east_up", east, 1, 255, 21732},
			{"west_up", [3]int32{7, -51, 8}, 2, 2, 21732}, {"south_up", [3]int32{8, -51, 9}, 1, 0, 2338},
			{"north_up", [3]int32{8, -51, 7}, 1, 1, 21732}, {"down_north", [3]int32{8, -52, 8}, 1, 0, 2338},
			{"up_north", pos, 1, 0, 2338}, {"up_south", pos, 1, 128, 21732},
			{"east_up", east, 2147483647, 0, 2338}, {"west_up", [3]int32{7, -51, 8}, -2147483648, 0, 0},
		} {
			run(admin, x.orientation, x.dest, x.depth, x.keep, target, pool, pos, x.state)
		}
		for _, a := range actors[1:] {
			var state int32
			if a.level >= 2 {
				state = 2338
			}
			run(a, "east_up", east, 1, 0, target, pool, pos, state)
		}
		for _, mode := range []string{"survival", "adventure", "spectator", "creative"} {
			movingBorderReply(t, m.command("gamemode "+mode), "commands.gamemode.success.self")
			noteUseCondition(t, m.movingBorderDriver, "if entity @s[gamemode="+mode+"]")
			var state int32
			if mode == "creative" {
				state = 2338
			}
			run(admin, "east_up", east, 1, 0, target, pool, pos, state)
		}
		run(admin, "east_up", east, 1, 0, "demo:missing", pool, pos, 0)
		run(admin, "east_up", east, 1, 0, target, "demo:missing", pos, 0)
		run(admin, "east_up", east, 1, 0, target, "minecraft:empty", pos, 0)
		run(admin, "east_up", east, 1, 0, target, pool, [3]int32{8, -49, 8}, 0)
		run(admin, "east_up", east, 1, 0, target, pool, [3]int32{8, -61, 8}, 0)
		run(admin, "east_up", east, 1, 0, target, pool, [3]int32{33554431, 2047, -33554432}, 0)
		run(admin, "east_up", east, 1, 0, target, pool, pos, 2338)
	})
}
