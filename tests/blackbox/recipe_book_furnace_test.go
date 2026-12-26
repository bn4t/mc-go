//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/data"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// Read the display ID from the live grant. Map cloning contributes
// eight displays to one unlock.
func grantBookDisplay(m *entityReachProbe, recipe string) int32 {
	m.t.Helper()
	m.command("recipe take @s " + recipe)
	if err := m.client.Command("recipe give @s " + recipe); err != nil {
		m.t.Fatal(err)
	}
	var id int32 = -1
	noteUseFence(m.t, m.ctx, m.client, "grant-"+recipe, func(p conformance.Packet) {
		if p.ID != server.IDPlayRecipeBookAdd {
			return
		}
		r := protocol.NewPacketReader(p.Data)
		n, a := r.VarInt()
		first, b := r.VarInt()
		want := int32(1)
		if recipe == "map_cloning" {
			want = 8
		}
		if a != nil || b != nil || n != want || id != -1 {
			m.t.Fatalf("grant %s: %x", recipe, p.Data)
		}
		id = first
	})
	if id < 0 {
		m.t.Fatalf("no recipe grant for %s", recipe)
	}
	return id
}

type bookMenuCapture struct {
	m                              *entityReachProbe
	window, seq, firstState, state int32
	opened, acked                  bool
	seen                           []string
}

func (c *bookMenuCapture) observe(p conformance.Packet) {
	switch p.ID {
	case server.IDPlayOpenScreen:
		var err error
		c.window, err = protocol.NewPacketReader(p.Data).VarInt()
		if err != nil || c.window <= 0 {
			c.m.t.Fatalf("open %x", p.Data)
		}
	case server.IDPlayContainerContent:
		r := protocol.NewPacketReader(p.Data)
		id, a := r.VarInt()
		state, b := r.VarInt()
		if a != nil || b != nil || id != c.window {
			c.m.t.Fatalf("content %x for %d", p.Data, c.window)
		}
		c.opened = true
		c.state = state
	case server.IDPlayBlockChangedAck:
		seq, err := protocol.NewPacketReader(p.Data).VarInt()
		if err != nil || seq != c.seq {
			c.m.t.Fatalf("use ack %x, want %d", p.Data, c.seq)
		}
		c.acked = true
		return
	case server.IDPlayContainerSlot:
		r := protocol.NewPacketReader(p.Data)
		id, a := r.VarInt()
		state, b := r.VarInt()
		if a != nil || b != nil {
			c.m.t.Fatalf("slot header %x", p.Data)
		}
		if c.firstState < 0 {
			c.firstState = state
		}
		if id == c.window {
			c.state = state
		}
	case server.IDPlayContainerProperty, server.IDPlaySetPlayerInventory,
		server.IDPlaySetCursorItem, server.IDPlayContainerClose, server.IDPlayPlaceGhostRecipe:
	default:
		return
	}
	c.seen = append(c.seen, fmt.Sprintf("%x=%x", p.ID, p.Data))
}

func openBookMenu(m *entityReachProbe, seq int32) *bookMenuCapture {
	c := &bookMenuCapture{m: m, seq: seq}
	var use protocol.Buffer
	use.VarInt(0)
	use.Position(7, 162, 8)
	use.VarInt(1)
	use.Float(.5)
	use.Float(1)
	use.Float(.5)
	use.Bool(false)
	use.Bool(false)
	use.VarInt(seq)
	sendChatWirePacket(m.t, m.client, server.IDPlayUseItemOnSB, use.Bytes())
	waitNoteUsePacket(m.t, m.ctx, m.client, "book menu open", func(p conformance.Packet) bool {
		c.observe(p)
		return c.window > 0 && c.opened && c.acked
	})
	noteUseFence(m.t, m.ctx, m.client, "cook-opened", c.observe)
	return c
}

func (c *bookMenuCapture) place(id int32, all bool) {
	var b protocol.Buffer
	b.VarInt(c.window)
	b.VarInt(id)
	b.Bool(all)
	m := c.m
	sendChatWirePacket(m.t, m.client, server.IDPlayPlaceRecipeSB, b.Bytes())
	noteUseFence(m.t, m.ctx, m.client, fmt.Sprintf("recipe-%d-%t", id, all), c.observe)
}

func (c *bookMenuCapture) close() {
	var b protocol.Buffer
	b.VarInt(c.window)
	m := c.m
	sendChatWirePacket(m.t, m.client, server.IDPlayCloseContainerSB, b.Bytes())
	noteUseFence(m.t, m.ctx, m.client, "cook-closed", func(conformance.Packet) {})
}

func prepareBookMenu(m *entityReachProbe) {
	m.command("gamemode survival @s")
	m.command("fill 5 161 5 10 161 12 dirt")
	placeNoteUsePlayer(m.t, m.ctx, m.client, [3]float64{7.5, 162, 9.5})
}

func furnaceBookDrops(m *entityReachProbe) string {
	var counts []string
	for _, selector := range []string{"@e[type=item]", "@e[type=item,nbt={Item:{id:'minecraft:gold_ingot',count:4}}]", "@e[type=item,nbt={Item:{id:'minecraft:dirt',count:8}}]", "@e[type=item,nbt={Item:{id:'minecraft:raw_iron',count:3}}]"} {
		found := false
		for _, p := range m.command("execute if entity " + selector) {
			if p.ID != server.IDPlaySystemChatCB {
				continue
			}
			key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
			if !ok {
				continue
			}
			if key == "commands.execute.conditional.fail" || key == "commands.execute.conditional.pass_count" {
				counts = append(counts, fmt.Sprintf("%s%v", key, args))
				found = true
			}
		}
		if !found {
			m.t.Fatalf("missing item entity receipt %s", selector)
		}
	}
	return fmt.Sprint(counts)
}

type furnaceBookCase struct {
	name, station string
	setup         []string
	// A plus requests the maximum. A trailing digit selects a map display.
	steps string
	drops bool
}

var bookRecipeNames = map[string]string{
	"arrows":  "tipped_arrow",
	"blast":   "iron_ingot_from_blasting_raw_iron",
	"block":   "iron_ingot_from_iron_block",
	"bundle":  "black_bundle",
	"cabinet": "bookshelf",
	"camp":    "baked_potato_from_campfire_cooking",
	"chest":   "chest",
	"dye":     "leather_helmet_dyed",
	"glass":   "glass",
	"iron":    "iron_ingot_from_smelting_raw_iron",
	"maps":    "map_cloning",
	"oak":     "oak_planks",
	"potato":  "baked_potato",
	"shulker": "black_shulker_box",
	"smoke":   "baked_potato_from_smoking",
	"stick":   "stick",
	"stone":   "stone_slab_from_stone_stonecutting",
	"table":   "crafting_table",
	"torch":   "torch",
	"trim":    "dune_armor_trim_smithing_template_smithing_trim",
	"upgrade": "netherite_sword_smithing",
	"axe":     "wooden_axe",
	"bed":     "white_bed",
	"bowl":    "bowl",
	"button":  "oak_button",
	"door":    "oak_door",
	"fence":   "oak_fence",
	"hoe":     "wooden_hoe",
	"ladder":  "ladder",
	"paper":   "paper",
	"pick":    "wooden_pickaxe",
	"plate":   "oak_pressure_plate",
	"shovel":  "wooden_shovel",
	"sign":    "oak_sign",
	"slab":    "oak_slab",
	"stairs":  "oak_stairs",
	"sword":   "wooden_sword",
}

func runFurnaceBookCases(t *testing.T, actor string, cases []furnaceBookCase, digest string) {
	t.Helper()
	var reference []string
	runEntityReach(t, actor, func(m *entityReachProbe) {
		prepareBookMenu(m)
		enableInventoryClock(m)
		displays := map[string]int32{}
		var rows []string
		for i, tc := range cases {
			if i != 0 {
				m.command("gamemode survival @s")
				m.command("setblock 7 162 8 air")
				m.command("kill @e[type=item]")
			}
			m.command("clear @s")
			movingBorderReply(m.t, m.command("setblock 7 162 8 "+tc.station), "commands.setblock.success")
			steps := strings.Fields(tc.steps)
			for _, v := range steps {
				key := strings.TrimRight(strings.TrimPrefix(v, "+"), "01234567")
				if _, ok := displays[key]; !ok {
					recipe, exists := bookRecipeNames[key]
					if !exists {
						m.t.Fatal(key)
					}
					displays[key] = grantBookDisplay(m, recipe)
				}
			}
			for _, cmd := range tc.setup {
				m.command(cmd)
			}
			c := openBookMenu(m, 1721+int32(i))
			snapshot := func(label string) {
				// The furnace publishes changed slots on player ticks. A block
				// query can already reflect the edit before the slots arrive.
				waitInventoryFrames(m, c.observe)
				inv := m.query(m.client.EntityID, c.observe)["Inventory"]
				tag := editorBlockTag(m, [3]int32{7, 162, 8}, c.observe)
				drops := ""
				if tc.drops {
					drops = furnaceBookDrops(m)
				}
				row := fmt.Sprintf("%s %s %v %v time=%v cooked=%v recipes=%v drops=%s | %v", tc.name, label, inv, tag["Items"], tag["cooking_total_time"], tag["cooking_time_spent"], tag["RecipesUsed"], drops, c.seen)
				if reference != nil && reference[len(rows)] != row {
					m.t.Fatalf("%s %s\nvanilla %s\nmc-go %s", tc.name, label, reference[len(rows)], row)
				}

				rows = append(rows, row)
				c.seen = nil
			}
			snapshot("open")
			for j, v := range steps {
				key := strings.TrimPrefix(v, "+")
				offset := int32(0)
				if strings.HasPrefix(key, "maps") && len(key) == 5 {
					offset = int32(key[4] - '0')
					key = key[:4]
				}
				id := displays[key] + offset
				c.place(id, strings.HasPrefix(v, "+"))
				snapshot(fmt.Sprintf("%d-%s-%d", j, v, id))
			}
			c.close()
		}
		checkHiveRows(m.t, actor, rows, digest)
		if reference == nil {
			reference = rows
		}
	})
}

func TestFurnaceBookStationsParity(t *testing.T) {
	var cases []furnaceBookCase
	for _, station := range []string{"furnace", "blast_furnace", "smoker"} {
		cases = append(cases, furnaceBookCase{station, station, []string{
			"item replace entity @s hotbar.1 with raw_iron 14",
			"item replace entity @s hotbar.2 with potato 4",
			"item replace entity @s hotbar.3 with gravel 6",
			"item replace entity @s hotbar.4 with sand 2",
			"item replace entity @s hotbar.5 with iron_block 3",
			"item replace entity @s hotbar.6 with oak_log 8",
			"item replace entity @s hotbar.7 with oak_planks 4",
			"item replace block 7 162 8 container.0 with dirt 5",
			"item replace block 7 162 8 container.1 with coal 3",
			"item replace block 7 162 8 container.2 with gold_ingot 2",
		}, "iron iron +iron potato potato +potato glass glass +glass stick oak +oak block +block smoke smoke camp blast blast +blast iron iron", false})
	}
	runFurnaceBookCases(t, "BookStations", cases, "550bbfe07c73be66d9e8ace4e1bf653e6ed477a7140318e1f4f06e5ba6862f36")
}

func TestFurnaceBookProgressParity(t *testing.T) {
	cases := []furnaceBookCase{
		{"used input and output", "furnace", []string{
			"item replace entity @s hotbar.1 with raw_iron 10",
			"item replace block 7 162 8 container.0 with raw_iron 1",
			"item replace block 7 162 8 container.2 with iron_ingot 2",
		}, "iron iron +iron iron glass iron iron", false},
		{"partial progress", "furnace", []string{
			"item replace entity @s hotbar.2 with raw_iron 5",
			"item replace block 7 162 8 container.0 with raw_iron 2",
			"item replace block 7 162 8 container.1 with coal 3",
			"data merge block 7 162 8 {cooking_time_spent:67s,cooking_total_time:147s,RecipesUsed:{\"minecraft:iron_ingot_from_smelting_raw_iron\":2}}",
		}, "iron +iron potato glass iron", false},
		{"fuel and output", "furnace", []string{
			"item replace block 7 162 8 container.0 with raw_iron 1",
			"item replace block 7 162 8 container.1 with potato 3",
			"item replace block 7 162 8 container.2 with sand 6",
		}, "iron +iron glass glass potato stick iron iron potato glass", false},
		{"full input", "furnace", []string{
			"item replace entity @s hotbar.1 with raw_iron 16",
			"item replace entity @s hotbar.3 with potato 3",
			"item replace block 7 162 8 container.0 with raw_iron 64",
			"item replace block 7 162 8 container.2 with iron_ingot 2",
		}, "iron +iron potato iron +iron +potato glass", false},
	}
	runFurnaceBookCases(t, "BookProgress", cases, "07262e6ec93dcb958761f8d4893e469d11956eea9c20663fbbace4a8691d904c")
}

func TestFurnaceBookComponentsParity(t *testing.T) {
	cases := []furnaceBookCase{
		{"component variants", "furnace", []string{
			"item replace entity @s hotbar.1 with raw_iron[custom_name='Ingot'] 4",
			"item replace entity @s hotbar.2 with raw_iron[max_stack_size=4] 4",
			"item replace entity @s hotbar.3 with raw_iron[custom_data={a:1}] 10",
			"item replace entity @s hotbar.4 with potato[max_stack_size=99] 90",
			"item replace entity @s hotbar.5 with potato[max_stack_size=99] 12",
			"item replace entity @s hotbar.7 with potato 36",
		}, "iron +iron iron +potato potato glass iron iron potato potato +potato", false},
		{"named and enchanted", "furnace", []string{
			"item replace entity @s hotbar.1 with raw_iron[custom_name='Tagged'] 5",
			"item replace entity @s hotbar.2 with potato[custom_data={a:1}] 8",
			"item replace entity @s hotbar.3 with red_sand[enchantments={unbreaking:1}] 6",
		}, "iron +iron potato +potato glass +glass", false},
		{"hotbar and main storage", "furnace", []string{
			"item replace entity @s hotbar.5 with gravel 7",
			"item replace entity @s hotbar.6 with sand 2",
			"item replace entity @s inventory.2 with raw_iron 5",
			"item replace entity @s hotbar.7 with raw_iron 4",
			"item replace entity @s hotbar.2 with potato 15",
			"item replace entity @s inventory.3 with potato 34",
		}, "glass glass glass glass +glass iron iron iron +iron potato +potato glass iron glass", false},
		{"custom stack limits", "furnace", []string{
			"item replace entity @s hotbar.2 with raw_iron[max_stack_size=4] 4",
			"item replace entity @s hotbar.3 with raw_iron[max_stack_size=4] 3",
			"item replace entity @s hotbar.7 with potato[max_stack_size=99] 98",
		}, "iron iron iron iron iron +iron potato +potato potato glass iron +iron", false},
	}
	runFurnaceBookCases(t, "BookComponents", cases, "db47cfbbfa8bd491ecd4c72181b3acb334c9b5c7297aff59af25f09573b60035")
}

func TestFurnaceBookCapacityParity(t *testing.T) {
	cases := []furnaceBookCase{
		{"no space for input", "furnace", []string{
			"give @s cobblestone 2304",
			"item replace entity @s hotbar.1 with raw_iron 5",
			"item replace entity @s hotbar.3 with potato 3",
			"item replace block 7 162 8 container.0 with dirt 8",
		}, "glass potato iron +iron +potato glass", false},
		{"no room for output", "furnace", []string{
			"give @s cobblestone 2304",
			"item replace entity @s hotbar.1 with raw_iron 5",
			"item replace entity @s hotbar.3 with potato 3",
			"item replace block 7 162 8 container.0 with raw_iron 2",
			"item replace block 7 162 8 container.2 with gold_ingot 4",
		}, "glass potato iron +iron +potato glass", false},
		{"offhand merge", "furnace", []string{
			"item replace entity @s weapon.offhand with raw_iron 4",
			"item replace block 7 162 8 container.0 with raw_iron 3",
			"item replace entity @s hotbar.2 with potato 4",
			"item replace entity @s hotbar.5 with potato 4",
			"item replace entity @s inventory.4 with potato 3",
		}, "iron potato iron +iron glass potato +potato", true},
		{"creative overflow", "furnace", []string{
			"give @s cobblestone 2304",
			"item replace entity @s hotbar.1 with raw_iron 5",
			"item replace block 7 162 8 container.0 with dirt 8",
			"item replace block 7 162 8 container.2 with gold_ingot 4",
			"gamemode creative @s",
		}, "iron glass", true},
		{"survival overflow", "furnace", []string{
			"give @s cobblestone 2304",
			"item replace entity @s hotbar.1 with raw_iron 5",
			"item replace block 7 162 8 container.0 with raw_iron 2",
			"item replace block 7 162 8 container.2 with gold_ingot 4",
		}, "glass iron", true},
		{"partial merge", "furnace", []string{
			"give @s cobblestone 2304",
			"item replace entity @s hotbar.1 with raw_iron 62",
			"item replace block 7 162 8 container.0 with raw_iron 5",
			"item replace block 7 162 8 container.2 with gold_ingot 4",
		}, "glass iron +iron", true},
	}
	runFurnaceBookCases(t, "BookCapacity", cases, "0ffb2f3bb5989ab95bd0c307c494af2955d15728bc3aec5bf6d67811d7ded3e7")
}

func TestFurnaceBookPreviewParity(t *testing.T) {
	cases := []furnaceBookCase{
		{"craftable wrong menu", "furnace", []string{
			"item replace entity @s hotbar.1 with raw_iron 5",
			"item replace entity @s hotbar.3 with iron_block 8",
			"item replace entity @s hotbar.4 with oak_log 4",
			"item replace entity @s hotbar.5 with oak_planks 8",
			"item replace block 7 162 8 container.0 with raw_iron 1",
			"item replace block 7 162 8 container.2 with gold_ingot 4",
		}, "stick +stick oak block iron glass iron", false},
		{"unavailable displays", "furnace", []string{
			"item replace block 7 162 8 container.0 with dirt 3",
			"item replace block 7 162 8 container.2 with gold_ingot 2",
		}, "stone upgrade trim dye bundle arrows shulker table torch cabinet chest", false},
		{"supplied displays", "furnace", []string{
			"item replace block 7 162 8 container.0 with dirt 3",
			"item replace block 7 162 8 container.2 with gold_ingot 2",
			"item replace entity @s hotbar.0 with stone 5",
			"item replace entity @s hotbar.1 with netherite_upgrade_smithing_template",
			"item replace entity @s hotbar.2 with diamond_sword",
			"item replace entity @s hotbar.3 with netherite_ingot",
			"item replace entity @s hotbar.4 with dune_armor_trim_smithing_template",
			"item replace entity @s hotbar.5 with iron_chestplate",
			"item replace entity @s hotbar.6 with iron_ingot",
			"item replace entity @s hotbar.7 with leather_helmet",
			"item replace entity @s hotbar.8 with black_dye 4",
			"item replace entity @s inventory.0 with bundle",
			"item replace entity @s inventory.1 with shulker_box",
			"item replace entity @s inventory.2 with lingering_potion",
			"item replace entity @s inventory.3 with arrow 8",
			"item replace entity @s inventory.4 with oak_planks 9",
			"item replace entity @s inventory.5 with book 4",
			"item replace entity @s inventory.6 with coal",
			"item replace entity @s inventory.7 with stick 4",
		}, "stone upgrade trim dye bundle arrows shulker table torch cabinet chest", false},
		{"missing maps", "furnace", []string{
			"item replace block 7 162 8 container.0 with dirt 2",
		}, "maps maps1 maps3 +maps7", false},
		{"one blank map", "furnace", []string{
			"item replace block 7 162 8 container.0 with dirt 2",
			"item replace entity @s hotbar.1 with filled_map[map_id=5]",
			"item replace entity @s hotbar.2 with map",
		}, "maps7 maps3 maps1 maps +maps7", false},
		{"all blank maps", "furnace", []string{
			"item replace block 7 162 8 container.0 with dirt 2",
			"item replace entity @s hotbar.1 with filled_map[map_id=5]",
			"item replace entity @s hotbar.2 with map 11",
		}, "maps7 maps3 maps1 maps +maps7", false},
		{"seven blank maps", "furnace", []string{
			"item replace block 7 162 8 container.0 with dirt 2",
			"item replace entity @s hotbar.1 with filled_map[map_id=5]",
			"item replace entity @s hotbar.2 with map 7",
		}, "maps +maps7 maps6 +maps3 maps1 maps2 maps4 maps5", false},
		{"eight blank maps", "furnace", []string{
			"item replace block 7 162 8 container.0 with dirt 2",
			"item replace entity @s hotbar.1 with filled_map[map_id=5]",
			"item replace entity @s hotbar.2 with map 8",
		}, "maps +maps7 maps6 +maps3 maps1 maps2 maps4 maps5", false},
	}
	runFurnaceBookCases(t, "BookPreview", cases, "7c06215ee7673f3054eba1fa070cc525011a5358545074db20f652e6559ad84f")
}

// Vanilla can pick different alternatives across fresh processes.
// Require the chosen item in the furnace and one matching debit,
// with exactly two ordered slot packets and no silent extra edits.
func TestFurnaceBookAlternativesParity(t *testing.T) {
	runEntityReach(t, "CookOrder", func(m *entityReachProbe) {
		prepareBookMenu(m)
		enableInventoryClock(m)
		movingBorderReply(m.t, m.command("setblock 7 162 8 furnace"), "commands.setblock.success")
		c := openBookMenu(m, 1721)
		reads := 0
		for _, name := range []string{"charcoal", "copper_nugget_from_smelting", "glass", "gold_nugget_from_smelting", "iron_nugget_from_smelting", "leaf_litter"} {
			recipe, ok := data.RecipeByID(name)
			if !ok || len(recipe.Ingredients) != 1 {
				m.t.Fatal(name)
			}
			ids := recipe.Ingredients[0].Items
			display := grantBookDisplay(m, name)
			for _, reverse := range []bool{false, true} {
				m.command("clear @s")
				have := map[string]int{}
				for i, x := range ids {
					if reverse {
						x = ids[len(ids)-1-i]
					}
					dest := fmt.Sprintf("hotbar.%d", i)
					if i >= 9 {
						dest = fmt.Sprintf("inventory.%d", i-9)
					}
					movingBorderReply(m.t, m.command("item replace entity @s "+dest+" with "+x), "commands.item.entity.set.success.single")
					have["minecraft:"+x] = i
				}
				waitInventoryFrames(m, c.observe)
				for i := range ids {
					c.seen = nil
					c.firstState = -1
					c.place(display, false)
					waitInventoryFrames(m, c.observe)
					at := [3]int32{7, 162, 8}
					tag := editorBlockTag(m, at, c.observe)
					list, ok := tag["Items"].(nbt.List)
					if !ok || len(list.Items) != 1 {
						m.t.Fatalf("%s step %d: %v", name, i, tag)
					}
					one := list.Items[0].(map[string]any)
					item, _ := one["id"].(string)
					slot, ok := have[item]
					if !ok || one["count"] != int32(1) || one["Slot"] != int8(0) {
						m.t.Fatalf("%s step %d unexpected input %v remaining %v", name, i, one, have)
					}
					delete(have, item)
					inv, ok := m.query(m.client.EntityID, c.observe)["Inventory"].(nbt.List)
					if !ok || len(inv.Items) != len(have) {
						m.t.Fatalf("%s after %s: inventory %v want %v", name, item, inv, have)
					}
					found := map[string]bool{}
					for _, entry := range inv.Items {
						st := entry.(map[string]any)
						key, _ := st["id"].(string)
						loc, ok := have[key]
						if !ok || found[key] || st["count"] != int32(1) || st["Slot"] != int8(loc) {
							m.t.Fatalf("unexpected inventory %v, want %v", inv, have)
						}
						found[key] = true
					}
					source := slot + 30
					if slot >= 9 {
						source = slot - 6
					}
					id, ok := world.ItemID(strings.TrimPrefix(item, "minecraft:"))
					if !ok || c.firstState < 0 {
						m.t.Fatalf("%s: selection %s, stream %v", name, item, c.seen)
					}
					var input, empty protocol.Buffer
					input.VarInt(c.window)
					input.VarInt(c.firstState)
					input.Short(0)
					input.VarInt(1)
					input.VarInt(id)
					input.VarInt(0)
					input.VarInt(0)
					empty.VarInt(c.window)
					empty.VarInt((c.firstState + 1) & 32767)
					empty.Short(int16(source))
					empty.VarInt(0)
					want := []string{fmt.Sprintf("14=%x", input.Bytes()), fmt.Sprintf("14=%x", empty.Bytes())}
					if reads == 0 {
						want = append(want, "13=01000300c8")
					}
					if !slices.Equal(c.seen, want) {
						m.t.Fatalf("%s picked %s: %v want %v", name, item, c.seen, want)
					}
					reads++
					m.command("item replace block 7 162 8 container.0 with air")
					blank := editorBlockTag(m, at, c.observe)
					waitInventoryFrames(m, c.observe)
					if items, ok := blank["Items"].(nbt.List); !ok || len(items.Items) != 0 {
						m.t.Fatalf("failed to clear %v", blank)
					}
				}
			}
		}
		if reads != 178 {
			m.t.Fatalf("covered %d choices", reads)
		}
		c.close()
	})
}

func TestFurnaceBookViewersParity(t *testing.T) {
	const first, second = "KilnEast", "KilnWest"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(first, second)}, nil)
	defer targets.cleanup()
	var reference []string
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			enter := func(name string) *entityReachProbe {
				client := compactSaveOpen(t, ctx, host.addr, 776, name)
				return &entityReachProbe{movingBorderDriver: &movingBorderDriver{t: t, ctx: ctx, client: client}}
			}
			a := enter(first)
			placeNoteUsePlayer(t, ctx, a.client, [3]float64{0.5, -60, 0.5})
			movingBorderReply(t, a.command("tick freeze"), "commands.tick.status.frozen")
			age := a.age()
			prepareBookMenu(a)
			b := enter(second)
			b.command("gamemode survival @s")
			placeNoteUsePlayer(t, ctx, b.client, [3]float64{9.5, 162, 8.5})
			enableInventoryClock(a)
			a.command("clear @s")
			b.command("clear @s")
			movingBorderReply(t, a.command("setblock 7 162 8 blast_furnace"), "commands.setblock.success")
			iron := grantBookDisplay(a, "iron_ingot_from_smelting_raw_iron")
			glass := grantBookDisplay(a, "glass")
			potato := grantBookDisplay(b, "baked_potato")
			a.command("item replace entity @s hotbar.2 with raw_iron 5")
			b.command("item replace entity @s hotbar.3 with potato 4")
			a.command("item replace block 7 162 8 container.0 with raw_iron 2")
			a.command("item replace block 7 162 8 container.1 with coal 3")
			a.command("item replace block 7 162 8 container.2 with iron_ingot 2")
			a.command(`data merge block 7 162 8 {cooking_time_spent:67s,cooking_total_time:147s,RecipesUsed:{"minecraft:iron_ingot_from_blasting_raw_iron":2}}`)
			left := openBookMenu(a, 1911)
			right := openBookMenu(b, 1912)
			var rows []string
			snapshot := func(label string) {
				waitInventoryFrames(a, left.observe)
				waitInventoryFrames(b, right.observe)
				invA := a.query(a.client.EntityID, left.observe)["Inventory"]
				invB := b.query(b.client.EntityID, right.observe)["Inventory"]
				tag := editorBlockTag(a, [3]int32{7, 162, 8}, left.observe)
				row := fmt.Sprintf("%s %v | %v | %v %v %v %v | %v | %v", label, invA, invB, tag["Items"], tag["cooking_time_spent"], tag["cooking_total_time"], tag["RecipesUsed"], left.seen, right.seen)
				if reference != nil && row != reference[len(rows)] {
					t.Fatalf("%s\nvanilla %s\nmc-go %s", label, reference[len(rows)], row)
				}
				rows = append(rows, row)
				left.seen = nil
				right.seen = nil
			}
			snapshot("open")
			left.place(iron, false)
			snapshot("add iron")
			left.place(iron, true)
			snapshot("all iron")
			left.place(iron, false)
			snapshot("exhausted")
			right.place(potato, true)
			snapshot("switch driver")
			left.place(glass, false)
			snapshot("missing glass")
			right.place(potato, false)
			snapshot("moved stock")
			left.place(iron, true)
			snapshot("other holder")
			a.expectAge(age)
			checkHiveRows(t, "furnace viewers", rows, "c4a9bca0e65819d934765aa5c327367e1ab023ce83977bb5d13090254122a8df")
			if reference == nil {
				reference = rows
			}
		})
	}
}
func TestFurnaceBookRapidParity(t *testing.T) {
	runEntityReach(t, "BookBurst", func(m *entityReachProbe) {
		prepareBookMenu(m)
		enableInventoryClock(m)
		movingBorderReply(m.t, m.command("setblock 7 162 8 furnace"), "commands.setblock.success")
		id := grantBookDisplay(m, "iron_ingot_from_smelting_raw_iron")
		m.command("clear @s")
		movingBorderReply(m.t, m.command("item replace entity @s hotbar.1 with raw_iron 20"), "commands.item.entity.set.success.single")
		c := openBookMenu(m, 1820)
		waitInventoryFrames(m, c.observe)
		c.seen = nil
		var b protocol.Buffer
		b.VarInt(c.window)
		b.VarInt(id)
		b.Bool(false)
		// No barriers between these requests. They may straddle any
		// number of frames, but a frame reports just its final slot values.
		for range 6 {
			sendChatWirePacket(m.t, m.client, server.IDPlayPlaceRecipeSB, b.Bytes())
		}
		waitInventoryFrames(m, c.observe)
		block := editorBlockTag(m, [3]int32{7, 162, 8}, c.observe)
		inv := m.query(m.client.EntityID, c.observe)
		// Window 1 starts at revision 1. Each visible quantity replaces
		// the input and debits hotbar 1 in the two following revisions.
		var previous int
		revision := 2
		for i := 0; i < len(c.seen); {
			qty := previous + 1
			for ; qty <= 6; qty++ {
				if c.seen[i] == fmt.Sprintf("14=01%02x0000%02xa3070000", revision, qty) {
					break
				}
			}
			if qty > 6 || i+1 >= len(c.seen) || c.seen[i+1] != fmt.Sprintf("14=01%02x001f%02xa3070000", revision+1, 20-qty) {
				m.t.Fatalf("burst after %d at %d: %v", previous, revision, c.seen)
			}
			revision += 2
			i += 2
			if previous == 0 {
				if i >= len(c.seen) || c.seen[i] != "13=01000300c8" {
					m.t.Fatalf("first cook time: %v", c.seen)
				}
				i++
			}
			previous = qty
		}
		if previous != 6 || fmt.Sprint(block["Items"]) != "{10 [map[Slot:0 count:6 id:minecraft:raw_iron]]}" || fmt.Sprint(block["cooking_total_time"]) != "200" || fmt.Sprint(inv["Inventory"]) != "{10 [map[Slot:1 count:14 id:minecraft:raw_iron]]}" {
			m.t.Fatalf("burst %v items %v time %v inventory %v", c.seen, block["Items"], block["cooking_total_time"], inv["Inventory"])
		}
		c.close()
	})
}
