//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"maps"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type purchaseClick struct {
	slot   int
	button byte
	mode   int32
	stale  bool
	uses   int32
	slots  []tradeCell
	cursor tradeCell
}
type purchaseTrace struct {
	name, extra                      string
	twoCosts, trader, silent, manual bool
	selection                        []tradeCell
	steps                            []purchaseClick
	returns, slots, inventory        []tradeCell
	offhand                          tradeCell
}

// A default wheat offer starts unused with four purchases available.
// The paper offer starts at two uses and costs eleven paper plus an
// emerald after demand and special price. Check the entire saved record
// even on refused clicks and after closing the window.
func (tc purchaseTrace) verifyMerchant(p *entityReachProbe, id int32, f merchantFixture, uses int32, closed bool) {
	p.t.Helper()
	f.recipes = []merchantExample{f.recipes[0]}
	offer := &f.recipes[0]
	offer.saved = maps.Clone(offer.saved)
	if uses > 0 {
		offer.saved["uses"] = uses
	}
	if tc.twoCosts {
		f.xp += (uses - 2) * 37
	} else {
		f.xp += uses
	}
	f.check(p.t, p.query(id, nil), closed)
}

func (tc purchaseTrace) setup() (merchantFixture, string, []string, []tradeCell) {
	f := merchantFixture{kind: "villager", region: "plains", profession: "farmer", level: 2, xp: 11, finalized: true}
	extra := `VillagerData:{profession:"farmer",level:2},Xp:11`
	if tc.trader {
		f.kind, f.level, f.xp = "wandering_trader", 1, 0
		extra = "DespawnDelay:1234"
	}
	if tc.silent {
		extra += ",Silent:1b"
	}
	cost := "wheat"
	items := []string{"inventory.0 with wheat 11"}
	selectSlots := []tradeCell{{0, 11, "wheat"}, {2, 3, "emerald"}, {slot: 3}}
	if tc.twoCosts {
		cost = "paper"
		items = []string{"inventory.0 with paper 48", "inventory.1 with emerald 4"}
		selectSlots = []tradeCell{{0, 48, "paper"}, {1, 4, "emerald"}, {2, 2, "book"}, {slot: 3}, {slot: 4}}
	}
	if tc.extra != "" {
		items = append(items, tc.extra)
	}
	if tc.selection != nil {
		selectSlots = tc.selection
	}
	f.recipes = []merchantExample{merchantExamples()[cost]}
	return f, extra, items, selectSlots
}

func TestMerchantClickParity(t *testing.T) {
	cases := purchaseTraces()
	runPurchases(t, "TradeInputs", cases[:11])
	runPurchases(t, "TradeOutputs", cases[11:])
}

func runPurchases(t *testing.T, name string, traces []purchaseTrace) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		runMobAirProbe(t, name, func(probe *mobAirProbe) {
			p := probe.entityReachProbe
			t := p.t
			p.command("gamemode survival")
			p.command("gamerule minecraft:spawn_mobs false")
			enableInventoryClock(p)
			owner := tradeInventory{state: 1}
			for i, tc := range traces {
				t.Log(tc.name)
				f, extra, items, selection := tc.setup()
				owner.prepare(p, items)
				tag := fmt.Sprintf("purchase%d", i)
				cmd := fmt.Sprintf(`summon %s 10.5 -60 .5 {Tags:[%q],NoAI:1b,NoGravity:1b,%s,%s}`, f.kind, tag, extra, f.source())
				if err := p.client.Command(cmd); err != nil {
					t.Fatal(err)
				}
				id := waitEntityAtBB(t, p.client, f.kind, 10.5, -60, .5)
				f.check(t, p.query(id, nil), false)
				opened := merchantPackets(p, func() { interactEquine(t, p.client, id) })
				if len(opened) != 3 || opened[0].ID != server.IDPlayOpenScreen || opened[1].ID != server.IDPlayContainerContent || opened[2].ID != server.IDPlayMerchantOffers {
					t.Fatalf("opening %+v", opened)
				}
				win, state := int32(i+1), int32(1)
				if !bytes.Equal(opened[2].Data, f.wire(t, win)) {
					t.Fatalf("offers %x want %x", opened[2].Data, f.wire(t, win))
				}
				if !tc.manual {
					got := merchantPackets(p, func() {
						var b protocol.Buffer
						b.VarInt(0)
						sendChatWirePacket(t, p.client, server.IDPlaySelectTradeSB, b.Bytes())
					})
					verifyTradePackets(t, tc.name+" select", got, win, &state, nil, selection)
				}
				for n, step := range tc.steps {
					stage := fmt.Sprintf("%s click %d slot %d button %d mode %d", tc.name, n, step.slot, step.button, step.mode)
					revision := state
					if step.stale {
						revision = 0
					}
					got := merchantPackets(p, func() { sendTradeClick(p, win, revision, step.slot, step.button, step.mode) })
					if step.stale {
						state++
						want := tradeContent(t, win, state, step.slots, step.cursor)
						if len(got) != 1 || got[0].ID != server.IDPlayContainerContent || !bytes.Equal(got[0].Data, want) {
							t.Fatalf("%s received %+v, want full contents %x", stage, got, want)
						}
					} else {
						got = checkTradeCursor(t, got, step.cursor)
						verifyTradePackets(t, stage, got, win, &state, nil, step.slots)
					}
					tc.verifyMerchant(p, id, f, step.uses, false)
				}
				closed := merchantPackets(p, func() {
					var b protocol.Buffer
					b.VarInt(win)
					sendChatWirePacket(t, p.client, server.IDPlayCloseContainerSB, b.Bytes())
				})
				tc.verifyMerchant(p, id, f, tc.steps[len(tc.steps)-1].uses, true)
				owner.verifyClose(p, tradePlan{name: tc.name, returns: tc.returns, slots: tc.slots, inventory: tc.inventory, offhand: tc.offhand}, closed)
				p.command("tp @e[tag=" + tag + ",limit=1] 30.5 -60 20.5")
			}
		})
	})
}

// Expected slot deltas follow each client action. For stale clicks
// the fixture lists all occupied slots in the replacement snapshot.
func purchaseTraces() []purchaseTrace {
	return []purchaseTrace{
		{name: "stack repeated purchases until exhausted",
			steps: []purchaseClick{
				{slot: 2, uses: 1, slots: []tradeCell{{0, 9, "wheat"}}, cursor: tradeCell{count: 3, kind: "emerald"}},
				{slot: 2, uses: 2, slots: []tradeCell{{0, 7, "wheat"}}, cursor: tradeCell{count: 6, kind: "emerald"}},
				{slot: 30, uses: 2, slots: []tradeCell{{30, 6, "emerald"}}},
				{slot: 2, uses: 3, slots: []tradeCell{{0, 5, "wheat"}}, cursor: tradeCell{count: 3, kind: "emerald"}},
				{slot: 2, uses: 4, slots: []tradeCell{{0, 3, "wheat"}, {slot: 2}}, cursor: tradeCell{count: 6, kind: "emerald"}},
				{slot: 2, uses: 4, cursor: tradeCell{count: 6, kind: "emerald"}},
				{slot: 30, uses: 4, slots: []tradeCell{{30, 12, "emerald"}}},
				{slot: 31, uses: 4},
			},
			returns: []tradeCell{{1, 3, "wheat"}}, slots: []tradeCell{{37, 3, "wheat"}}, inventory: []tradeCell{{0, 12, "emerald"}, {1, 3, "wheat"}},
		},
		{name: "right button buys the full result",
			steps: []purchaseClick{
				{slot: 2, button: 1, uses: 1, slots: []tradeCell{{0, 9, "wheat"}}, cursor: tradeCell{count: 3, kind: "emerald"}},
				{slot: 30, uses: 1, slots: []tradeCell{{30, 3, "emerald"}}},
				{slot: 2, button: 1, uses: 2, slots: []tradeCell{{0, 7, "wheat"}}, cursor: tradeCell{count: 3, kind: "emerald"}},
				{slot: 2, button: 1, uses: 3, slots: []tradeCell{{0, 5, "wheat"}}, cursor: tradeCell{count: 6, kind: "emerald"}},
				{slot: 2, button: 1, uses: 4, slots: []tradeCell{{0, 3, "wheat"}, {slot: 2}}, cursor: tradeCell{count: 9, kind: "emerald"}},
				{slot: 31, uses: 4, slots: []tradeCell{{31, 9, "emerald"}}},
			},
			returns: []tradeCell{{2, 3, "wheat"}}, slots: []tradeCell{{38, 3, "wheat"}}, inventory: []tradeCell{{0, 3, "emerald"}, {1, 9, "emerald"}, {2, 3, "wheat"}},
		},
		{name: "quick move exhausts stock",
			steps: []purchaseClick{
				{slot: 2, mode: 1, uses: 4, slots: []tradeCell{{0, 3, "wheat"}, {slot: 2}, {38, 12, "emerald"}}},
				{slot: 2, mode: 1, uses: 4},
			},
			returns: []tradeCell{{0, 3, "wheat"}}, slots: []tradeCell{{36, 3, "wheat"}}, inventory: []tradeCell{{0, 3, "wheat"}, {8, 12, "emerald"}},
		},
		{name: "two payments and increased price", twoCosts: true,
			steps: []purchaseClick{
				{slot: 2, uses: 3, slots: []tradeCell{{0, 37, "paper"}, {1, 3, "emerald"}}, cursor: tradeCell{count: 2, kind: "book"}},
				{slot: 30, uses: 3, slots: []tradeCell{{30, 2, "book"}}},
				{slot: 2, uses: 4, slots: []tradeCell{{0, 26, "paper"}, {1, 2, "emerald"}}, cursor: tradeCell{count: 2, kind: "book"}},
				{slot: 2, uses: 5, slots: []tradeCell{{0, 15, "paper"}, {1, 1, "emerald"}}, cursor: tradeCell{count: 4, kind: "book"}},
				{slot: 2, uses: 6, slots: []tradeCell{{0, 4, "paper"}, {slot: 1}, {slot: 2}}, cursor: tradeCell{count: 6, kind: "book"}},
				{slot: 30, uses: 6, slots: []tradeCell{{30, 8, "book"}}},
				{slot: 0, uses: 6, slots: []tradeCell{{slot: 0}}, cursor: tradeCell{count: 4, kind: "paper"}},
				{slot: 1, uses: 6, slots: []tradeCell{{1, 4, "paper"}}},
			},
			returns: []tradeCell{{1, 4, "paper"}}, slots: []tradeCell{{37, 4, "paper"}}, inventory: []tradeCell{{0, 8, "book"}, {1, 4, "paper"}},
		},
		{name: "quick move with two payments", twoCosts: true,
			steps: []purchaseClick{
				{slot: 2, mode: 1, uses: 6, slots: []tradeCell{{0, 4, "paper"}, {slot: 1}, {slot: 2}, {38, 8, "book"}}},
			},
			returns: []tradeCell{{0, 4, "paper"}}, slots: []tradeCell{{36, 4, "paper"}}, inventory: []tradeCell{{0, 4, "paper"}, {8, 8, "book"}},
		},
		{name: "split and move payments",
			steps: []purchaseClick{
				{slot: 0, button: 1, uses: 0, slots: []tradeCell{{0, 5, "wheat"}}, cursor: tradeCell{count: 6, kind: "wheat"}},
				{slot: 30, uses: 0, slots: []tradeCell{{30, 6, "wheat"}}},
				{slot: 0, uses: 0, slots: []tradeCell{{slot: 0}, {slot: 2}}, cursor: tradeCell{count: 5, kind: "wheat"}},
				{slot: 31, uses: 0, slots: []tradeCell{{31, 5, "wheat"}}},
				{slot: 31, uses: 0, slots: []tradeCell{{slot: 31}}, cursor: tradeCell{count: 5, kind: "wheat"}},
				{slot: 1, uses: 0, slots: []tradeCell{{1, 5, "wheat"}, {2, 3, "emerald"}}},
				{slot: 2, uses: 1, slots: []tradeCell{{1, 3, "wheat"}}, cursor: tradeCell{count: 3, kind: "emerald"}},
				{slot: 32, uses: 1, slots: []tradeCell{{32, 3, "emerald"}}},
			},
			returns: []tradeCell{{0, 9, "wheat"}}, slots: []tradeCell{{36, 9, "wheat"}}, inventory: []tradeCell{{0, 9, "wheat"}, {2, 3, "emerald"}},
		},
		{name: "place single units by hand", manual: true,
			steps: []purchaseClick{
				{slot: 3, uses: 0, slots: []tradeCell{{slot: 3}}, cursor: tradeCell{count: 11, kind: "wheat"}},
				{slot: 0, button: 1, uses: 0, slots: []tradeCell{{0, 1, "wheat"}}, cursor: tradeCell{count: 10, kind: "wheat"}},
				{slot: 0, button: 1, uses: 0, slots: []tradeCell{{0, 2, "wheat"}, {2, 3, "emerald"}}, cursor: tradeCell{count: 9, kind: "wheat"}},
				{slot: 4, uses: 0, slots: []tradeCell{{4, 9, "wheat"}}},
				{slot: 2, uses: 1, slots: []tradeCell{{slot: 0}, {slot: 2}}, cursor: tradeCell{count: 3, kind: "emerald"}},
				{slot: 30, uses: 1, slots: []tradeCell{{30, 3, "emerald"}}},
			},
			returns: nil, slots: nil, inventory: []tradeCell{{0, 3, "emerald"}, {10, 9, "wheat"}},
		},
		{name: "shift between storage and hotbar", manual: true,
			steps: []purchaseClick{
				{slot: 3, mode: 1, uses: 0, slots: []tradeCell{{slot: 3}, {30, 11, "wheat"}}},
				{slot: 30, mode: 1, uses: 0, slots: []tradeCell{{3, 11, "wheat"}, {slot: 30}}},
				{slot: 3, uses: 0, slots: []tradeCell{{slot: 3}}, cursor: tradeCell{count: 11, kind: "wheat"}},
				{slot: 0, uses: 0, slots: []tradeCell{{0, 11, "wheat"}, {2, 3, "emerald"}}},
				{slot: 0, mode: 1, uses: 0, slots: []tradeCell{{slot: 0}, {slot: 2}, {3, 11, "wheat"}}},
				{slot: 3, mode: 1, uses: 0, slots: []tradeCell{{slot: 3}, {30, 11, "wheat"}}},
				{slot: 30, mode: 1, uses: 0, slots: []tradeCell{{3, 11, "wheat"}, {slot: 30}}},
			},
			returns: nil, slots: nil, inventory: []tradeCell{{9, 11, "wheat"}},
		},
		{name: "hotbar and offhand swaps", offhand: tradeCell{count: 3, kind: "emerald"},
			steps: []purchaseClick{
				{slot: 2, mode: 2, uses: 1, slots: []tradeCell{{0, 9, "wheat"}, {30, 3, "emerald"}}},
				{slot: 2, button: 1, mode: 2, uses: 2, slots: []tradeCell{{0, 7, "wheat"}, {31, 3, "emerald"}}},
				{slot: 2, button: 1, mode: 2, uses: 2},
				{slot: 2, button: 40, mode: 2, uses: 3, slots: []tradeCell{{0, 5, "wheat"}}},
			},
			returns: []tradeCell{{2, 5, "wheat"}}, slots: []tradeCell{{38, 5, "wheat"}, {45, 3, "emerald"}}, inventory: []tradeCell{{0, 3, "emerald"}, {1, 3, "emerald"}, {2, 5, "wheat"}},
		},
		{name: "drop merchant outputs",
			steps: []purchaseClick{
				{slot: 2, mode: 4, uses: 1, slots: []tradeCell{{0, 9, "wheat"}}},
				{slot: 2, button: 1, mode: 4, uses: 4, slots: []tradeCell{{0, 3, "wheat"}, {slot: 2}}},
			},
			returns: []tradeCell{{0, 3, "wheat"}}, slots: []tradeCell{{36, 3, "wheat"}}, inventory: []tradeCell{{0, 3, "wheat"}},
		},
		{name: "drop individual and complete payments",
			steps: []purchaseClick{
				{slot: 0, mode: 4, uses: 0, slots: []tradeCell{{0, 10, "wheat"}}},
				{slot: 0, button: 1, mode: 4, uses: 0, slots: []tradeCell{{slot: 0}, {slot: 2}}},
				{slot: 2, mode: 4, uses: 0},
			},
			returns: nil, slots: nil, inventory: nil,
		},
		{name: "stale revisions get full contents",
			steps: []purchaseClick{
				{slot: 2, stale: true, uses: 1, slots: []tradeCell{{0, 9, "wheat"}, {2, 3, "emerald"}}, cursor: tradeCell{count: 3, kind: "emerald"}},
				{slot: 30, stale: true, uses: 1, slots: []tradeCell{{0, 9, "wheat"}, {2, 3, "emerald"}, {30, 3, "emerald"}}},
				{slot: 2, button: 1, stale: true, uses: 2, slots: []tradeCell{{0, 7, "wheat"}, {2, 3, "emerald"}, {30, 3, "emerald"}}, cursor: tradeCell{count: 3, kind: "emerald"}},
			},
			returns: []tradeCell{{0, 6, "emerald"}, {1, 7, "wheat"}}, slots: []tradeCell{{36, 6, "emerald"}, {37, 7, "wheat"}}, inventory: []tradeCell{{0, 6, "emerald"}, {1, 7, "wheat"}},
		},
		{name: "unrelated item on cursor", extra: "inventory.1 with cobblestone 3",
			steps: []purchaseClick{
				{slot: 4, uses: 0, slots: []tradeCell{{slot: 4}}, cursor: tradeCell{count: 3, kind: "cobblestone"}},
				{slot: 2, uses: 0, cursor: tradeCell{count: 3, kind: "cobblestone"}},
				{slot: 4, uses: 0, slots: []tradeCell{{4, 3, "cobblestone"}}},
				{slot: 2, uses: 1, slots: []tradeCell{{0, 9, "wheat"}}, cursor: tradeCell{count: 3, kind: "emerald"}},
				{slot: 4, uses: 1, slots: []tradeCell{{4, 3, "emerald"}}, cursor: tradeCell{count: 3, kind: "cobblestone"}},
				{slot: 2, uses: 1, cursor: tradeCell{count: 3, kind: "cobblestone"}},
			},
			returns: []tradeCell{{0, 3, "cobblestone"}, {1, 9, "wheat"}}, slots: []tradeCell{{36, 3, "cobblestone"}, {37, 9, "wheat"}}, inventory: []tradeCell{{0, 3, "cobblestone"}, {1, 9, "wheat"}, {10, 3, "emerald"}},
		},
		{name: "cursor short one space", extra: "inventory.1 with emerald 62",
			steps: []purchaseClick{
				{slot: 4, uses: 0, slots: []tradeCell{{slot: 4}}, cursor: tradeCell{count: 62, kind: "emerald"}},
				{slot: 2, uses: 0, cursor: tradeCell{count: 62, kind: "emerald"}},
				{slot: 4, uses: 0, slots: []tradeCell{{4, 62, "emerald"}}},
				{slot: 2, uses: 1, slots: []tradeCell{{0, 9, "wheat"}}, cursor: tradeCell{count: 3, kind: "emerald"}},
				{slot: 30, uses: 1, slots: []tradeCell{{30, 3, "emerald"}}},
			},
			returns: []tradeCell{{1, 9, "wheat"}}, slots: []tradeCell{{37, 9, "wheat"}}, inventory: []tradeCell{{0, 3, "emerald"}, {1, 9, "wheat"}, {10, 62, "emerald"}},
		},
		{name: "exact cursor capacity", extra: "inventory.1 with emerald 61",
			steps: []purchaseClick{
				{slot: 4, uses: 0, slots: []tradeCell{{slot: 4}}, cursor: tradeCell{count: 61, kind: "emerald"}},
				{slot: 2, button: 1, uses: 1, slots: []tradeCell{{0, 9, "wheat"}}, cursor: tradeCell{count: 64, kind: "emerald"}},
				{slot: 4, uses: 1, slots: []tradeCell{{4, 64, "emerald"}}},
				{slot: 2, button: 1, uses: 2, slots: []tradeCell{{0, 7, "wheat"}}, cursor: tradeCell{count: 3, kind: "emerald"}},
				{slot: 30, uses: 2, slots: []tradeCell{{30, 3, "emerald"}}},
			},
			returns: []tradeCell{{1, 7, "wheat"}}, slots: []tradeCell{{37, 7, "wheat"}}, inventory: []tradeCell{{0, 3, "emerald"}, {1, 7, "wheat"}, {10, 64, "emerald"}},
		},
		{name: "exchange payment and output stacks",
			steps: []purchaseClick{
				{slot: 2, uses: 1, slots: []tradeCell{{0, 9, "wheat"}}, cursor: tradeCell{count: 3, kind: "emerald"}},
				{slot: 0, uses: 1, slots: []tradeCell{{0, 3, "emerald"}, {slot: 2}}, cursor: tradeCell{count: 9, kind: "wheat"}},
				{slot: 0, uses: 1, slots: []tradeCell{{0, 9, "wheat"}, {2, 3, "emerald"}}, cursor: tradeCell{count: 3, kind: "emerald"}},
				{slot: 2, uses: 2, slots: []tradeCell{{0, 7, "wheat"}}, cursor: tradeCell{count: 6, kind: "emerald"}},
				{slot: 1, uses: 2, slots: []tradeCell{{1, 6, "emerald"}, {slot: 2}}},
				{slot: -999, uses: 2},
			},
			returns: []tradeCell{{0, 7, "wheat"}, {1, 6, "emerald"}}, slots: []tradeCell{{36, 7, "wheat"}, {37, 6, "emerald"}}, inventory: []tradeCell{{0, 7, "wheat"}, {1, 6, "emerald"}},
		},
		{name: "silent right quick move", silent: true,
			steps: []purchaseClick{
				{slot: 2, button: 1, mode: 1, uses: 4, slots: []tradeCell{{0, 3, "wheat"}, {slot: 2}, {38, 12, "emerald"}}},
			},
			returns: []tradeCell{{0, 3, "wheat"}}, slots: []tradeCell{{36, 3, "wheat"}}, inventory: []tradeCell{{0, 3, "wheat"}, {8, 12, "emerald"}},
		},
		{name: "trader quick move", trader: true,
			steps: []purchaseClick{
				{slot: 2, mode: 1, uses: 4, slots: []tradeCell{{0, 3, "wheat"}, {slot: 2}, {38, 12, "emerald"}}},
			},
			returns: []tradeCell{{0, 3, "wheat"}}, slots: []tradeCell{{36, 3, "wheat"}}, inventory: []tradeCell{{0, 3, "wheat"}, {8, 12, "emerald"}},
		},
		{name: "move single cost to the second slot",
			steps: []purchaseClick{
				{slot: 0, uses: 0, slots: []tradeCell{{slot: 0}, {slot: 2}}, cursor: tradeCell{count: 11, kind: "wheat"}},
				{slot: 1, uses: 0, slots: []tradeCell{{1, 11, "wheat"}, {2, 3, "emerald"}}},
				{slot: 2, uses: 1, slots: []tradeCell{{1, 9, "wheat"}}, cursor: tradeCell{count: 3, kind: "emerald"}},
				{slot: 3, uses: 1, slots: []tradeCell{{3, 3, "emerald"}}},
			},
			returns: []tradeCell{{0, 9, "wheat"}}, slots: []tradeCell{{36, 9, "wheat"}}, inventory: []tradeCell{{0, 9, "wheat"}, {9, 3, "emerald"}},
		},
		{name: "trader repeated purchases", trader: true,
			steps: []purchaseClick{
				{slot: 2, uses: 1, slots: []tradeCell{{0, 9, "wheat"}}, cursor: tradeCell{count: 3, kind: "emerald"}},
				{slot: 30, uses: 1, slots: []tradeCell{{30, 3, "emerald"}}},
				{slot: 2, uses: 2, slots: []tradeCell{{0, 7, "wheat"}}, cursor: tradeCell{count: 3, kind: "emerald"}},
				{slot: 30, uses: 2, slots: []tradeCell{{30, 6, "emerald"}}},
			},
			returns: []tradeCell{{1, 7, "wheat"}}, slots: []tradeCell{{37, 7, "wheat"}}, inventory: []tradeCell{{0, 6, "emerald"}, {1, 7, "wheat"}},
		},
		{name: "reverse two payments", twoCosts: true, manual: true,
			steps: []purchaseClick{
				{slot: 4, uses: 2, slots: []tradeCell{{slot: 4}}, cursor: tradeCell{count: 4, kind: "emerald"}},
				{slot: 0, uses: 2, slots: []tradeCell{{0, 4, "emerald"}}},
				{slot: 3, uses: 2, slots: []tradeCell{{slot: 3}}, cursor: tradeCell{count: 48, kind: "paper"}},
				{slot: 1, uses: 2, slots: []tradeCell{{1, 48, "paper"}, {2, 2, "book"}}},
				{slot: 2, uses: 3, slots: []tradeCell{{0, 3, "emerald"}, {1, 37, "paper"}}, cursor: tradeCell{count: 2, kind: "book"}},
				{slot: 30, uses: 3, slots: []tradeCell{{30, 2, "book"}}},
			},
			returns: []tradeCell{{1, 3, "emerald"}, {2, 37, "paper"}}, slots: []tradeCell{{37, 3, "emerald"}, {38, 37, "paper"}}, inventory: []tradeCell{{0, 2, "book"}, {1, 3, "emerald"}, {2, 37, "paper"}},
		},
		{name: "trader two payments", twoCosts: true, trader: true,
			steps: []purchaseClick{
				{slot: 2, uses: 3, slots: []tradeCell{{0, 37, "paper"}, {1, 3, "emerald"}}, cursor: tradeCell{count: 2, kind: "book"}},
				{slot: 30, uses: 3, slots: []tradeCell{{30, 2, "book"}}},
				{slot: 2, uses: 4, slots: []tradeCell{{0, 26, "paper"}, {1, 2, "emerald"}}, cursor: tradeCell{count: 2, kind: "book"}},
				{slot: 30, uses: 4, slots: []tradeCell{{30, 4, "book"}}},
			},
			returns: []tradeCell{{1, 26, "paper"}, {2, 2, "emerald"}}, slots: []tradeCell{{37, 26, "paper"}, {38, 2, "emerald"}}, inventory: []tradeCell{{0, 4, "book"}, {1, 26, "paper"}, {2, 2, "emerald"}},
		},
	}
}

// Leave the last hotbar stack as the only potential destination after
// selecting an offer. Even one free space in a matching stack permits
// a purchase. Check the actual merged count, stock and payment left.
func TestMerchantCapacityParity(t *testing.T) {
	runMobAirProbe(t, "TradeRoom", func(probe *mobAirProbe) {
		p := probe.entityReachProbe
		t := p.t
		p.command("gamemode survival")
		p.command("gamerule minecraft:spawn_mobs false")
		enableInventoryClock(p)
		for i, tc := range []struct {
			input, kind         string
			before, after, uses int32
		}{
			{"air", "emerald", 0, 12, 4},
			{"emerald 61", "emerald", 61, 64, 1},
			{"emerald 62", "emerald", 62, 64, 1},
			{"emerald 63", "emerald", 63, 64, 1},
			{"emerald 64", "emerald", 64, 64, 0},
			{"book 1", "book", 1, 1, 0},
			{`emerald[custom_name="Other"] 61`, "other", 61, 61, 0},
		} {
			t.Log(tc.input)
			p.command("clear @s")
			p.command("give @s stone 2304")
			p.command("item replace entity @s inventory.0 with wheat 11")
			p.command("item replace entity @s hotbar.8 with " + tc.input)
			tag := fmt.Sprintf("room%d", i)
			cmd := fmt.Sprintf(`summon villager 10.5 -60 .5 {Tags:[%q],NoAI:1b,NoGravity:1b,Silent:1b,Offers:{Recipes:[{buy:{id:"wheat",count:2},sell:{id:"emerald",count:3},rewardExp:0b}]}}`, tag)
			if err := p.client.Command(cmd); err != nil {
				t.Fatal(err)
			}
			id := waitEntityAtBB(t, p.client, "villager", 10.5, -60, .5)
			p.query(id, nil)
			win, state := int32(i+1), int32(1)
			opened := merchantPackets(p, func() { interactEquine(t, p.client, id) })
			initial := []tradeCell{{3, 11, "wheat"}, {38, tc.before, tc.kind}}
			for slot := 4; slot < 38; slot++ {
				initial = append(initial, tradeCell{slot, 64, "stone"})
			}
			if len(opened) != 3 || opened[1].ID != server.IDPlayContainerContent || !bytes.Equal(opened[1].Data, tradeContent(t, win, 1, initial, tradeCell{})) {
				t.Fatalf("initial inventory %+v", opened)
			}
			choice := func() {
				var b protocol.Buffer
				b.VarInt(0)
				sendChatWirePacket(t, p.client, server.IDPlaySelectTradeSB, b.Bytes())
			}
			verifyTradePackets(t, "select", merchantPackets(p, choice), win, &state, nil, []tradeCell{{0, 11, "wheat"}, {2, 3, "emerald"}, {slot: 3}})
			filled := merchantPackets(p, func() {
				if err := p.client.Command("item replace entity @s inventory.0 with stone 64"); err != nil {
					t.Fatal(err)
				}
			})
			verifyTradePackets(t, "fill", filled, win, &state, nil, []tradeCell{{3, 64, "stone"}})
			var changes []tradeCell
			if tc.uses > 0 {
				changes = append(changes, tradeCell{0, 11 - 2*tc.uses, "wheat"})
				if tc.uses == 4 {
					changes = append(changes, tradeCell{slot: 2})
				}
				changes = append(changes, tradeCell{38, tc.after, tc.kind})
			}
			quick := func() { sendTradeClick(p, win, state, 2, 0, 1) }
			verifyTradePackets(t, "quick move", merchantPackets(p, quick), win, &state, nil, changes)
			verifyTradePackets(t, "repeat", merchantPackets(p, quick), win, &state, nil, nil)
			verifyTradePackets(t, "reselect", merchantPackets(p, choice), win, &state, nil, nil)
			closed := merchantPackets(p, func() {
				var b protocol.Buffer
				b.VarInt(win)
				sendChatWirePacket(t, p.client, server.IDPlayCloseContainerSB, b.Bytes())
			})
			verifyTradePackets(t, "close", closed, 0, &state, nil, nil)
			offer := merchantExamples()["wheat"]
			offer.saved["rewardExp"] = int8(0)
			if tc.uses > 0 {
				offer.saved["uses"] = tc.uses
			}
			f := merchantFixture{kind: "villager", region: "plains", profession: "none", level: 1, xp: tc.uses, recipes: []merchantExample{offer}}
			f.check(t, p.query(id, nil), true)
			plan := tradePlan{name: tc.input}
			for slot := 0; slot < 36; slot++ {
				item := tradeCell{slot, 64, "stone"}
				if slot == 8 {
					item = tradeCell{slot, tc.after, tc.kind}
				}
				plan.inventory = append(plan.inventory, item)
			}
			plan.checkOwner(p)
			p.command("tp @e[tag=" + tag + ",limit=1] 30.5 -60 20.5")
		}
	})
}
