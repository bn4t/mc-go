//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/data"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

type filledBookProbe struct {
	name    string
	display int32
	items   []int32
}

// Visit each enabled display in the grant order. With exactly one
// stack per occupied cell, the full contents receipt distinguishes a
// misplaced ingredient, a wrong result and an unexpected leftover.
func fillDisplays(t *testing.T, cooking, sameColor bool) []filledBookProbe {
	t.Helper()
	var checks []filledBookProbe
	var id int32
	for _, r := range data.Recipes {
		grid, heat := false, r.IsCooking()
		var cells []data.Ingredient
		switch r.Type {
		case data.CraftingShaped:
			grid = true
			for _, row := range r.Pattern {
				for i := range len(row) {
					if row[i] != ' ' {
						cells = append(cells, r.Key[row[i]])
					}
				}
			}
		case data.CraftingShapeless:
			grid = true
			cells = r.Ingredients
		case data.CraftingImbue:
			grid = true
			cells = append(cells, r.Input)
			for range 8 {
				cells = append(cells, r.Material)
			}
		case data.CraftingTransmute, data.CraftingDye:
			grid = true
			cells = append(cells, r.Input)
			for range max(1, r.MaterialMax) {
				cells = append(cells, r.Material)
			}
		case data.Smelting, data.Blasting, data.Smoking, data.CampfireCooking:
			cells = r.Ingredients
		case data.SmithingTrim, data.SmithingTransform, data.Stonecutting:
		default:
			continue
		}
		for range max(1, r.MaterialMax) {
			display := id
			id++
			if (cooking && !heat) || (!cooking && !grid) {
				continue
			}
			if sameColor {
				// The ordinary run uses the first item in each list. Also try
				// every color with an input that already has that color.
				if r.Type != data.CraftingTransmute || r.MaterialMax > 1 {
					continue
				}
				cells[0] = data.Ingredient{Items: []string{r.Result.Item}}
			}
			tc := filledBookProbe{name: r.ID, display: display}
			for _, cell := range cells {
				if len(cell.Items) == 0 {
					t.Fatalf("%s empty input", r.ID)
				}
				item, ok := world.ItemID(cell.Items[0])
				if !ok {
					t.Fatal(cell.Items[0])
				}
				tc.items = append(tc.items, item)
			}
			if len(tc.items) == 0 || len(tc.items) > 9 {
				t.Fatalf("%s %v", r.ID, tc.items)
			}
			checks = append(checks, tc)
		}
	}
	if id != 1568 {
		t.Fatal(id)
	}
	return checks
}

func TestRecipeBookLoadedPlayerParity(t *testing.T) {
	checkLoadedBook(t, "BagLoaded", "", false, "0d9042312877a30fc01ac237edc154843b28c1ef491c7faba088c86d32bf92e1")
}

func TestRecipeBookLoadedTableParity(t *testing.T) {
	checkLoadedBook(t, "DeskLoaded", "crafting_table", false, "15af220afc5a441ac3638b0af08d838cfe00a2e110894015cb4bd5ceefefd19d")
}

func TestRecipeBookLoadedFurnaceParity(t *testing.T) {
	checkLoadedBook(t, "HeatLoaded", "furnace", false, "1a0c12596950e1eb9155951eebf049f53b740958f7de1f341f8d0259c5e0bf90")
}

func TestRecipeBookSamePlayerColorParity(t *testing.T) {
	checkLoadedBook(t, "BagLoaded", "", true, "06a9e33322cd892f4b23a0c06e13bfb0ba2c1e3e4568be01f2614a6909d99410")
}

func TestRecipeBookSameTableColorParity(t *testing.T) {
	checkLoadedBook(t, "DeskLoaded", "crafting_table", true, "06a9e33322cd892f4b23a0c06e13bfb0ba2c1e3e4568be01f2614a6909d99410")
}

func checkLoadedBook(t *testing.T, actor, station string, sameColor bool, digest string) {
	t.Helper()
	all := fillDisplays(t, station == "furnace", sameColor)
	var reference []string
	runLoadedBook(t, actor, func(m *entityReachProbe) {
		rows := make([]string, 0, len(all))
		prepareBookMenu(m)
		enableInventoryClock(m)
		m.command("clear @s")
		reset := grantBookDisplay(m, "diamond_block")
		other := grantBookDisplay(m, "gold_block")
		m.command("recipe take @s *")
		if err := m.client.Command("recipe give @s *"); err != nil {
			m.t.Fatal(err)
		}
		var total int32
		noteUseFence(m.t, m.ctx, m.client, "grant-all", func(p conformance.Packet) {
			if p.ID != server.IDPlayRecipeBookAdd {
				return
			}
			n, e := protocol.NewPacketReader(p.Data).VarInt()
			if e != nil || n != 1568 || total != 0 {
				m.t.Fatalf("grant %d", n)
			}
			total = n
		})
		if total != 1568 {
			m.t.Fatal(total)
		}
		var window int32
		slots, hotbar := 46, 36
		if station != "" {
			movingBorderReply(m.t, m.command("setblock 7 162 8 "+station), "commands.setblock.success")
			c := openBookMenu(m, 1654)
			window = c.window
			hotbar = 37
			if station == "furnace" {
				slots, hotbar = 39, 30
			}
		}
		waitInventoryFrames(m, func(conformance.Packet) {})
		place := func(id int32) {
			var p protocol.Buffer
			p.VarInt(window)
			p.VarInt(id)
			p.Bool(false)
			sendChatWirePacket(m.t, m.client, server.IDPlayPlaceRecipeSB, p.Bytes())
		}
		syncView := func() {
			// Slot 20 is deliberately empty. A stale state requests a full
			// snapshot of the active menu without lifting a grid ingredient.
			var p protocol.Buffer
			p.VarInt(window)
			p.VarInt(32768)
			p.Short(20)
			p.Byte(0)
			p.VarInt(0)
			p.VarInt(0)
			p.Bool(false)
			sendChatWirePacket(m.t, m.client, server.IDPlayClickContainerSB, p.Bytes())
		}
		command := func(line string) {
			if err := m.client.Command(line); err != nil {
				m.t.Fatal(err)
			}
		}
		for index, tc := range all {
			command("clear @s")
			for j, item := range tc.items {
				name, _ := world.ItemName(item)
				command(fmt.Sprintf("item replace entity @s hotbar.%d with %s", j, name))
			}
			noteUseFence(m.t, m.ctx, m.client, fmt.Sprintf("seed-%d", index), func(conformance.Packet) {})
			syncView()
			place(tc.display)
			syncView()
			if tc.name == "diamond_block" {
				place(other)
			} else {
				place(reset)
			}

			offset := 0
			m.query(m.client.EntityID, func(p conformance.Packet) {
				if p.ID != server.IDPlayContainerContent {
					return
				}
				if offset >= 2 {
					m.t.Fatal("extra snapshot", tc.name)
				}
				r := protocol.NewPacketReader(p.Data)
				w, a := r.VarInt()
				_, b := r.VarInt()
				n, c := r.VarInt()
				if a != nil || b != nil || c != nil || w != window || n != int32(slots) {
					m.t.Fatalf("%s snapshot header %x", tc.name, p.Data)
				}
				body := p.Data[len(p.Data)-r.Remaining():]
				if offset == 0 {
					var expect protocol.Buffer
					for j := 0; j < slots; j++ {
						k := j - hotbar
						if k < 0 || k >= len(tc.items) {
							expect.VarInt(0)
							continue
						}
						expect.VarInt(1)
						expect.VarInt(tc.items[k])
						expect.VarInt(0)
						expect.VarInt(0)
					}
					expect.VarInt(0)
					if !bytes.Equal(body, expect.Bytes()) {
						m.t.Fatalf("before #%d %s got %x want %x", index, tc.name, body, expect.Bytes())
					}
				} else {
					row := fmt.Sprintf("%d %s %x", tc.display, tc.name, body)
					if reference != nil && reference[index] != row {
						m.t.Fatalf("display snapshot %d got %s want %s", index, row, reference[index])
					}
					rows = append(rows, row)
				}
				offset++
			})
			if offset != 2 {
				m.t.Fatalf("received %d snapshots for %s, want two", offset, tc.name)
			}
		}
		checkHiveRows(m.t, actor, rows, digest)
		reference = rows
	})
}

// The two large crafting runs can exceed runEntityReach’s two-minute
// deadline. Keep the age and admission checks across the entire catalogue.
func runLoadedBook(t *testing.T, actor string, probe func(*entityReachProbe)) {
	t.Helper()
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(actor)}, nil)
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Minute)
			defer cancel()
			client := compactSaveOpen(t, ctx, host.addr, 776, actor)
			m := &entityReachProbe{movingBorderDriver: &movingBorderDriver{t: t, ctx: ctx, client: client}}
			placeNoteUsePlayer(t, ctx, client, [3]float64{.5, -60, .5})
			movingBorderReply(t, m.command("tick freeze"), "commands.tick.status.frozen")
			age := m.age()
			probe(m)
			m.expectAge(age)
		})
	}
}
