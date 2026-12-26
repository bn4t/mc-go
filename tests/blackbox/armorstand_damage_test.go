//go:build blackbox

package blackbox

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// The damage reply, existence of the entity, remaining health and
// wire effects all vary independently for an armor stand.
type standTrial struct {
	fields, source string
	first          string
	delay          int64
	success        bool
	health, fire   string
	events         string
}

func runStandTrials(t *testing.T, run func(*combatClock, func(standTrial))) {
	t.Helper()
	withRelationPair(t, func(t *testing.T, d *combatClock, guest *conformance.PlayClient) {
		const clock = "standClock"
		d.command("scoreboard objectives add "+clock+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		d.waitForPlayerClock(clock)
		d.waitForEntityTicks([2]int32{0, 0})
		d.command("gamemode survival RelPilot", "commands.gamemode.success.self")
		d.advance(10)
		d.extra = []int32{0x2f, 0x74, server.IDPlayHurtAnimation, server.IDPlayDamageEvent, server.IDPlayEntityAnimation}
		n := 0
		run(d, func(tc standTrial) {
			t.Helper()
			// The second connection receives tracking and keepalive packets too.
			if n%8 == 0 {
				movingBorderReply(t, capturePlayCommand(t, guest, "execute if entity @s[name=RelGuest]"), "commands.execute.conditional.pass_count")
			}
			n++
			tag := fmt.Sprintf("Check%d", n)
			sel := "@e[tag=" + tag + ",limit=1]"
			extra := ""
			if tc.fields != "" {
				extra = "," + tc.fields
			}
			var id int32
			d.observe = func(p conformance.Packet) {
				if p.ID == server.IDPlaySpawnEntity {
					sp, ok := dfDecodeSpawn(p.Data)
					if !ok {
						t.Fatal("bad add")
					}
					if sp.typ == mustEType(t, "armor_stand") {
						if id != 0 || sp.eid <= 0 || sp.x != 5.5 || sp.y != -60 || sp.z != 8.5 {
							t.Fatal("unexpected stand", sp)
						}
						id = sp.eid
					}
				}
			}
			d.command(fmt.Sprintf("summon armor_stand 5 -60 8 {Tags:[%s],NoGravity:1b,UUID:[I;332,31,16,%d]%s}", tag, n, extra), "commands.summon.success")
			d.waitPlayerFrames(clock, 3)
			if id == 0 {
				t.Fatalf("no stand for %+v", tc)
			}
			var events []string
			drops := map[int32][]string{}
			d.observe = func(p conformance.Packet) {
				r := protocol.NewPacketReader(p.Data)
				switch p.ID {
				case server.IDPlaySpawnEntity:
					sp, ok := dfDecodeSpawn(p.Data)
					if !ok {
						t.Fatal("bad drop")
					}
					if sp.typ != mustEType(t, "item") {
						return
					}
					if sp.eid <= 0 || math.Abs(sp.x-5.5) > .25 || math.Abs(sp.z-8.5) > .25 {
						t.Fatalf("drop outside cell %+v", sp)
					}
					cell := "stand"
					y := sp.y + 60
					if y >= 1 {
						cell = "gear"
						y--
					}
					if y < .125 || y > .625 {
						t.Fatalf("drop height %+v", sp)
					}
					if _, ok := drops[sp.eid]; ok {
						t.Fatal("duplicate add", sp.eid)
					}
					drops[sp.eid] = nil
					events = append(events, cell)
				case server.IDPlayEntityEvent:
					eid, a := r.Int()
					status, b := r.Byte()
					if a != nil || b != nil || r.Remaining() != 0 {
						t.Fatalf("event %x", p.Data)
					}
					if eid == id {
						events = append(events, fmt.Sprintf("event%d", status))
					}
				case server.IDPlayEntityMetadata, server.IDPlayDamageEvent, server.IDPlayHurtAnimation, server.IDPlayEntityAnimation:
					eid, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					body := fmt.Sprintf("%x", p.Data[len(p.Data)-r.Remaining():])
					if eid == id {
						if p.ID != server.IDPlayEntityMetadata {
							t.Fatalf("stand %d received %#x %x", id, p.ID, p.Data)
						}
						events = append(events, body)
					} else if _, ok := drops[eid]; ok && p.ID == server.IDPlayEntityMetadata {
						if len(drops[eid]) == 0 {
							events = append(events, body)
						}
						drops[eid] = append(drops[eid], body)
					}
				case server.IDPlayRemoveEntity:
					count, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					for range count {
						eid, err := r.VarInt()
						if err != nil {
							t.Fatal(err)
						}
						if id == eid {
							events = append(events, "remove")
						}
					}
				case 0x74, 0x75:
					// Only the eight-byte sound seed varies.
					if p.ID != 0x75 || len(p.Data) != 30 || fmt.Sprintf("%x", p.Data[:22]) != "52060000002cfffffe20000000443f8000003f800000" {
						t.Fatalf("unexpected sound for %s: %x", tc.source, p.Data)
					}
					events = append(events, "break")
				case 0x2f:
					want := "00004016000000000000c04d57777755555540210000000000003e0000003efccccd3e0000003d4ccccd0000000a010f"
					if strings.Contains(tc.fields, "Small:1b") {
						want = "00004016000000000000c04dabbbbbaaaaab40210000000000003d8000003e7ccccd3d8000003d4ccccd0000000a010f"
					}
					if fmt.Sprintf("%x", p.Data) != want {
						t.Fatalf("particles for %s: %x", tc.source, p.Data)
					}
					events = append(events, "wood")
				}
			}
			amount := 1
			if tc.first != "" {
				relReplies(t, d, "damage "+sel+" 1 minecraft:"+tc.first, "commands.damage.success")
				d.waitPlayerFrames(clock, 3)
				if tc.delay > 0 {
					d.advance(tc.delay)
				}
				amount = 0
			}
			key := "commands.damage.invulnerable"
			if tc.success {
				key = "commands.damage.success"
			}
			relReplies(t, d, fmt.Sprintf("damage %s %d minecraft:%s", sel, amount, tc.source), key)
			d.waitPlayerFrames(clock, 3)
			get := "data get entity " + sel + " "
			if tc.health == "" {
				relReplies(t, d, get+"Health", "argument.entity.notfound.entity")
			} else {
				relData(t, d, get+"Health", tc.health)
				if tc.fire != "" {
					relData(t, d, get+"Fire", tc.fire)
				}
			}
			if !slices.Equal(events, strings.Fields(tc.events)) {
				t.Fatalf("trial %d %+v got %v", n, tc, events)
			}
			for eid, frames := range drops {
				if len(frames) != 2 || frames[0] != frames[1] {
					t.Fatalf("drop %d metadata %v", eid, frames)
				}
			}
			d.observe = nil
			if tc.health != "" {
				d.command("kill "+sel, "commands.kill.success.single")
			}
			if len(drops) > 0 {
				_ = d.capture("kill @e[type=item]")
			}
		})
	})
}

const recoverStand = "stand 080701840a0000ff break wood remove"

func TestArmorStandDamageSourcesParity(t *testing.T) {
	runStandTrials(t, func(d *combatClock, check func(standTrial)) {
		// One fresh stand for every protocol 776 damage type.
		for _, source := range []string{
			"cactus", "cramming", "dragon_breath", "drown", "dry_out",
			"ender_pearl", "fall", "falling_anvil", "falling_block", "falling_stalactite",
			"fly_into_wall", "freeze", "generic", "hot_floor", "in_wall",
			"indirect_magic", "lava", "lightning_bolt", "magic", "mob_attack",
			"mob_attack_no_aggro", "mob_projectile", "outside_border", "sonic_boom", "spit",
			"stalagmite", "starve", "sting", "sulfur_cube_hot", "sweet_berry_bush",
			"thorns", "thrown", "unattributed_fireball", "wither",
		} {
			check(standTrial{source: source, health: "20.0f", fire: "0s"})
		}
		for _, source := range []string{"arrow", "trident", "wind_charge", "fireball", "wither_skull"} {
			check(standTrial{source: source, success: true, events: recoverStand})
		}
		for _, source := range []string{"player_attack", "spear", "mace_smash"} {
			check(standTrial{source: source, success: true, health: "20.0f", fire: "0s", events: "event32"})
		}
		for _, source := range []string{"bad_respawn_point", "fireworks", "explosion", "player_explosion"} {
			check(standTrial{source: source, events: "break remove"})
		}
		for _, source := range []string{"generic_kill", "out_of_world"} {
			check(standTrial{source: source, events: "remove"})
		}
		for _, source := range []string{"campfire", "in_fire"} {
			check(standTrial{source: source, health: "20.0f", fire: "100s"})
		}
		check(standTrial{source: "on_fire", health: "16.0f", fire: "0s", events: "090341800000ff"})
	})
}

func TestArmorStandFireFloorParity(t *testing.T) {
	runStandTrials(t, func(d *combatClock, check func(standTrial)) {
		for _, health := range []string{"0.125f", "0.5f"} {
			check(standTrial{fields: "Fire:20s,Health:" + health, source: "on_fire", health: health, fire: "20s"})
		}
		for _, health := range []string{"0.50001f", "4.5f"} {
			check(standTrial{fields: "Fire:20s,Health:" + health, source: "on_fire", events: "break remove"})
		}
		check(standTrial{fields: "Fire:20s,Health:4.5001f", source: "on_fire", health: "0.50010014f", fire: "20s", events: "09033f000690ff"})
		for _, source := range []string{"campfire", "in_fire"} {
			for _, health := range []string{"0.5f", "0.65f"} {
				check(standTrial{fields: "Fire:20s,Health:" + health, source: source, events: "break remove"})
			}
			check(standTrial{fields: "Fire:20s,Health:0.6501f", source: source, health: "0.5001f", fire: "20s", events: "09033f00068eff"})
		}
	})
}

func TestArmorStandHitWindowParity(t *testing.T) {
	runStandTrials(t, func(d *combatClock, check func(standTrial)) {
		d.command("gamerule minecraft:mob_drops false", "commands.gamerule.set")
		for _, wait := range []int64{0, 1, 4, 5, 6, 7} {
			trial := standTrial{first: "player_attack", delay: wait, source: "player_attack", success: true, events: "event32 " + recoverStand}
			if wait == 4 {
				trial.fields = "Small:1b"
			}
			if wait > 5 {
				trial.events = "event32 event32"
				trial.health = "20.0f"
			}
			check(trial)
		}
		check(standTrial{first: "mace_smash", source: "spear", success: true, events: "event32 " + recoverStand})
		check(standTrial{first: "spear", delay: 2, source: "arrow", success: true, events: "event32 " + recoverStand})
		check(standTrial{first: "player_attack", delay: 1, source: "generic", health: "20.0f", events: "event32"})
	})
}

func TestArmorStandDamageFlagsParity(t *testing.T) {
	runStandTrials(t, func(d *combatClock, check func(standTrial)) {
		for _, flags := range []string{"Marker:1b", "Invisible:1b", "Invulnerable:1b"} {
			for _, source := range []string{"player_attack", "arrow", "explosion", "on_fire"} {
				check(standTrial{fields: flags, source: source, health: "20.0f", fire: "0s"})
			}
			check(standTrial{fields: flags, source: "generic_kill", events: "remove"})
		}
		for _, flags := range []string{"Silent:1b", "Small:1b"} {
			check(standTrial{source: "arrow", fields: flags, success: true, events: recoverStand})
		}
		d.command("summon cow 10 -60 9 {NoAI:1b,Silent:1b,NoGravity:1b}", "commands.summon.success")
		d.command("gamerule minecraft:mob_griefing false", "commands.gamerule.set")
		d.command("gamerule minecraft:mob_drops false", "commands.gamerule.set")
		const cow = "@e[type=cow,limit=1]"
		const items = `CustomName:"Chime",equipment:{mainhand:{id:diamond_sword,count:1,components:{"minecraft:enchantments":{"minecraft:vanishing_curse":1}}},head:{id:iron_helmet,count:1}}`
		for _, source := range []string{"player_attack", "arrow", "explosion", "generic_kill", "on_fire"} {
			check(standTrial{source: source + " by " + cow, fields: items, health: "20.0f", fire: "0s"})
		}
		check(standTrial{source: "arrow by RelPilot from " + cow, fields: items, health: "20.0f"})
		check(standTrial{source: "arrow by " + cow + " from RelPilot", fields: items, success: true, events: "stand 080701840a0100060800054368696d65ff break gear 080701e2070000ff wood remove"})
		check(standTrial{source: "explosion by RelGuest", fields: items, events: "break gear 080701e2070000ff remove"})
		check(standTrial{source: "player_attack by RelGuest", fields: items, success: true, events: "break wood remove"})
		check(standTrial{source: "arrow by RelGuest", fields: "Invulnerable:1b", success: true, events: "break wood remove"})
		check(standTrial{source: "arrow by RelGuest", fields: "Invisible:1b", health: "20.0f"})
		d.command("gamerule minecraft:mob_griefing true", "commands.gamerule.set")
		d.command("gamerule minecraft:block_drops false", "commands.gamerule.set")
		check(standTrial{source: "arrow by " + cow, fields: items, success: true, events: "break wood remove"})
		check(standTrial{source: "explosion", fields: items, events: "break remove"})
		d.command("gamemode adventure RelPilot", "commands.gamemode.success.self")
		for _, source := range []string{"player_attack", "arrow"} {
			check(standTrial{source: source + " by RelPilot", health: "20.0f"})
		}
	})
}
