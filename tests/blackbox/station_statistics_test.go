//go:build blackbox

package blackbox

import (
	"bytes"
	"slices"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// An action can award a statistic without opening a screen. Track both
// outcomes independently and require the acknowledgment on the same stream.
type stationStats struct {
	d           *clickDriver
	seq, window int32
	packets     []usePkt
	counts      map[int32]int32
}

func runStationStats(t *testing.T, check func(*stationStats)) {
	const actor = "StationStats"
	tg := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(actor)}, nil)
	defer tg.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			d := newClickDriverStation(t, target.addr, actor, "chest", 2, nil, nil, true, 6)
			d.clickQuery = 700
			p := &stationStats{d: d, packets: d.opened, counts: make(map[int32]int32)}
			d.observe = func(q usePkt) { p.packets = append(p.packets, q) }
			p.check("initial chest", []int32{11}, 2, 59, false)
			p.check("unchanged", nil, -1, 0, false)
			p.seq = 720
			check(p)
		})
	}
}

func (p *stationStats) barrier(label string) {
	p.d.t.Helper()
	p.d.awaitClickQuery(label, func(pkts []usePkt) { p.d.foldPkts(pkts) })
}

func (p *stationStats) command(cmd string) {
	p.d.t.Helper()
	sendCommand(p.d.t, p.d.pw, cmd)
	p.barrier(cmd)
}

func (p *stationStats) use(label string, menu, stat int32) {
	p.d.t.Helper()
	p.interact(label, menu, stat, false)
}

func (p *stationStats) scoredUse(label string, menu, stat int32) {
	p.d.t.Helper()
	p.interact(label, menu, stat, true)
}

func (p *stationStats) interact(label string, menu, stat int32, displayed bool) {
	p.d.t.Helper()
	p.packets = nil
	p.seq++
	sendUseItemOn(p.d.t, p.d.pw, 8, -61, 0, 1, p.seq)
	p.barrier(label)
	p.d.awaitSnapshot(label, func(clickSnap) bool { return slices.Contains(judgeUse(p.packets).acks, p.seq) })
	p.check(label, []int32{p.seq}, menu, stat, displayed)
}

func (p *stationStats) check(label string, acks []int32, menu, stat int32, displayed bool) {
	d, t := p.d, p.d.t
	t.Helper()
	if err := d.pw.WritePacket(server.IDPlayClientStatusSB, []byte{1}); err != nil {
		t.Fatal(err)
	}
	p.barrier(label + " stats")
	var stats, wantStats []statEntry
	var screens, wantScreens [][2]int32
	var answers int
	for _, pkt := range p.packets {
		r := protocol.NewPacketReader(pkt.data)
		switch pkt.id {
		case server.IDPlayOpenScreen:
			w, e := r.VarInt()
			kind, b := r.VarInt()
			if e != nil || b != nil {
				t.Fatalf("%s invalid screen %x", label, pkt.data)
			}
			screens = append(screens, [2]int32{w, kind})
		case server.LatestVersion().IDs.PlayAwardStats:
			answers++
			n, err := r.VarInt()
			if err != nil || n < 0 {
				t.Fatalf("%s statistics size %x", label, pkt.data)
			}
			for range n {
				cat, a := r.VarInt()
				key, b := r.VarInt()
				v, c := r.VarInt()
				if a != nil || b != nil || c != nil {
					t.Fatalf("%s short statistic %x", label, pkt.data)
				}
				row := statEntry{cat, key, v}
				if !isTimedStat(row) {
					stats = append(stats, row)
				}
			}
			if r.Remaining() != 0 {
				t.Fatalf("%s trailing statistics %x", label, pkt.data)
			}
		}
	}
	if menu >= 0 {
		p.window++
		wantScreens = append(wantScreens, [2]int32{p.window, menu})
	}
	if stat > 0 {
		p.counts[stat]++
		wantStats = append(wantStats, statEntry{8, stat, p.counts[stat]})
	}
	got := judgeUse(p.packets).acks
	if answers != 1 || !slices.Equal(got, acks) || !slices.Equal(screens, wantScreens) || !slices.Equal(stats, wantStats) {
		t.Fatalf("%s: replies=%d ack=%v screens=%v stats=%v, want 1 %v %v %v", label, answers, got, screens, stats, acks, wantScreens, wantStats)
	}
	if displayed {
		p.checkScoreOrder(label, menu)
	}
	if menu >= 0 {
		d.close()
	}
	p.packets = nil
}

func TestStationInteractionStatsParity(t *testing.T) {
	cases := []struct {
		block      string
		menu, stat int32
	}{
		{"crafting_table", 12, 58},
		{"cartography_table", 23, 67},
		{"grindstone", 15, 74},
		{"stonecutter", 24, 69},
		{"smithing_table", 21, 76},
		{"loom", 18, 68},
		{"anvil", 8, 73},
		{"chipped_anvil", 8, 73},
		{"damaged_anvil", 8, 73},
		{"enchanting_table", 13, 0},
		{"furnace", 14, 57},
		{"blast_furnace", 10, 63},
		{"smoker", 22, 64},
		{"hopper", 16, 48},
		{"dispenser", 6, 49},
		{"dropper", 6, 47},
		{"brewing_stand", 11, 45},
		{"beacon", 9, 46},
		{"chest", 2, 59},
		{"trapped_chest", 2, 53},
		{"barrel", 2, 62},
		{"ender_chest", 2, 54},
		{"shulker_box", 20, 61},
		{"red_shulker_box", 20, 61},
		{"crafter", 7, 0},
		{"lectern", -1, 0},
		{"campfire", -1, 0},
	}
	runStationStats(t, func(p *stationStats) {
		for _, mode := range []string{"survival", "creative", "spectator"} {
			p.command("gamemode " + mode)
			for _, tc := range cases {
				p.command("setblock 8 -61 0 " + tc.block)
				menu, stat := tc.menu, tc.stat
				if mode == "spectator" {
					stat = 0
					if tc.block == "ender_chest" {
						menu = -1
					}
				}
				p.use(mode+" "+tc.block, menu, stat)
			}
		}
	})
}
func TestStationRefusalStatsParity(t *testing.T) {
	runStationStats(t, func(p *stationStats) {
		for _, tc := range []struct {
			block      string
			menu, stat int32
		}{
			{"chest", 2, 59},
			{"trapped_chest", 2, 53},
			{"barrel", 2, 62},
			{"ender_chest", 2, 54},
			{"shulker_box", 20, 61},
			{"red_shulker_box", 20, 61},
			{"furnace", 14, 57},
			{"blast_furnace", 10, 63},
			{"smoker", 22, 64},
			{"hopper", 16, 48},
			{"dispenser", 6, 49},
			{"dropper", 6, 47},
			{"brewing_stand", 11, 45},
			{"beacon", 9, 46},
			{"crafter", 7, 0},
		} {
			p.command("setblock 8 -61 0 air")
			p.command("setblock 8 -61 0 " + tc.block + `{lock:{items:"minecraft:stone"}}`)
			p.command("gamemode survival")
			if tc.block == "ender_chest" {
				p.use("no lock "+tc.block, tc.menu, tc.stat)
			} else {
				// The lock refusal spends a window ID without a screen. The
				// next spectator or key-holder open must show that gap.
				p.window++
				p.use("locked "+tc.block, -1, tc.stat)
			}
			p.command("gamemode spectator")
			menu := tc.menu
			if tc.block == "ender_chest" {
				menu = -1
			}
			p.use("spectator "+tc.block, menu, 0)
			p.command("gamemode survival")
			p.command("item replace entity @s hotbar.0 with stone")
			p.use("key "+tc.block, tc.menu, tc.stat)
			p.command("clear @s")
		}
		for _, tc := range []struct {
			block      string
			menu, stat int32
			lid        bool
		}{
			{"chest", 2, 59, true}, {"trapped_chest", 2, 53, true}, {"ender_chest", 2, 54, true},
			{"shulker_box", 20, 61, true}, {"barrel", 2, 62, false}, {"crafting_table", 12, 58, false},
			{"lectern[has_book=true]", 17, 65, false},
		} {
			p.command("setblock 8 -61 0 " + tc.block)
			p.command("setblock 8 -60 0 stone")
			menu, stat := tc.menu, tc.stat
			if tc.lid {
				menu, stat = -1, 0
			}
			p.use("stone above "+tc.block, menu, stat)
			p.command("setblock 8 -60 0 air")
			p.use("clear above "+tc.block, tc.menu, tc.stat)
		}
	})
}

// The sidebar starts at zero even if a statistic has already
// accumulated. A successful open sends all initial properties
// before the score. A failed key sends a denial first.
func (p *stationStats) checkScoreOrder(label string, menu int32) {
	t := p.d.t
	t.Helper()
	var order, want []string
	var score protocol.Buffer
	score.String("StationStats")
	score.String("Access")
	if menu >= 0 {
		score.VarInt(1)
		want = append(want, "screen", "slots")
		for range map[int32]int{14: 4, 9: 3, 17: 1, 8: 1, 21: 1, 11: 2}[menu] {
			want = append(want, "property")
		}
	} else {
		score.VarInt(2)
		want = append(want, "denied")
	}
	score.Bool(false)
	score.Bool(false)
	want = append(want, "score", "ack", "stats")
	for _, q := range p.packets {
		switch q.id {
		case server.IDPlayOpenScreen:
			order = append(order, "screen")
		case server.IDPlayContainerContent:
			order = append(order, "slots")
		case server.IDPlayContainerProperty:
			order = append(order, "property")
		case server.IDPlaySystemChatCB:
			if chatKey(q.data) == "container.isLocked" {
				if q.data[len(q.data)-1] != 1 {
					t.Fatalf("%s: denial not on action bar", label)
				}
				order = append(order, "denied")
			}
		case server.IDPlayUpdateScore:
			if !bytes.Equal(q.data, score.Bytes()) {
				t.Fatalf("%s: score %x want %x", label, q.data, score.Bytes())
			}
			order = append(order, "score")
		case server.IDPlayBlockChangedAck:
			order = append(order, "ack")
		case server.LatestVersion().IDs.PlayAwardStats:
			order = append(order, "stats")
		}
	}
	if !slices.Equal(order, want) {
		t.Fatalf("%s: packet order %v want %v", label, order, want)
	}
}

func TestStationStatOrderParity(t *testing.T) {
	runStationStats(t, func(p *stationStats) {
		p.command("gamemode survival")
		for _, tc := range []struct {
			block      string
			menu, stat int32
			key        string
		}{
			{"chest", 2, 59, "open_chest"},
			{"trapped_chest", 2, 53, "trigger_trapped_chest"},
			{"crafting_table", 12, 58, "interact_with_crafting_table"},
			{"ender_chest", 2, 54, "open_enderchest"},
			{"furnace", 14, 57, "interact_with_furnace"},
			{"hopper", 16, 48, "inspect_hopper"},
			{"barrel", 2, 62, "open_barrel"},
			{"shulker_box", 20, 61, "open_shulker_box"},
			{"dispenser", 6, 49, "inspect_dispenser"},
			{"beacon", 9, 46, "interact_with_beacon"},
			{"lectern[has_book=true]", 17, 65, "interact_with_lectern"},
			{"anvil", 8, 73, "interact_with_anvil"},
			{"smithing_table", 21, 76, "interact_with_smithing_table"},
			{"brewing_stand", 11, 45, "interact_with_brewingstand"},
		} {
			p.command("scoreboard objectives add Access minecraft.custom:minecraft." + tc.key)
			p.command("scoreboard objectives setdisplay sidebar Access")
			p.command("setblock 8 -61 0 air")
			p.command("setblock 8 -61 0 " + tc.block)
			p.scoredUse("open."+tc.block, tc.menu, tc.stat)
			switch tc.block {
			case "chest", "trapped_chest", "furnace", "hopper", "barrel", "shulker_box", "dispenser", "beacon", "brewing_stand":
				p.command("setblock 8 -61 0 air")
				p.command("setblock 8 -61 0 " + tc.block + `{lock:{items:"minecraft:stone"}}`)
				p.window++
				p.scoredUse("locked."+tc.block, -1, tc.stat)
			}
			p.command("scoreboard objectives remove Access")
		}
	})
}
