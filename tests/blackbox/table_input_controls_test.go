//go:build blackbox

package blackbox

import (
	"fmt"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type tableInputStep struct {
	slot   int16
	button byte
	mode   int32
}

type tableInputCase struct {
	name    string
	display int32
	steps   []tableInputStep
}

func TestTableInputControlsParity(t *testing.T) {
	compareTableInputs(t, "BenchKey", "bdfd321c7e99dcc274a2bdb1a09c2de3918151b1a86bf10e22cfa3936ecd7114", func(table, log int32) []tableInputCase {
		return []tableInputCase{
			{"swap", -1, []tableInputStep{{1, 0, 2}, {1, 3, 2}, {1, 2, 2}, {1, 40, 2}, {1, 40, 2}, {9, 2, 2}, {1, 5, 2}, {2, 9, 2}, {3, 40, 2}}},
			{"storage", -1, []tableInputStep{{37, 3, 2}, {37, 3, 2}, {38, 1, 2}, {37, 40, 2}, {38, 40, 2}, {40, 40, 2}, {38, 40, 2}}},
			{"throw", table, []tableInputStep{{1, 0, 4}, {5, 1, 4}, {4, 1, 4}, {1, 1, 4}, {2, 0, 4}, {2, 1, 4}, {1, 0, 4}, {0, 0, 4}}},
			{"storage-throw", -1, []tableInputStep{{37, 0, 4}, {38, 1, 4}, {39, 0, 4}, {40, 1, 4}, {39, 0, 4}}},
			{"pickup", log, []tableInputStep{{1, 1, 0}, {2, 1, 0}, {2, 1, 0}, {3, 0, 0}, {3, 1, 0}, {1, 0, 0}, {4, 0, 0}, {2, 0, 0}, {1, 1, 0}}},
			{"stale", table, []tableInputStep{{1, 1, 0}, {2, 0, 0}, {4, 0, 0}, {7, 1, 0}, {1, 0, 0}}},
			{"clone", table, []tableInputStep{{0, 2, 3}, {1, 2, 3}, {37, 2, 3}, {39, 2, 3}}},
			{"creative", table, []tableInputStep{{0, 2, 3}, {1, 2, 3}, {10, 0, 0}, {1, 2, 3}, {11, 0, 0}, {39, 2, 3}, {12, 0, 0}}},
			{"drag", -1, []tableInputStep{{38, 0, 0}, {-999, 0, 5}, {1, 1, 5}, {2, 1, 5}, {4, 1, 5}, {5, 1, 5}, {-999, 2, 5}}},
			{"drag-right", -1, []tableInputStep{{38, 0, 0}, {-999, 4, 5}, {1, 5, 5}, {2, 5, 5}, {4, 5, 5}, {5, 5, 5}, {-999, 6, 5}}},
			{"drag-one", -1, []tableInputStep{{37, 0, 0}, {-999, 0, 5}, {5, 1, 5}, {-999, 2, 5}}},
			{"drag-stale", -1, []tableInputStep{{38, 0, 0}, {-999, 0, 5}, {1, 1, 5}, {2, 1, 5}, {4, 1, 5}, {5, 1, 5}, {-999, 2, 5}}},
			{"drag-creative", -1, []tableInputStep{{38, 0, 0}, {-999, 8, 5}, {1, 9, 5}, {2, 9, 5}, {4, 9, 5}, {5, 9, 5}, {-999, 10, 5}}},
			{"collect", table, []tableInputStep{{1, 0, 0}, {1, 0, 6}, {1, 0, 0}, {2, 0, 0}, {2, 1, 6}}},
			{"collect-back", table, []tableInputStep{{1, 0, 0}, {1, 1, 6}}},
			{"collect-stale", table, []tableInputStep{{1, 0, 0}, {1, 0, 6}}},
			{"shift", table, []tableInputStep{{39, 0, 1}, {38, 0, 1}, {38, 1, 1}, {2, 0, 1}, {1, 0, 1}, {5, 0, 1}}},
		}

	})
}

func TestTableInputEdgesParity(t *testing.T) {
	compareTableInputs(t, "BenchEdge", "680e8b9dadfe2efc4001d63b01fb472d53b5ac2fe923f9380a146420887c4809", func(table, log int32) []tableInputCase {
		return []tableInputCase{
			{"unlike", log, []tableInputStep{{39, 0, 0}, {1, 1, 0}, {40, 1, 0}, {10, 1, 0}, {1, 0, 0}, {5, 0, 0}, {1, 2, 0}}},
			{"blocked", log, []tableInputStep{{39, 0, 0}, {1, 0, 4}, {1, 1, 4}, {1, 4, 2}, {1, 2, 4}, {1, 0, 6}, {0, 2, 3}}},
			{"invalid", log, []tableInputStep{{1, 2, 0}, {1, 2, 1}, {1, 2, 4}, {38, 2, 4}, {40, 10, 2}, {41, 0, 3}}},
			{"equal", -1, []tableInputStep{{1, 0, 2}, {1, 6, 2}, {1, 6, 2}, {1, 0, 2}, {1, 0, 2}, {1, 6, 2}, {1, 6, 2}}},
			{"bundle", table, []tableInputStep{{43, 0, 0}, {1, 0, 0}, {4, 0, 0}, {1, 1, 0}, {2, 0, 0}, {4, 1, 0}, {43, 0, 0}}},
			{"bundle-cell", log, []tableInputStep{{2, 6, 2}, {1, 0, 0}, {2, 0, 0}, {2, 1, 0}, {1, 0, 0}, {2, 1, 0}, {2, 1, 0}}},
			{"bundle-stale", log, []tableInputStep{{43, 0, 0}, {1, 0, 0}, {1, 1, 0}, {43, 0, 0}}},
			{"bundle-main", log, []tableInputStep{{43, 0, 0}, {39, 0, 0}, {40, 0, 0}, {10, 1, 0}, {11, 1, 0}, {43, 0, 0}}},
			{"bundle-take", table, []tableInputStep{{43, 0, 0}, {0, 0, 0}, {0, 1, 0}, {43, 0, 0}}},
			{"abort", -1, []tableInputStep{{38, 0, 0}, {-999, 0, 5}, {1, 1, 5}, {2, 0, 0}, {-999, 2, 5}, {1, 1, 0}}},
			{"stale", table, []tableInputStep{{1, 0, 2}, {4, 3, 2}, {4, 1, 4}, {5, 0, 4}, {1, 2, 2}, {37, 2, 4}, {5, 2, 3}}},
			{"creative", table, []tableInputStep{{0, 0, 3}, {10, 0, 0}, {1, 1, 3}, {11, 0, 0}, {40, 0, 3}, {12, 0, 0}}},
		}

	})
}

// Each step includes the exact menu frames, the server's ordered player
// inventory, the separate offhand and the items spawned so far.
func compareTableInputs(t *testing.T, actor, digest string, script func(table, log int32) []tableInputCase) {
	t.Helper()
	var reference []string
	runEntityReach(t, actor, func(m *entityReachProbe) {
		t := m.t
		prepareBookMenu(m)
		enableInventoryClock(m)
		movingBorderReply(t, m.command("setblock 7 162 8 crafting_table"), "commands.setblock.success")
		table := grantBookDisplay(m, "crafting_table")
		log := grantBookDisplay(m, "oak_planks")

		cases := script(table, log)
		var rows []string
		for i, tc := range cases {
			if tc.name == "creative" || tc.name == "drag-creative" {
				m.command("gamemode creative")
			} else {
				m.command("gamemode survival")
			}
			m.command("clear @s")
			m.command("kill @e[type=item]")
			for i, it := range []string{"oak_log 12", "oak_planks 16", "quartz 3", "oak_log 3", "oak_planks 32", "stick 4"} {
				movingBorderReply(t, m.command(fmt.Sprintf("item replace entity @s hotbar.%d with %s", i, it)), "commands.item.entity.set.success.single")
			}
			if tc.name == "equal" {
				movingBorderReply(t, m.command("item replace entity @s hotbar.6 with oak_log 12"), "commands.item.entity.set.success.single")
			}
			if strings.HasPrefix(tc.name, "bundle") {
				movingBorderReply(t, m.command("item replace entity @s hotbar.6 with bundle"), "commands.item.entity.set.success.single")
			}
			c := openBookMenu(m, int32(3640+i))
			waitInventoryFrames(m, c.observe)
			c.seen = nil
			if tc.display >= 0 {
				c.place(tc.display, true)
			}
			drops := newMenuDropProbe()
			observe := func(p conformance.Packet) {
				c.observe(p)
				if p.ID == server.IDPlaySpawnEntity || p.ID == server.IDPlayEntityMetadata {
					drops.fold([]usePkt{{p.ID, p.Data}})
				}
			}
			snapshot := func(label string, dragPair bool) {
				waitInventoryFrames(m, observe)
				state := m.query(m.client.EntityID, observe)
				equip, _ := state["equipment"].(map[string]any)
				if dragPair {
					checkTableDragPair(t, c)
				}
				row := fmt.Sprintf("%s.%s %v off=%v drops=%s | %v", tc.name, label, state["Inventory"], equip["offhand"], drops.snapshot(), c.seen)
				if reference != nil && row != reference[len(rows)] {
					t.Fatalf("%s %s got %s want %s", tc.name, label, row, reference[len(rows)])
				}
				rows = append(rows, row)
				c.seen = nil
			}
			snapshot("grid", false)
			view := &crafterMenuViewer{peer: m.client, window: c.window}
			for j, step := range tc.steps {
				state := c.state
				if tc.name == "stale" || tc.name == "bundle-stale" || tc.name == "collect-stale" && j == 1 || tc.name == "drag-stale" && j == len(tc.steps)-1 {
					state--
				}
				view.sendPredictedClick(t, state, step.slot, step.button, step.mode, server.ItemStack{}, false, nil)
				snapshot(fmt.Sprintf("%d-%d-%d-%d", j, step.slot, step.button, step.mode), step.mode == 5 && len(tc.steps) == 7 && j == len(tc.steps)-1)
			}
			c.close()
			waitInventoryFrames(m, func(conformance.Packet) {})
		}
		checkHiveRows(t, actor, rows, digest)
		reference = rows
	})
}

// Vanilla applies the four plank assignments in set order. Two planks
// can land diagonally, horizontally or vertically. Check the exact body
// for each permitted second preview and keep every other frame unchanged.
func checkTableDragPair(t *testing.T, c *bookMenuCapture) {
	t.Helper()
	if len(c.seen) < 4 {
		t.Fatalf("missing drag previews %v", c.seen)
	}
	for _, stack := range []server.ItemStack{{}, craftMoveStack("oak_pressure_plate", 1), craftMoveStack("stick", 4)} {
		var b protocol.Buffer
		b.VarInt(c.window)
		b.VarInt(4)
		b.Short(0)
		prefix := fmt.Sprintf("%x=%x", server.IDPlayContainerSlot, b.Bytes())
		writePlainInventoryStack(&b, stack)
		if c.seen[1] == fmt.Sprintf("%x=%x", server.IDPlayContainerSlot, b.Bytes()) {
			c.seen[1] = prefix + "pair"
			return
		}
	}
	t.Fatalf("invalid intermediate drag result %s", c.seen[1])
}
