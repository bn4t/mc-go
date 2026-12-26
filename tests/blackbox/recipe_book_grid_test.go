//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

type gridBookCase struct {
	name  string
	items []string
	// Leading + requests maximum placement. A suffix selects a display
	// offset for the map cloning recipe.
	steps                     string
	playerDigest, tableDigest string
}

func runBookGridCases(t *testing.T, cases []gridBookCase) {
	t.Helper()
	var actors []string
	for _, tc := range cases {
		actors = append(actors, "GridBag"+tc.name, "GridTable"+tc.name)
	}
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(actors...)}, nil)
	defer targets.cleanup()

	reference := make(map[string][]string)
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			for i, actor := range actors {
				t.Run(actor, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
					defer cancel()
					client := compactSaveOpen(t, ctx, host.addr, 776, actor)
					m := &entityReachProbe{movingBorderDriver: &movingBorderDriver{t: t, ctx: ctx, client: client}}
					placeNoteUsePlayer(t, ctx, client, [3]float64{.5, -60, .5})
					if i == 0 {
						movingBorderReply(t, m.command("tick freeze"), "commands.tick.status.frozen")
					}
					age := m.age()
					prepareBookMenu(m)
					enableInventoryClock(m)
					m.command("setblock 7 162 8 air")
					table := i%2 == 1
					if table {
						movingBorderReply(t, m.command("setblock 7 162 8 crafting_table"), "commands.setblock.success")
					}
					m.command("clear @s")
					tc := cases[i/2]
					rows := probeBookGrid(m, tc, table, reference[actor])
					digest := tc.playerDigest
					if table {
						digest = tc.tableDigest
					}
					checkHiveRows(t, actor, rows, digest)
					if reference[actor] == nil {
						reference[actor] = rows
					}
					m.expectAge(age)
					m.command("scoreboard objectives remove ShopClock")
				})
			}
		})
	}
}

func probeBookGrid(m *entityReachProbe, tc gridBookCase, table bool, reference []string) []string {
	m.t.Helper()
	steps := strings.Fields(tc.steps)
	displays := map[string]int32{}
	for _, step := range steps {
		name, _, _ := strings.Cut(strings.TrimPrefix(step, "+"), "+")
		if _, found := displays[name]; found {
			continue
		}
		recipe, ok := bookRecipeNames[name]
		if !ok {
			m.t.Fatalf("unknown case key %q", name)
		}
		displays[name] = grantBookDisplay(m, recipe)
	}
	for i, it := range tc.items {
		dst := fmt.Sprintf("hotbar.%d", i+1)
		if i >= 8 {
			dst = fmt.Sprintf("inventory.%d", i-8)
		}
		movingBorderReply(m.t, m.command("item replace entity @s "+dst+" with "+it), "commands.item.entity.set.success.single")
	}

	menu := &bookMenuCapture{m: m}
	if table {
		menu = openBookMenu(m, 1721)
	} else {
		waitInventoryFrames(m, menu.observe)
		menu.seen = nil
	}
	var rows []string
	snapshot := func(label string) {
		waitInventoryFrames(m, menu.observe)
		inv := m.query(m.client.EntityID, menu.observe)["Inventory"]
		row := fmt.Sprintf("%s %v | %v", label, inv, menu.seen)
		if reference != nil && row != reference[len(rows)] {
			m.t.Fatalf("%s %s\nvanilla %s\nmc-go %s", tc.name, label, reference[len(rows)], row)
		}
		rows = append(rows, row)
		menu.seen = nil
	}
	snapshot("open")
	for i, step := range steps {
		all := strings.HasPrefix(step, "+")
		name, offset, more := strings.Cut(strings.TrimPrefix(step, "+"), "+")
		display := displays[name]
		if more {
			if name != "maps" || len(offset) != 1 || offset[0] < '1' || offset[0] > '7' {
				m.t.Fatalf("invalid display step %q", step)
			}
			display += int32(offset[0] - '0')
		}
		menu.place(display, all)
		snapshot(fmt.Sprintf("%d-%d-%t", i, display, all))
	}
	menu.close()
	return rows
}

func TestRecipeBookGridStationsParity(t *testing.T) {
	runBookGridCases(t, []gridBookCase{
		{name: "Bare", items: []string{}, steps: "iron blast potato glass stone upgrade trim dye bundle arrows shulker table torch cabinet chest stick oak block", playerDigest: "9afae1332df6a6e20fc338fd931cd10a0b47f6ce4dfe5d4d46002295f1865899", tableDigest: "92d2dd06859ad82b21b03c5a1dd97d5d1a75762baa87db701a51b5e3455da774"},
		{name: "Stock", items: []string{"raw_iron 6",
			"potato 4",
			"sand 5",
			"iron_block 4",
			"oak_log 6",
			"stone 5",
			"netherite_upgrade_smithing_template",
			"diamond_sword",
			"netherite_ingot",
			"dune_armor_trim_smithing_template",
			"iron_chestplate",
			"iron_ingot",
			"leather_helmet",
			"black_dye 4",
			"bundle",
			"shulker_box",
			"lingering_potion",
			"arrow 8",
			"oak_planks 9",
			"book 4",
			"coal",
			"stick 4"}, steps: "iron blast potato glass stone upgrade trim dye bundle arrows shulker table torch cabinet chest stick oak block", playerDigest: "6da18e7ae78ceab862ea3180b545e0e8ce5113e1974193042e668be0c961f6e0", tableDigest: "9bf407733f73b82d7bf64b1f2b9e90562335eeff992be45fac49002471a7b394"},
	})
}

func TestRecipeBookGridShapesParity(t *testing.T) {
	runBookGridCases(t, []gridBookCase{
		{name: "Shape", items: []string{"oak_planks 36",
			"stick 15",
			"sugar_cane 9",
			"white_wool 7",
			"oak_log 4",
			"stone 7",
			"raw_iron 12",
			"potato 11",
			"iron_block 3",
			"sand 5",
			"book 5"}, steps: "stick stick +stick plate torch button door door +door pick pick +pick ladder hoe sword axe shovel slab bowl stairs bed fence sign paper table iron potato oak block glass stone chest cabinet", playerDigest: "bb32539e5f759c18fcfd0afc4b11c73c4feb3c08a78c9b1a41f5cfc3223fe896", tableDigest: "a3a14fd133d68edebb51b1b9c71a840ffaa4e258996a94139cfb1acefb46fdd1"},
		{name: "Switch", items: []string{"oak_planks 15",
			"stone 6",
			"raw_iron 4",
			"sand 5",
			"iron_block 4"}, steps: "stick iron +blast table potato potato table upgrade trim stick trim stone block glass table smoke +smoke camp stone +stone +iron", playerDigest: "4ab8fa73e217abff6b7fb9400a0a7a307d3682ec6678283504ab5a6fedcedf9c", tableDigest: "5b00e7c0950ff777fc09de9a6836fe43c85bd540668b681c4a4b920576dc4128"},
	})
}

func TestRecipeBookGridComponentsParity(t *testing.T) {
	runBookGridCases(t, []gridBookCase{
		{name: "Stack", items: []string{"oak_planks[custom_name='Tagged'] 5",
			"oak_planks[max_stack_size=4] 4",
			"oak_planks[max_stack_size=4] 3",
			"oak_planks[custom_data={a:1}] 9",
			"oak_planks 29",
			"oak_log[enchantments={unbreaking:1}] 5",
			"stick 5",
			"sugar_cane 6",
			"oak_planks[max_stack_size=99] 91",
			"stone 16"}, steps: "oak table table table +table table stick +stick stick button +button plate +plate +ladder +pick paper oak +stick", playerDigest: "1f368b3226f4e01cf20a2d8d67d78dc1b58bdf97387f382396874038552852e0", tableDigest: "52e844ed1cd878a82cabb02d77fb55d11df60d9b1b759e6c83595c3f9cba6b1c"},
		{name: "Limits", items: []string{"oak_planks[max_stack_size=4] 4",
			"oak_planks[max_stack_size=4] 4",
			"oak_planks[max_stack_size=4] 4",
			"oak_planks[max_stack_size=4] 3",
			"oak_log[max_stack_size=99] 89",
			"stick 26"}, steps: "stick stick stick stick stick +stick table +table door +door oak +oak oak table stick +stick stick", playerDigest: "ad10182ca262fd1b3deabe195527d72795a7afb215565c19e8a5ec7a73f140ea", tableDigest: "7b3b6708f9bf90ad8f5f53f3320965ebeeb46b814f3f59c94fcdadfd19ec64f0"},
	})
}

func TestRecipeBookGridSpecialParity(t *testing.T) {
	runBookGridCases(t, []gridBookCase{
		{name: "Shade", items: []string{"leather_helmet",
			"bundle",
			"shulker_box",
			"lingering_potion[potion_contents={potion:'swiftness'}]",
			"arrow 16",
			"oak_planks 7",
			"black_dye 7"}, steps: "dye dye +dye bundle +bundle shulker shulker arrows arrows +arrows table iron dye", playerDigest: "ac2a455c34f997abce21f2e8131a06ed66e527146c6852745625d58d306d1ab6", tableDigest: "f713dba9dfd8c155ea0fce404c21fa74a431adba87ec7ac16be23cad14106f08"},
		{name: "Maps", items: []string{"filled_map[map_id=5]",
			"map 19",
			"oak_planks 10"}, steps: "maps maps maps+1 maps+3 maps+7 table maps +maps+2", playerDigest: "9a08f5d3e64c0537cdc5b8193ed05c8caf1245d926686d1f68189f01aaf48d77", tableDigest: "789b04779fb7636e6c79fbddea0ecfe60a27e1ba9b7ba0e6c0fef7458cdc7df9"},
	})
}
