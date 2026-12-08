package blackbox

// TestPigBoostParity pins ItemBasedSteering's boost on a saddled pig,
// measured from 26.2's Pig + FoodOnAStickItem + ItemBasedSteering:
//
//   - DATA_BOOST_TIME (idx18, int) — a use of carrot_on_a_stick while
//     controlling the pig rolls it to rand(841)+140 exactly once
//     (boost() latches boosting until tickBoost counts past the
//     total; a second use while boosting falls through to PASS and
//     never re-emits or re-wears).
//   - The stick takes consumeItemDamage=7 via hurtAndConvertOnBreak:
//     a stick at damage 20+7 >= 25 transmutes into a fresh
//     fishing_rod instead of breaking — visible on the hotbar slot
//     resync.
//
// Mount is the entity Interact on the saddled pig (empty hand), then
// a /give for the stick, then a use_item against open air.

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// boostEmits scans 0x63 set_entity_data lines for the pig's idx18
// int entry, returning the emit count and the last value.
func boostEmits(lines []string, pigID int32) (count int, val int32) {
	for _, l := range lines {
		i := strings.IndexByte(l, ':')
		if i < 0 || l[:i] != "0x63" {
			continue
		}
		r := protocol.NewPacketReader([]byte(l[i+1:]))
		id, e := r.VarInt()
		if e != nil || id != pigID {
			continue
		}
		for {
			idx, err := r.Byte()
			if err != nil || idx == 0xFF {
				break
			}
			ser, err2 := r.Byte()
			if err2 != nil {
				break
			}
			if idx == 18 && ser == 1 {
				v, _ := r.VarInt()
				count++
				val = v
				continue
			}
			// Holder/variant serializers (21+) read a VarInt; the
			// scalar set rides skipMetaVal.
			if ser >= 21 {
				if _, err := r.VarInt(); err != nil {
					break
				}
				continue
			}
			if !skipMetaVal(r, ser) {
				break
			}
		}
	}
	return
}

func TestPigBoostParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("Boost"),
	}, nil)
	defer targets.cleanup()

	run := func(addr string) (emits int, boostVal int32, rodSwap bool) {
		c, pr, pw := joinPlayBlackbox(t, addr, "Boost")
		defer c.Close()
		sink := newChatSink(pr, pw)
		sendClientInformationVD(t, pw, 2)
		_ = pw.WritePacket(server.IDPlayPlayerLoadedSB, nil)
		time.Sleep(500 * time.Millisecond)
		sendCommand(t, pw, "gamemode survival Boost")
		sendCommand(t, pw, "tp @s 8.5 -60 8.5 0 0")
		sendCommand(t, pw, `summon minecraft:pig 8.5 -60 10.5 {equipment:{saddle:{id:"minecraft:saddle",count:1}},NoAI:1b}`)

		// Capture the pig's entity id from its spawn packet.
		var pigID int32
		end := time.Now().Add(8 * time.Second)
		for time.Now().Before(end) && pigID == 0 {
			for _, l := range sink.take() {
				i := strings.IndexByte(l, ':')
				if i < 0 {
					continue
				}
				if l[:i] != "0x1" {
					continue
				}
				r := protocol.NewPacketReader([]byte(l[i+1:]))
				id, e1 := r.VarInt()
				if e1 != nil {
					continue
				}
				if _, e2 := r.Read(16); e2 != nil {
					continue
				}
				typ, e3 := r.VarInt()
				if e3 == nil && typ == 100 {
					pigID = id
				}
			}
			time.Sleep(100 * time.Millisecond)
		}
		if pigID == 0 {
			t.Fatalf("%s: no pig spawn packet", addr)
		}
		// Mount empty-handed, then take the stick and boost.
		var ib protocol.Buffer
		ib.VarInt(pigID)
		ib.VarInt(0) // interact
		ib.VarInt(0) // main hand
		ib.Bool(false)
		_ = pw.WritePacket(server.IDPlayInteractSB, ib.Bytes())
		time.Sleep(600 * time.Millisecond)
		sendCommand(t, pw, "give @s minecraft:carrot_on_a_stick[minecraft:damage=20]")
		time.Sleep(600 * time.Millisecond)
		sink.take() // drain give/mount noise

		use := func() {
			var ub protocol.Buffer
			ub.VarInt(0) // hand
			ub.VarInt(0) // sequence
			ub.Float(0)  // yaw
			ub.Float(0)  // pitch
			_ = pw.WritePacket(server.IDPlayUseItemSB, ub.Bytes())
		}
		use()
		// Wait for the single boost emit, then reuse inside the same
		// boost window and confirm nothing new lands.
		lines := []string{}
		end = time.Now().Add(5 * time.Second)
		for time.Now().Before(end) {
			lines = append(lines, sink.take()...)
			if c, _ := boostEmits(lines, pigID); c > 0 {
				break
			}
			time.Sleep(80 * time.Millisecond)
		}
		emits, boostVal = boostEmits(lines, pigID)
		use()
		time.Sleep(1200 * time.Millisecond)
		lines = append(lines, sink.take()...)
		emits, boostVal = boostEmits(lines, pigID)

		// The 20+7 wear crossed 25 — the transform writes back a fresh
		// fishing_rod, which vanilla resyncs through set_content
		// (0x12: window, state, count, count×slot stacks, carried).
		rod, _ := world.ItemID("fishing_rod")
		for _, l := range lines {
			i := strings.IndexByte(l, ':')
			if i < 0 || (l[:i] != "0x12" && l[:i] != "0x14") {
				continue
			}
			r := protocol.NewPacketReader([]byte(l[i+1:]))
			_, _ = r.VarInt() // window
			_, _ = r.VarInt() // state
			if l[:i] == "0x12" {
				n, err := r.VarInt()
				if err != nil || n < 0 || n > 128 {
					continue
				}
				// Slots lead count-then-id; only slot 36 matters and
				// it is always the first (only) non-empty slot —
				// earlier slots read count=0 with no id. Bail at 36:
				// component payloads can't be skipped untyped.
				for sl := int32(0); sl < n && sl <= 36; sl++ {
					cnt, _ := r.VarInt()
					if cnt <= 0 {
						continue
					}
					id, _ := r.VarInt()
					if sl == 36 && id == rod {
						rodSwap = true
					}
					break // a non-empty slot's component tail isn't skippable
				}
				continue
			}
			slot, err := r.Short()
			if err != nil || slot != 36 {
				continue
			}
			cnt, _ := r.VarInt()
			id, _ := r.VarInt()
			if cnt == 1 && id == rod {
				rodSwap = true
			}
		}
		return emits, boostVal, rodSwap
	}

	ve, vv, vr := run(targets.vanilla)
	me, mv, mr := run(targets.mcgo)
	if ve != 1 || vv < 140 || vv > 980 {
		t.Fatalf("vanilla: emits=%d boost=%v, want 1 emit in [140,980]", ve, vv)
	}
	if !vr {
		t.Fatalf("vanilla: no fishing_rod slot resync")
	}
	if me != ve || (mv < 140 || mv > 980) {
		t.Fatalf("mcgo: emits=%d boost=%v, want %d emit in [140,980]", me, mv, ve)
	}
	if mr != vr {
		t.Fatalf("mcgo: rodSwap=%v, want %v", mr, vr)
	}
}

// TestStriderParity follows the tracked strider through cold ground, lava and a boost.
func TestStriderParity(t *testing.T) {
	const name = "Boost"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()

	const disguisedChat = 0x21
	const setPassengers = 0x6b
	const speedID = 26
	kind, _ := server.EntityTypeID("strider")
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			var sid int32
			var states []bool
			var boosts []int32
			var speed modeAttr
			var haveSpeed, mounted bool
			command := func(text string) ([]string, int64, bool) {
				var lines []string
				var age int64
				var measured bool
				for _, packet := range capturePlayCommand(t, peer, text, server.IDPlaySpawnEntity, server.IDPlayEntityMetadata, server.IDPlayUpdateAttributes, disguisedChat, setPassengers) {
					r := protocol.NewPacketReader(packet.Data)
					switch packet.ID {
					case server.IDPlaySystemChatCB, disguisedChat:
						line := fmt.Sprintf("%#x:%s", packet.ID, packet.Data)
						lines = append(lines, line)
						key, args, valid := componentArgs(line)
						if valid && key == "commands.time.query.gametime" && len(args) == 1 {
							age, measured = args[0].(int64)
						}
					case server.IDPlaySpawnEntity:
						id, first := r.VarInt()
						_, second := r.UUID()
						entityType, third := r.VarInt()
						if first == nil && second == nil && third == nil && entityType == kind {
							sid = id
						}
					case server.IDPlayEntityMetadata, server.IDPlayUpdateAttributes:
						id, err := r.VarInt()
						if err != nil || sid == 0 || id != sid {
							continue
						}
						if packet.ID == server.IDPlayUpdateAttributes {
							for _, row := range parseModeAttrs(t, packet.Data) {
								if row.id == speedID {
									speed, haveSpeed = row, true
								}
							}
							continue
						}
						body, err := r.Read(r.Remaining())
						if err != nil {
							t.Fatal(err)
						}
						fields := decodeMetaEntries(t, body)
						if entry, ok := fields[19]; ok {
							if entry.typ != 8 || len(entry.val) != 1 || entry.val[0] > 1 {
								t.Fatalf("bad strider temperature metadata %+v", entry)
							}
							states = append(states, entry.val[0] == 1)
						}
						if entry, ok := fields[18]; ok {
							value, err := protocol.NewPacketReader(entry.val).VarInt()
							if err != nil || entry.typ != 1 {
								t.Fatalf("bad strider boost metadata %+v", entry)
							}
							boosts = append(boosts, value)
						}
					case setPassengers:
						vehicle, first := r.VarInt()
						count, second := r.VarInt()
						rider, third := r.VarInt()
						if first == nil && second == nil && third == nil && vehicle == sid && count == 1 && rider == peer.EntityID && r.Remaining() == 0 {
							mounted = true
						}
					}
				}
				return lines, age, measured
			}
			age := func() int64 {
				_, value, ok := command("time query gametime")
				if !ok {
					t.Fatal("no typed game-time reply")
				}
				return value
			}
			step := func(ticks int64) {
				t.Helper()
				want := age() + ticks
				command(fmt.Sprintf("tick step %d", ticks))
				deadline := time.Now().Add(8 * time.Second)
				for observed := age(); observed != want; observed = age() {
					if observed > want || time.Now().After(deadline) {
						t.Fatalf("game-time %d, want %d", observed, want)
					}
					time.Sleep(25 * time.Millisecond)
				}
				command("data get entity @e[type=minecraft:strider,tag=TempProbe,limit=1] Pos")
			}
			witness := func(condition string) {
				t.Helper()
				const marker = "STRIDER_WITNESS"
				lines, _, _ := command("execute " + condition + " run say " + marker)
				if !structureSaidBB(lines, marker) {
					t.Fatalf("missing command witness for %s", condition)
				}
			}

			command("tick freeze")
			command("gamemode survival @s")
			command("tp @s 8.5 -60.0 8.5 0 0")
			command(`summon minecraft:strider 8.5 -60.0 10.5 {Tags:["TempProbe"],equipment:{saddle:{id:"minecraft:saddle",count:1}}}`)
			if sid == 0 {
				t.Fatal("no tracked strider")
			}
			witness("if data entity @s {Pos:[8.5d,-60.0d,8.5d]}")
			witness("at @e[type=minecraft:strider,tag=TempProbe,limit=1] unless block ~ ~-1 ~ minecraft:lava")
			states, haveSpeed = nil, false
			step(6)
			const coldAmount = float64(float32(-0.34))
			const baseSpeed = float64(float32(0.175))
			if len(states) != 1 || !states[0] || !haveSpeed || speed.base != baseSpeed {
				t.Fatalf("cold transition metadata=%v speed=%+v present=%t", states, speed, haveSpeed)
			}
			t.Run("cold_modifier", func(t *testing.T) {
				if len(speed.mods) != 1 || speed.mods[0] != (modeMod{key: "minecraft:suffocating", amount: coldAmount, op: 1}) {
					t.Fatalf("cold speed modifiers=%+v", speed.mods)
				}
			})

			command("execute at @e[type=minecraft:strider,tag=TempProbe,limit=1] run setblock ~ ~-1 ~ minecraft:lava")
			witness("at @e[type=minecraft:strider,tag=TempProbe,limit=1] if block ~ ~-1 ~ minecraft:lava")
			states, haveSpeed = nil, false
			step(6)
			if len(states) != 1 || states[0] || !haveSpeed || speed.base != baseSpeed || len(speed.mods) != 0 {
				t.Fatalf("warm transition metadata=%v speed=%+v present=%t", states, speed, haveSpeed)
			}
			t.Logf("one cold and one warm transition, final base speed=%g with no modifiers", speed.base)

			var interact protocol.Buffer
			interact.VarInt(sid)
			interact.VarInt(0)
			interact.VarInt(0)
			interact.Bool(false)
			sendChatWirePacket(t, peer, server.IDPlayInteractSB, interact.Bytes())
			command("data get entity @s Pos")
			if !mounted {
				step(3)
			}
			if !mounted {
				t.Fatal("missing passenger packet for the strider and player")
			}
			command("item replace entity @s weapon.mainhand with minecraft:warped_fungus_on_a_stick")
			witness("if items entity @s weapon.mainhand minecraft:warped_fungus_on_a_stick")
			boosts = nil
			var use protocol.Buffer
			use.VarInt(0)
			use.VarInt(91)
			use.Float(0)
			use.Float(0)
			sendChatWirePacket(t, peer, server.IDPlayUseItemSB, use.Bytes())
			step(6)
			if len(boosts) != 1 || boosts[0] < 140 || boosts[0] > 980 {
				t.Fatalf("boost metadata=%v, want one duration in [140,980]", boosts)
			}
		})
	}
}
