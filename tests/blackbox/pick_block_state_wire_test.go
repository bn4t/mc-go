//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// The source cell is within reach. A strict fill lets an otherwise
// unsupported state, such as a wall torch, survive the observation.
// Each request follows a confirmed placement and an empty inventory.
type blockPickProbe struct {
	*entityReachProbe
	state int32
}

func (p *blockPickProbe) prepare(input string) {
	t := p.t
	t.Helper()
	for _, command := range []string{"clear @s", "fill 2 -60 0 2 -60 0 " + input + " strict"} {
		if err := p.client.Command(command); err != nil {
			t.Fatal(err)
		}
	}
	noteUseCondition(t, p.movingBorderDriver, "if block 2 -60 0 "+strings.Split(input, "{")[0])
	p.expectEmptyHand(input)
}

func (p *blockPickProbe) expectEmptyHand(input string) {
	t := p.t
	t.Helper()
	before := p.query(p.client.EntityID, nil)
	inv, ok := before["Inventory"].(nbt.List)
	if !ok || len(inv.Items) != 0 || before["SelectedItemSlot"] != int32(0) {
		t.Fatalf("%s bad initial inventory %v, selected %v", input, inv, before["SelectedItemSlot"])
	}
	p.state++ // The clear command also reconciles the cursor.
}

func (p *blockPickProbe) pick(input string, flag byte) (string, []byte, map[string]any) {
	t := p.t
	t.Helper()
	p.prepare(input)
	return p.pickPrepared(input, flag)
}

func (p *blockPickProbe) pickPrepared(input string, flag byte) (string, []byte, map[string]any) {
	t := p.t
	t.Helper()
	var b protocol.Buffer
	b.Position(2, -60, 0)
	b.Byte(flag)
	var packets []conformance.Packet
	watch := func(q conformance.Packet) {
		switch q.ID {
		case server.IDPlaySetHeldItemCB, server.IDPlaySetPlayerInventory, server.IDPlayContainerSlot, server.IDPlayContainerContent, server.IDPlaySetCursorItem, server.IDPlayDisconnect:
			packets = append(packets, q)
		}
	}
	sendChatWirePacket(t, p.client, server.IDPlayPickItemFromBlockSB, b.Bytes())
	// A numbered entity read runs behind the pick on the same queue.
	after := p.query(p.client.EntityID, watch)
	inv, ok := after["Inventory"].(nbt.List)
	if !ok || after["SelectedItemSlot"] != int32(0) {
		t.Fatalf("%s missing inventory or wrong selection %v", input, after["SelectedItemSlot"])
	}
	if len(inv.Items) == 0 && len(packets) == 0 {
		return "air", nil, nil
	}
	if len(inv.Items) != 1 || len(packets) != 2 || packets[0].ID != server.IDPlaySetHeldItemCB || !bytes.Equal(packets[0].Data, []byte{0}) || packets[1].ID != server.IDPlayContainerSlot {
		t.Fatalf("%s inventory %v, packets %v", input, inv, packets)
	}
	p.state++
	var header protocol.Buffer
	header.VarInt(0)
	header.VarInt(p.state)
	header.Short(36)
	raw := packets[1].Data
	if !bytes.HasPrefix(raw, header.Bytes()) {
		t.Fatalf("%s slot %x, expected header %x", input, raw, header.Bytes())
	}
	p.state++ // The next clear removes the picked stack.
	item, _ := inv.Items[0].(map[string]any)
	name, ok := item["id"].(string)
	if !ok || item["Slot"] != int8(0) || item["count"] != int32(1) || !strings.HasPrefix(name, "minecraft:") {
		t.Fatalf("%s bad inventory stack %#v", input, item)
	}
	return strings.TrimPrefix(name, "minecraft:"), raw[len(header.Bytes()):], item
}

// A row binds the source block, the queried item name and the exact
// encoded slot body. No response is recorded as air and a dash.
func TestPickBlockCatalogParity(t *testing.T) {
	seen := map[string]bool{}
	var names []string
	for i := 0; i < world.StateCount(); i++ {
		name, ok := world.StateOwner(world.Block(i))
		if !ok {
			t.Fatalf("state %d has no owner", i)
		}
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	sort.Strings(names)
	if len(names) != 1196 {
		t.Fatalf("found %d blocks", len(names))
	}
	const name = "PickEvery"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	const digest = "290e11aebaf5bfeaaeb1e271835de272f3e0fdefbb2e529f64df97294518136b"
	var oracle []string
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Minute)
			defer cancel()
			c := compactSaveOpen(t, ctx, host.addr, 776, name)
			d := &movingBorderDriver{t: t, ctx: ctx, client: c}
			placeNoteUsePlayer(t, ctx, c, [3]float64{0.5, -60, 0.5})
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			age := d.age()
			p := blockPickProbe{entityReachProbe: &entityReachProbe{movingBorderDriver: d}, state: 1}
			h := sha256.New()
			empty := 0
			for i, block := range names {
				item, body, fields := p.pick(block, 0)
				stack := fmt.Sprintf("%x", body)
				if item == "air" {
					empty++
					stack = "-"
				} else {
					if len(fields) != 3 {
						t.Fatalf("%s unexpected components %#v", block, fields)
					}
					if id, found := world.ItemID(item); !found || !bytes.Equal(body, blockPickPlain(id)) {
						t.Fatalf("%s %s slot %x", block, item, body)
					}
				}
				line := fmt.Sprintf("%s\t%s\t%s\n", block, item, stack)
				if host.name == "vanilla" {
					oracle = append(oracle, line)
				} else if len(oracle) == len(names) && line != oracle[i] {
					t.Errorf("row %d got %q, want %q", i, line, oracle[i])
				}
				fmt.Fprint(h, line)
			}
			d.expectAge(age)
			got := fmt.Sprintf("%x", h.Sum(nil))
			t.Logf("%d picks, %d silent, SHA-256 %s", len(names), empty, got)
			if got != digest || empty != 13 {
				t.Fatal("block pick catalog changed")
			}
		})
	}
}

func blockPickPlain(id int32) []byte {
	var want protocol.Buffer
	want.VarInt(1)
	want.VarInt(id)
	want.VarInt(0)
	want.VarInt(0)
	return want.Bytes()
}

func TestPickBlockPropertyParity(t *testing.T) {
	cases := []struct{ block, item string }{
		{"oak_log[axis=x]", "oak_log"},
		{"oak_stairs[facing=south,half=top]", "oak_stairs"},
		{"chest[facing=west]", "chest"},
		{"red_shulker_box[facing=down]", "red_shulker_box"},
		{"barrel[facing=east]", "barrel"},
		{"water[level=0]", "air"},
		{"water[level=4]", "air"},
		{"lava[level=0]", "air"},
		{"redstone_wire[power=4]", "redstone"},
		{"wall_torch[facing=north]", "torch"},
		{"redstone_wall_torch[lit=false]", "redstone_torch"},
		{"oak_sign[rotation=3]", "oak_sign"},
		{"light[level=5]", "light"},
		{"light[level=0]", "light"},
		{"light[level=15]", "light"},
		{"snow[layers=5]", "snow"},
		{"candle[candles=3]", "candle"},
		{"cake[bites=4]", "cake"},
		{"farmland[moisture=7]", "farmland"},
		{"grass_block[snowy=true]", "grass_block"},
		{"tall_grass[half=upper]", "tall_grass"},
		{"sunflower[half=upper]", "sunflower"},
		{"cave_vines[berries=true]", "glow_berries"},
		{"pitcher_crop[age=4]", "pitcher_pod"},
		{"wheat[age=6]", "wheat_seeds"},
		{"carrots[age=7]", "carrot"},
		{"cocoa[age=1]", "cocoa_beans"},
		{"bee_nest[honey_level=5]", "bee_nest"},
		{"respawn_anchor[charges=4]", "respawn_anchor"},
		{"composter[level=2]", "composter"},
		{"piston[extended=true]", "piston"},
		{"sticky_piston[extended=true]", "sticky_piston"},
		{"red_bed[part=head]", "red_bed"},
		{"oak_door[half=upper]", "oak_door"},
		{"iron_door[open=true]", "iron_door"},
		{"structure_block[mode=corner]", "structure_block"},
		{"stone_slab[type=double]", "stone_slab"},
		{"redstone_lamp[lit=true]", "redstone_lamp"},
		{"repeater[powered=true]", "repeater"},
		{"comparator[mode=subtract]", "comparator"},
		{"oak_leaves[persistent=true]", "oak_leaves"},
		{"sea_pickle[pickles=3]", "sea_pickle"},
		{"turtle_egg[eggs=3]", "turtle_egg"},
		{"pink_petals[flower_amount=3]", "pink_petals"},
		{"wildflowers[flower_amount=4]", "wildflowers"},
		{"leaf_litter[segment_amount=3]", "leaf_litter"},
		{"rail[shape=north_east]", "rail"},
		{"redstone_ore[lit=true]", "redstone_ore"},
		{"campfire[lit=false]", "campfire"},
		{"light[level=1]", "light"},
		{"light[level=2]", "light"},
		{"light[level=3]", "light"},
		{"light[level=4]", "light"},
		{"light[level=6]", "light"},
		{"light[level=7]", "light"},
		{"light[level=8]", "light"},
		{"light[level=9]", "light"},
		{"light[level=10]", "light"},
		{"light[level=11]", "light"},
		{"light[level=12]", "light"},
		{"light[level=13]", "light"},
		{"light[level=14]", "light"},
		{"piston_head[type=sticky]", "sticky_piston"},
		{"piston_head[type=sticky,short=true]", "sticky_piston"},
		{"piston_head[type=normal,short=true]", "piston"},
		{"water_cauldron[level=3]", "cauldron"},
		{"powder_snow_cauldron[level=1]", "cauldron"},
		{"oak_stairs[facing=west,half=top,waterlogged=true]", "oak_stairs"},
		{"water[level=8]", "air"},
		{"lava[level=4]", "air"},
		{"bamboo[age=1]", "bamboo"},
		{"moving_piston[type=sticky]", "air"},
		{"snow[layers=8]", "snow"},
		{"cake[bites=6]", "cake"},
		{"cave_vines_plant[berries=true]", "glow_berries"},
		{"tripwire[disarmed=true]", "string"},
		{"mushroom_stem[up=false]", "mushroom_stem"},
		{"sea_pickle[pickles=4,waterlogged=true]", "sea_pickle"},
		{"dried_ghast[hydration=3]", "dried_ghast"},
		{"flowering_azalea_leaves[distance=4]", "flowering_azalea_leaves"},
		{"turtle_egg[hatch=2]", "turtle_egg"},
	}
	runEntityReach(t, "PickVariants", func(m *entityReachProbe) {
		t := m.t
		p := blockPickProbe{entityReachProbe: m, state: 1}
		for _, x := range cases {
			name, body, fields := p.pick(x.block, 0)
			if name != x.item {
				t.Fatalf("%s yielded %s, want %s", x.block, name, x.item)
			}
			if name == "air" {
				continue
			}
			level := ""
			if name == "light" {
				level, _, _ = strings.Cut(strings.TrimPrefix(x.block, "light[level="), "]")
				level, _, _ = strings.Cut(level, ",")
				if level == "15" {
					level = ""
				}
			}
			p.checkState(x.block, name, body, fields, "level", level)
		}
	})
}

func (p *blockPickProbe) checkState(input, name string, body []byte, fields map[string]any, key, value string) {
	t := p.t
	t.Helper()
	id, ok := world.ItemID(name)
	if !ok {
		t.Fatal(name)
	}
	want := blockPickPlain(id)
	var tag any
	if value != "" {
		var stack protocol.Buffer
		stack.VarInt(1)
		stack.VarInt(id)
		stack.VarInt(1)
		stack.VarInt(0)
		stack.VarInt(76)
		stack.VarInt(1)
		stack.String(key)
		stack.String(value)
		want = stack.Bytes()
		tag = map[string]any{"minecraft:block_state": map[string]any{key: value}}
	}
	if !reflect.DeepEqual(fields["components"], tag) || !bytes.Equal(body, want) {
		t.Fatalf("%s components %#v and slot %x, want %#v and %x", input, fields, body, tag, want)
	}
}

func TestPickBlockComponentParity(t *testing.T) {
	runEntityReach(t, "PickStates", func(m *entityReachProbe) {
		p := blockPickProbe{entityReachProbe: m, state: 1}
		check := func(block, key, value, extra, want string, flag byte) {
			input := block + "[" + key + "=" + value + extra + "]"
			name, body, fields := p.pick(input, flag)
			if name != block {
				p.t.Fatalf("%s with flag %d gave %s", input, flag, name)
			}
			p.checkState(input, name, body, fields, key, want)
		}
		for _, mode := range []string{"log", "fail", "accept"} {
			check("test_block", "mode", mode, "", mode, 0)
		}
		check("test_block", "mode", "start", "", "", 0)
		for _, wax := range []string{"", "waxed_"} {
			for _, weather := range []string{"", "exposed_", "weathered_", "oxidized_"} {
				statue := wax + weather + "copper_golem_statue"
				for _, pose := range []string{"sitting", "running", "star"} {
					check(statue, "copper_golem_pose", pose, "", pose, 0)
				}
				check(statue, "copper_golem_pose", "standing", "", "", 0)
			}
		}
		for _, block := range []string{"bee_nest", "beehive"} {
			for _, level := range []string{"0", "1", "2", "3", "4", "5"} {
				check(block, "honey_level", level, "", "", 0)
				want := level
				if level == "0" {
					want = ""
				}
				check(block, "honey_level", level, "", want, 255)
			}
		}
		for _, flag := range []byte{0, 1} {
			check("light", "level", "8", ",waterlogged=true", "8", flag)
		}
	})
}
