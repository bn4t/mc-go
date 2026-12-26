//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Compare complete command arguments, including the entity hover value
// and all the colored tokens in the rendered save.
func cartReplyCheck(t *testing.T, d *combatClock, vanilla *[][]any) func(string, string) {
	t.Helper()
	record := *vanilla == nil
	index := 0
	return func(cmd, key string) {
		t.Helper()
		args := relReplies(t, d, cmd, key)[0]
		if record {
			*vanilla = append(*vanilla, args)
		} else if !reflect.DeepEqual(args, (*vanilla)[index]) {
			t.Fatalf("%q argument mismatch at reply %d: got %v want %v", cmd, index, args, (*vanilla)[index])
		}
		index++
	}
}

func TestMinecartDisplayParity(t *testing.T) {
	// Complete metadata after the entity ID. A non-default field is
	// sent at pairing and again in the first tracker update.
	const gravel = "0b0f7c0c010dff"
	const noState = "0b0f00ff"
	const six = "0c0106ff"
	type example struct{ kind, fields, spawn, edited, removed string }
	groups := []struct {
		merge, remove string
		cases         []example
	}{
		{"{DisplayState:{Name:gravel},DisplayOffset:13}", "DisplayState", []example{
			{"minecart", "", "", gravel, noState},
			{"minecart", "DisplayOffset:0", "0c0100ff", gravel, noState},
			{"minecart", "DisplayOffset:6", "", gravel, noState},
			{"minecart", "DisplayOffset:-30", "0c01e2ffffff0fff", gravel, noState},
			{"minecart", "DisplayOffset:2000", "0c01d00fff", gravel, noState},
			{"minecart", "DisplayState:{Name:stone}", "0b0f01ff", gravel, noState},
			{"minecart", "DisplayState:{Name:oak_log,Properties:{axis:x}}", "0b0f8801ff", gravel, noState},
			{"minecart", "DisplayState:{Name:oak_log,Properties:{axis:z}},DisplayOffset:18", "0b0f8a010c0112ff", gravel, noState},
			{"minecart", "DisplayState:{Name:oak_log,Properties:{axis:bad}}", "0b0f8901ff", gravel, noState},
			{"minecart", "DisplayState:{Name:made_up},DisplayOffset:19", "0c0113ff", gravel, noState},
			{"minecart", "DisplayState:{Name:air}", noState, gravel, noState},
			{"minecart", "DisplayState:\"abc\",DisplayOffset:3.5d", "0c0103ff", gravel, noState},
			{"minecart", "DisplayState:{Name:oak_stairs,Properties:{facing:south,half:top,waterlogged:'true'}},DisplayOffset:-1.1d", "0b0fd71e0c01feffffff0fff", gravel, noState},
			{"minecart", "DisplayState:{},DisplayOffset:0L", "0c0100ff", gravel, noState},
			{"minecart", "DisplayState:{Name:oak_sign,Properties:{rotation:4}},DisplayOffset:10", "0b0fe8290c010aff", gravel, noState},
			{"minecart", "EggLayTime:731,Color:5b,FakeInfo:22,NoAI:1b,Health:13f,ShouldDropItem:1b", "", gravel, noState},
			{"minecart", "CustomDisplayTile:1b,DisplayTile:3,CustomDisplay:1b", "", gravel, noState},
			{"minecart", "DisplayState:{Name:gold_block},DisplayOffset:12,CustomDisplayTile:0b", "0b0fa2120c010cff", gravel, noState},
			{"chest_minecart", "DisplayState:{Name:gold_block},DisplayOffset:12,CustomDisplayTile:0b,EggLayTime:731,Color:5b", "0b0fa2120c010cff", gravel, noState},
			{"furnace_minecart", "DisplayState:{Name:gold_block},DisplayOffset:12,CustomDisplayTile:0b,EggLayTime:731,Color:5b", "0b0fa2120c010cff", gravel, noState},
			{"hopper_minecart", "DisplayState:{Name:gold_block},DisplayOffset:12,CustomDisplayTile:0b,EggLayTime:731,Color:5b", "0b0fa2120c010cff", gravel, noState},
			{"tnt_minecart", "DisplayState:{Name:gold_block},DisplayOffset:12,CustomDisplayTile:0b,EggLayTime:731,Color:5b", "0b0fa2120c010cff", gravel, noState},
			{"spawner_minecart", "DisplayState:{Name:gold_block},DisplayOffset:12,CustomDisplayTile:0b,EggLayTime:731,Color:5b", "0b0fa2120c010cff", gravel, noState},
			{"command_block_minecart", "DisplayState:{Name:gold_block},DisplayOffset:12,CustomDisplayTile:0b,EggLayTime:731,Color:5b", "0b0fa2120c010cff", gravel, noState},
			{"oak_boat", "DisplayState:{Name:gold_block},DisplayOffset:12,CustomDisplayTile:0b,EggLayTime:731,Color:5b", "", "", ""},
			{"bamboo_chest_raft", "DisplayState:{Name:gold_block},DisplayOffset:12,CustomDisplayTile:0b,EggLayTime:731,Color:5b", "", "", ""},
		}},
		{`{DisplayState:{Name:gravel},DisplayOffset:13,Command:"say two",NoGravity:0b}`, "DisplayOffset", []example{
			{"minecart", "", "", gravel, six},
			{"minecart", "DisplayOffset:6", "", gravel, six},
			{"chest_minecart", "", "", gravel, "0c0108ff"},
			{"chest_minecart", "DisplayOffset:6", six, gravel, "0c0108ff"},
			{"furnace_minecart", "", "", gravel, six},
			{"furnace_minecart", "DisplayOffset:6", "", gravel, six},
			{"hopper_minecart", "", "", gravel, "0c0101ff"},
			{"hopper_minecart", "DisplayOffset:6", six, gravel, "0c0101ff"},
			{"tnt_minecart", "", "", gravel, six},
			{"tnt_minecart", "DisplayOffset:6", "", gravel, six},
			{"spawner_minecart", "", "", gravel, six},
			{"spawner_minecart", "DisplayOffset:6", "", gravel, six},
			{"command_block_minecart", "", "", "0b0f7c0c010d0d04077361792074776fff", six},
			{"command_block_minecart", "DisplayOffset:6", "", "0b0f7c0c010d0d04077361792074776fff", six},
			{"minecart", "DisplayState:{Name:oak_sign}", "0b0fe829ff", gravel, six},
			{"minecart", "DisplayState:{Name:oak_sign,Properties:{rotation:'4'}}", "0b0fe029ff", gravel, six},
			{"minecart", "DisplayState:{Name:oak_sign,Properties:{rotation:4}}", "0b0fe829ff", gravel, six},
			{"minecart", "DisplayState:{Name:oak_sign,Properties:{rotation:'no'}}", "0b0fe829ff", gravel, six},
			{"minecart", "DisplayState:{Name:oak_stairs,Properties:{facing:north,half:up,waterlogged:'true',abc:5}}", "0b0fcd1eff", gravel, six},
			{"minecart", "DisplayState:{Name:oak_stairs,Properties:{facing:north,half:top,waterlogged:1b}}", "0b0fc41eff", gravel, six},
			{"minecart", "DisplayState:{Name:oak_log,Properties:{axis:x,extra:'hey'}}", "0b0f8801ff", gravel, six},
			{"minecart", "DisplayState:{Name:oak_log,Properties:17}", "0b0f8901ff", gravel, six},
			{"minecart", "DisplayState:{Name:oak_log,Properties:{axis:1}}", "0b0f8901ff", gravel, six},
			{"minecart", "DisplayState:{Name:oak_log,Properties:{axis:z},Color:5b}", "0b0f8a01ff", gravel, six},
			{"command_block_minecart", "DisplayState:{Name:stone},DisplayOffset:14,Command:\"say hi\",NoGravity:1b", "0508010b0f010c010e0d0406736179206869ff", "0508000b0f7c0c010d0d04077361792074776fff", six},
			{"minecart", "DisplayState:{Name:stone},DisplayOffset:12,NoGravity:1b,Silent:1b", "0408010508010b0f010c010cff", "0508000b0f7c0c010dff", six},
			{"oak_boat", "DisplayState:{Name:stone},DisplayOffset:12,NoGravity:1b,Silent:1b", "040801050801ff", "050800ff", ""},
		}},
	}
	var vanilla [][]any
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		const clock = "cartClock"
		d.command("scoreboard objectives add "+clock+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		d.waitForPlayerClock(clock)
		check := cartReplyCheck(t, d, &vanilla)
		index := 0
		for _, group := range groups {
			for _, tc := range group.cases {
				tag := fmt.Sprintf("D%d", index)
				sel := "@e[tag=" + tag + ",limit=1]"
				var id int32
				var frames []string
				d.observe = func(p conformance.Packet) {
					r := protocol.NewPacketReader(p.Data)
					switch p.ID {
					case server.IDPlaySpawnEntity:
						n, a := r.VarInt()
						_, b := r.UUID()
						kind, c := r.VarInt()
						if a != nil || b != nil || c != nil {
							t.Fatalf("malformed spawn %x", p.Data)
						}
						if kind == mustEType(t, tc.kind) {
							if id != 0 || n <= 0 {
								t.Fatalf("extra %s id %d", tag, n)
							}
							id = n
						}
					case server.IDPlayEntityMetadata:
						n, err := r.VarInt()
						if err != nil {
							t.Fatal(err)
						}
						if n != id || id == 0 {
							return
						}
						body, _ := r.Read(r.Remaining())
						frames = append(frames, fmt.Sprintf("%x", body))
					}
				}
				read := func(phase, body string, repeats int) {
					t.Helper()
					d.waitPlayerFrames(clock, 3)
					check("data get entity "+sel, "commands.data.entity.query")
					var want []string
					if body != "" {
						for range repeats {
							want = append(want, body)
						}
					}
					if id == 0 || !slices.Equal(frames, want) {
						t.Fatalf("%s %s %s entity %d metadata %q want %q", tag, tc.kind, phase, id, frames, want)
					}
					frames = nil
				}
				fields := ""
				if tc.fields != "" {
					fields = "," + tc.fields
				}
				check(fmt.Sprintf("summon %s 7 -59 8 {Tags:[%s],UUID:[I;251,30,22,%d]%s}", tc.kind, tag, index, fields), "commands.summon.success")
				read("spawn", tc.spawn, 2)
				check("data merge entity "+sel+" "+group.merge, "commands.data.entity.modified")
				read("merge", tc.edited, 1)
				key := "commands.data.entity.modified"
				if tc.removed == "" {
					key = "commands.data.merge.failed"
				}
				check("data remove entity "+sel+" "+group.remove, key)
				read("remove", tc.removed, 1)
				d.observe = nil
				index++
			}
		}
	})
}

func TestMinecartStatePropertiesParity(t *testing.T) {
	var vanilla [][]any
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		const sel = "@e[tag=Cart,limit=1]"
		check := cartReplyCheck(t, d, &vanilla)
		for i, name := range []string{
			"oak_stairs", "oak_door", "oak_trapdoor", "oak_fence_gate", "cobblestone_wall",
			"iron_bars", "vine", "glow_lichen", "sculk_vein", "tripwire",
			"tripwire_hook", "redstone_wire", "pointed_dripstone", "piston_head", "repeater",
			"comparator", "observer", "rail", "powered_rail", "campfire",
			"oak_sign", "oak_wall_sign", "mangrove_leaves", "water", "snow",
			"cave_vines", "candle", "sea_pickle", "pink_petals", "piston",
			"jigsaw", "structure_block", "lectern", "chiseled_bookshelf", "copper_bulb",
			"lightning_rod", "scaffolding", "oak_slab", "end_portal_frame", "red_bed",
			"chest", "mossy_stone_brick_stairs",
		} {
			check(fmt.Sprintf("summon minecart 7 -59 8 {Tags:[Cart],UUID:[I;94,30,22,%d],DisplayState:{Name:%s}}", i, name), "commands.summon.success")
			check("data get entity "+sel+" DisplayState", "commands.data.entity.query")
			check("data get entity "+sel+" DisplayState.Properties", "commands.data.entity.query")
			d.command("kill "+sel, "commands.kill.success.single")
		}
	})
}
