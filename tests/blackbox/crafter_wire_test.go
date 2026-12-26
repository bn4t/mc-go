package blackbox

import (
	"fmt"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// TestCrafterWireParity: the crafter's broadcast layer end-to-end —
// the slot-enable + TRIGGERED containerData props on open, the prop
// packet a slot toggle pushes to its viewers, the TRIGGERED/CRAFTING
// blockstate updates on arm/craft/release, the silent full-insert into
// a front container, and the 1050 click on a failed craft.
func TestCrafterWireParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("CraftW"),
	}, func(s *server.Server) {
		s.GameMode = server.GameModeCreative
	})
	defer targets.cleanup()

	type lev struct{ id, data int32 }
	type phase struct {
		bu    []int32 // blockstate ids written at the crafter pos, in order
		ev    []lev   // level events at the crafter pos
		spawn bool    // an item entity spawned during the phase
	}
	type wire struct {
		win      int32
		menu     int32
		props    map[int16]int16
		phases   map[string]*phase
		prop2Seq []int16 // prop-2 values as they arrived (toggle trace)
	}

	cpos := [3]int32{8, -60, 8}
	itemType, _ := server.EntityTypeID("item")

	run := func(addr string) *wire {
		out := &wire{props: map[int16]int16{}, phases: map[string]*phase{}}
		var openAcks int
		cur := "join"
		out.phases[cur] = &phase{}
		fold := func(pkts []usePkt) {
			ph := out.phases[cur]
			for _, p := range pkts {
				r := protocol.NewPacketReader(p.data)
				switch p.id {
				case server.IDPlayBlockChangedAck:
					if cur == "open" {
						seq, err := r.VarInt()
						if err != nil || r.Remaining() != 0 || seq != 1 {
							t.Fatalf("%s: malformed opening acknowledgment %x", addr, p.data)
						}
						openAcks++
					}
				case server.IDPlayOpenScreen:
					wv, e1 := r.VarInt()
					menu, e2 := r.VarInt()
					if e1 == nil && e2 == nil {
						out.win = wv
						out.menu = menu
					}
				case server.IDPlayContainerProperty:
					wv, e0 := r.VarInt()
					prop, e1 := r.Short()
					val, e2 := r.Short()
					if e0 != nil || e1 != nil || e2 != nil || r.Remaining() != 0 {
						t.Fatalf("%s: malformed crafter property %x", addr, p.data)
					}
					if wv != out.win {
						continue
					}
					if cur == "open" {
						_, seen := out.props[prop]
						if seen || prop < 0 || prop > 9 || val != 0 {
							t.Fatalf("%s: initial property %d=%d (repeated %v)", addr, prop, val, seen)
						}
					}
					out.props[prop] = val
					if prop == 2 {
						out.prop2Seq = append(out.prop2Seq, val)
					}
				case server.IDPlayBlockUpdateCB:
					x, y, z, e1 := r.Position()
					st, e2 := r.VarInt()
					if e1 == nil && e2 == nil && [3]int32{x, y, z} == cpos {
						ph.bu = append(ph.bu, st)
					}
				case server.IDPlayLevelEvent:
					id, e1 := r.Int()
					x, y, z, e2 := r.Position()
					data, e3 := r.Int()
					if e1 == nil && e2 == nil && e3 == nil && [3]int32{x, y, z} == cpos {
						ph.ev = append(ph.ev, lev{id, data})
					}
				case server.IDPlaySpawnEntity:
					if _, e := r.VarInt(); e != nil {
						continue
					}
					if _, e := r.Read(16); e != nil {
						continue
					}
					if typ, e := r.VarInt(); e == nil && typ == itemType {
						ph.spawn = true
					}
				}
			}
		}
		sink, pw := useCellSetup(t, addr, "CraftW", true, false)
		step := func(name string, do func()) {
			cur = name
			out.phases[name] = &phase{}
			if do != nil {
				do()
			}
			settleUse(t, sink, fold, name)
		}
		awaitState := func(condition, marker string) {
			t.Helper()
			received := false
			deadline := time.Now().Add(10 * time.Second)
			for !received && time.Now().Before(deadline) {
				sendCommand(t, pw, "execute "+condition+" run say "+marker)
				settleUse(t, sink, func(pkts []usePkt) {
					fold(pkts)
					for _, p := range pkts {
						if p.id == server.LatestVersion().IDs.PlayDisguisedChat &&
							structureSaidBB([]string{fmt.Sprintf("%#x:%s", p.id, p.data)}, marker) {
							received = true
						}
					}
				}, cur)
			}
			if !received {
				t.Fatalf("%s: %s missing applied state %q", addr, cur, condition)
			}
		}
		step("setup", func() {
			sendCommand(t, pw, "tp @s 8.5 -60 12.5 0 0")
			sendCommand(t, pw, "setblock 8 -60 8 minecraft:crafter[orientation=north_up]")
			sendCommand(t, pw, "say SETUP")
		})

		// Observe both placement and player arrival before use. A pause
		// in chat traffic can fall inside the initial teleport.
		awaitState("if block 8 -60 8 minecraft:crafter[orientation=north_up] if entity @s[x=8,y=-60,z=12,dx=1,dy=1,dz=1]", "CRAFTER_READY")
		step("open", func() {
			sendUseItemOn(t, pw, 8, -60, 8, 1, 1)
		})
		// Keep recording the same use until its numbered acknowledgment
		// and menu arrive. Never click again to recover a missing receipt.
		openDeadline := time.Now().Add(15 * time.Second)
		for (out.win == 0 || openAcks == 0 || len(out.props) < 10) && time.Now().Before(openDeadline) {
			settleUse(t, sink, fold, cur)
		}
		if out.win <= 0 || openAcks != 1 || len(out.props) != 10 {
			t.Fatalf("%s: opening window %d with %d acknowledgments, properties %v", addr, out.win, openAcks, out.props)
		}

		slotState := func(slot int32, enabled bool) func() {
			return func() {
				var b protocol.Buffer
				b.VarInt(slot)
				b.VarInt(out.win)
				b.Bool(enabled)
				_ = pw.WritePacket(server.IDPlayContainerSlotStateChangedSB, b.Bytes())
			}
		}
		step("toggleOff", slotState(2, false))
		step("toggleOn", slotState(2, true))
		step("close", func() {
			var b protocol.Buffer
			b.VarInt(out.win)
			_ = pw.WritePacket(server.IDPlayCloseContainerSB, b.Bytes())
		})

		fill := func() {
			// minecraft:crafter recipe — III / ICI / RDR.
			grid := []string{
				"iron_ingot", "iron_ingot", "iron_ingot",
				"iron_ingot", "crafting_table", "iron_ingot",
				"redstone", "dropper", "redstone",
			}
			for i, it := range grid {
				sendCommand(t, pw, fmt.Sprintf("item replace block 8 -60 8 container.%d with minecraft:%s", i, it))
			}
		}

		step("fill", func() {
			fill()
			sendCommand(t, pw, "say FILL")
		})
		// Arm: redstone below the crafter. Wait for the output spawn and
		// completed animation before removing the power source.
		step("arm", func() {
			sendCommand(t, pw, "setblock 8 -61 8 minecraft:redstone_block")
			sendCommand(t, pw, "say ARM")
		})
		deadline := time.Now().Add(10 * time.Second)
		for !out.phases["arm"].spawn && time.Now().Before(deadline) {
			settleUse(t, sink, fold, "arm")
		}
		if !out.phases["arm"].spawn {
			t.Fatalf("%s: no item spawned from the first craft", addr)
		}
		awaitState("if block 8 -60 8 minecraft:crafter[crafting=false,triggered=true]", "CRAFTER_DISPENSED")
		step("off", func() {
			sendCommand(t, pw, "setblock 8 -61 8 minecraft:air")
			sendCommand(t, pw, "say OFF")
		})
		awaitState("if block 8 -60 8 minecraft:crafter[triggered=false]", "CRAFTER_DISPENSER_RELEASED")
		// A chest at the crafter's north face eats the whole result:
		// vanilla's dispenseItem early-outs on a full insert, so no
		// spawn, no 1049/2010.
		step("insert", func() {
			sendCommand(t, pw, "setblock 8 -60 7 minecraft:chest")
			fill()
			sendCommand(t, pw, "setblock 8 -61 8 minecraft:redstone_block")
			sendCommand(t, pw, "say INS")
		})
		awaitState("if items block 8 -60 7 container.* minecraft:crafter if block 8 -60 8 minecraft:crafter[crafting=false,triggered=true]", "CRAFTER_INSERTED")
		step("insertOff", func() {
			sendCommand(t, pw, "setblock 8 -61 8 minecraft:air")
		})
		awaitState("if block 8 -60 8 minecraft:crafter[triggered=false]", "CRAFTER_RELEASED")
		// Empty grid on a fresh rising edge: arm BU + the 1050 click,
		// and nothing else.
		step("fail", func() {
			sendCommand(t, pw, "setblock 8 -61 8 minecraft:redstone_block")
			sendCommand(t, pw, "say FAIL")
		})
		return out
	}

	t.Log("observing vanilla crafter")
	want := run(targets.vanilla)
	t.Log("observing mc-go crafter")
	got := run(targets.mcgo)

	check := func(name string, a, b any) {
		t.Helper()
		if fmt.Sprintf("%v", a) != fmt.Sprintf("%v", b) {
			t.Errorf("%s: vanilla=%v mc-go=%v", name, a, b)
		}
	}
	check("menu", want.menu, got.menu)
	check("props", want.props, got.props)
	check("prop2Seq", want.prop2Seq, got.prop2Seq)
	check("buArm", want.phases["arm"].bu, got.phases["arm"].bu)
	check("buOff", want.phases["off"].bu, got.phases["off"].bu)
	check("buIns", want.phases["insert"].bu, got.phases["insert"].bu)
	check("buInsOff", want.phases["insertOff"].bu, got.phases["insertOff"].bu)
	check("buFail", want.phases["fail"].bu, got.phases["fail"].bu)
	check("evArm", want.phases["arm"].ev, got.phases["arm"].ev)
	check("evIns", want.phases["insert"].ev, got.phases["insert"].ev)
	check("evFail", want.phases["fail"].ev, got.phases["fail"].ev)
	check("spawnArm", want.phases["arm"].spawn, got.phases["arm"].spawn)
	check("spawnIns", want.phases["insert"].spawn, got.phases["insert"].spawn)
	check("spawnFail", want.phases["fail"].spawn, got.phases["fail"].spawn)
}
