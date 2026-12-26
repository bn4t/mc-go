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

// Check an actual attack separately from /damage. Normalize random
// UUIDs, item scatter and sound seeds. Keep the entire directed sweep,
// the menu state number and the two item metadata packets.
type standAttackTrace struct {
	t           *testing.T
	stand, drop int32
	small       bool
	events      []string
}

func (a *standAttackTrace) read(p conformance.Packet) {
	t := a.t
	t.Helper()
	r := protocol.NewPacketReader(p.Data)
	record := func(s string) { a.events = append(a.events, s) }
	switch p.ID {
	case server.IDPlayEntityEvent:
		id, err := r.Int()
		b, e := r.Byte()
		if err != nil || e != nil || r.Remaining() != 0 {
			t.Fatalf("invalid event %x", p.Data)
		}
		if id == a.stand && b == 32 {
			record("wobble")
		} else {
			record(fmt.Sprintf("event%d.%d", id, b))
		}
	case server.IDPlaySpawnEntity:
		sp, ok := dfDecodeSpawn(p.Data)
		if !ok || sp.typ != mustEType(t, "item") || sp.eid <= 0 || a.drop != 0 || math.Abs(sp.x-4.5) > .25 || math.Abs(sp.y+59.625) > .25 || math.Abs(sp.z-8.5) > .25 {
			t.Fatalf("unexpected item add %+v", sp)
		}
		a.drop = sp.eid
		record("drop")
	case server.IDPlayRemoveEntity:
		n, err := r.VarInt()
		id, e := r.VarInt()
		if err != nil || e != nil || n != 1 || id != a.stand || r.Remaining() != 0 {
			t.Fatalf("remove %x", p.Data)
		}
		record("remove")
	case server.IDPlayEntityMetadata, server.IDPlayEntityMotion, server.IDPlayHurtAnimation, server.IDPlayDamageEvent, server.IDPlayEntityAnimation:
		id, err := r.VarInt()
		if err != nil {
			t.Fatal(err)
		}
		if id == a.stand && p.ID == server.IDPlayEntityMotion {
			record(fmt.Sprintf("motion.%x", p.Data[len(p.Data)-r.Remaining():]))
			return
		}
		if id == a.stand {
			t.Fatalf("unexpected stand packet %#x %x", p.ID, p.Data)
		}
		if id == a.drop && p.ID == server.IDPlayEntityMetadata {
			if fmt.Sprintf("%x", p.Data[len(p.Data)-r.Remaining():]) != "080701840a0000ff" {
				t.Fatalf("wrong drop %x", p.Data)
			}
			record("stack")
		}
	case server.IDPlayContainerSlot:
		record(fmt.Sprintf("slot.%x", p.Data))
	case 0x75:
		if len(p.Data) < 8 {
			t.Fatal("short sound")
		}
		s := fmt.Sprintf("%x", p.Data[:len(p.Data)-8])
		if s == "520600000024fffffe20000000443f8000003f800000" {
			record("break")
			return
		}
		id, present := strings.CutSuffix(s, "0a0700000014fffffe20000000443f8000003f800000")
		if !present {
			t.Fatalf("unexpected sound %s", s)
		}
		switch id {
		case "99":
			record("miss")
		case "9a":
			record("strong")
		case "9b":
			record("sweep")
		case "9c":
			record("weak")
		default:
			t.Fatalf("attack sound %s", s)
		}
	case 0x2f:
		s := fmt.Sprintf("%x", p.Data)
		wood := "00004012000000000000c04d57777755555540210000000000003e0000003efccccd3e0000003d4ccccd0000000a010f"
		if a.small {
			wood = "00004012000000000000c04dabbbbbaaaaab40210000000000003d8000003e7ccccd3d8000003d4ccccd0000000a010f"
		}
		if s == wood {
			record("wood")
			return
		}
		record("particles." + s)
	}
}

const standStraightSweep = "particles.00004004000000000000c04d8ccccd000000402300000000000080000000000000003f80000000000000000000004a"

func readyStandAttack(t *testing.T, d *combatClock) {
	d.command("scoreboard objectives add hitClock minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
	d.waitForPlayerClock("hitClock")
	d.waitForEntityTicks([2]int32{0, 0})
	d.extra = []int32{0x2f, server.IDPlayHurtAnimation, server.IDPlayDamageEvent, server.IDPlayEntityAnimation, server.IDPlayContainerSlot, server.IDPlayEntityMotion}
}

func spawnStandTarget(t *testing.T, d *combatClock, n int, fields string) *standAttackTrace {
	t.Helper()
	a := &standAttackTrace{t: t, small: fields == "Small:1b"}
	if fields != "" {
		fields = "," + fields
	}
	d.observe = func(p conformance.Packet) {
		if p.ID != server.IDPlaySpawnEntity {
			return
		}
		if sp, ok := dfDecodeSpawn(p.Data); ok && sp.typ == mustEType(t, "armor_stand") {
			if a.stand != 0 || sp.eid <= 0 || sp.x != 4.5 || sp.y != -60 || sp.z != 8.5 {
				t.Fatalf("stand add %+v", sp)
			}
			a.stand = sp.eid
		}
	}
	d.command(fmt.Sprintf("summon armor_stand 4 -60 8 {Tags:[Target],NoGravity:1b,UUID:[I;332,31,16,%d]%s}", n, fields), "commands.summon.success")
	d.waitPlayerFrames("hitClock", 3)
	if a.stand == 0 {
		t.Fatal("missing target")
	}
	d.observe = a.read
	return a
}

func (a *standAttackTrace) attack(d *combatClock, want string) {
	t := a.t
	t.Helper()
	a.events = nil
	sendChatWirePacket(t, d.peer, server.IDPlayAttackSB, protocol.AppendVarInt(nil, a.stand))
	d.waitPlayerFrames("hitClock", 3)
	if !slices.Equal(a.events, strings.Fields(want)) {
		t.Fatalf("attack on %d got %q want %q", a.stand, a.events, want)
	}
}
func TestArmorStandAttackParity(t *testing.T) {
	withRelationPair(t, func(t *testing.T, d *combatClock, guest *conformance.PlayClient) {
		readyStandAttack(t, d)
		d.command("scoreboard objectives add damage minecraft.custom:minecraft.damage_dealt", "commands.scoreboard.objectives.add.success")
		d.command("scoreboard objectives add used minecraft.used:minecraft.iron_sword", "commands.scoreboard.objectives.add.success")
		d.advance(12)
		const broken = "drop stack break wood remove weak stack"
		const sweep = "sweep " + standStraightSweep
		const sword = "iron_sword"
		oldMode := "creative"
		for i, tc := range []struct {
			mode, fields, item string
			first, second      string
			uses, wear         int
		}{
			{"survival", "", "air", "wobble strong", "", 0, 0},
			{"survival", "", sword, "wobble " + sweep + " slot.0003002401bf0701000301", broken + " slot.0004002401bf0701000302", 2, 2},
			{"survival", "Invisible:1b", sword, "miss", "", 2, 0},
			{"survival", "Invulnerable:1b", sword, "miss", "", 2, 0},
			{"survival", "Marker:1b", sword, "miss", "", 2, 0},
			{"survival", "Small:1b", sword, "wobble " + sweep + " slot.0006002401bf0701000301", broken + " slot.0007002401bf0701000302", 4, 2},
			{"creative", "", sword, "break wood remove " + sweep, "", 5, 0},
			{"creative", "Invulnerable:1b", sword, "break wood remove " + sweep, "", 6, 0},
			{"creative", "Invisible:1b", sword, "miss", "", 6, 0},
			{"adventure", "", sword, "miss", "", 6, 0},
			{"spectator", "", sword, "", "", 6, 0},
		} {
			if i%4 == 0 {
				movingBorderReply(t, capturePlayCommand(t, guest, "execute if entity @s[name=RelGuest]"), "commands.execute.conditional.pass_count")
			}
			if oldMode != tc.mode {
				d.command("gamemode "+tc.mode, "commands.gamemode.success.self")
				oldMode = tc.mode
			}
			d.command("item replace entity @s weapon.mainhand with "+tc.item, "commands.item.entity.set.success.single")
			d.advance(14)
			a := spawnStandTarget(t, d, i, tc.fields)
			a.attack(d, tc.first)
			if tc.second != "" {
				a.attack(d, tc.second)
			}
			d.observe = nil
			const target = "@e[tag=Target,limit=1]"
			if strings.Contains(tc.first+tc.second, "remove") {
				relReplies(t, d, "data get entity "+target+" Health", "argument.entity.notfound.entity")
			} else {
				relData(t, d, "data get entity "+target+" Health", "20.0f")
				d.command("kill "+target, "commands.kill.success.single")
			}
			if tc.item == sword {
				want := "{count:1,id:\"minecraft:iron_sword\"}"
				if tc.wear != 0 {
					want = fmt.Sprintf("{components:{\"minecraft:damage\":%d},count:1,id:\"minecraft:iron_sword\"}", tc.wear)
				}
				relData(t, d, "data get entity @s SelectedItem", want)
			}
			if v := d.playerScore("damage"); v != 0 {
				t.Fatalf("trial %d damage %d", i, v)
			}
			if tc.uses == 0 {
				relReplies(t, d, "scoreboard players get @s used", "commands.scoreboard.players.get.null")
			} else if v := d.playerScore("used"); v != int64(tc.uses) {
				t.Fatalf("trial %d uses %d want %d", i, v, tc.uses)
			}
			if a.drop != 0 {
				d.command("kill @e[type=item]", "commands.kill.success.single")
			}
		}
	})
}

// Include signed zero, quadrant boundaries and fractional look angles.
// The final charged attack uses the last durability point.
func TestArmorStandSweepParity(t *testing.T) {
	withRelationPair(t, func(t *testing.T, d *combatClock, guest *conformance.PlayClient) {
		readyStandAttack(t, d)
		d.command("scoreboard objectives add used minecraft.used:minecraft.iron_sword", "commands.scoreboard.objectives.add.success")
		d.command("scoreboard objectives add snapped minecraft.broken:minecraft.iron_sword", "commands.scoreboard.objectives.add.success")
		d.advance(12)
		d.command("gamemode survival", "commands.gamemode.success.self")
		for i, tc := range []struct{ yaw, particles, slot string }{
			{"0", "00004004000000000000c04d8ccccd000000402300000000000080000000000000003f80000000000000000000004a", "0003002401bf0701000301"},
			{"90", "00003ff8000000000000c04d8ccccd0000004021000000000000bf80000000000000250d313200000000000000004a", "0005002401bf0701000301"},
			{"135", "00003ffcafb0d0000000c04d8ccccd000000401f2bec34000000bf3504f300000000bf3504f300000000000000004a", "0007002401bf0701000301"},
			{"-110.3", "0000400b80d4a8000000c04d8ccccd00000040204e645f0000003f701a9500000000beb19ba100000000000000004a", "0009002401bf0701000301"},
			{"-50", "0000400a20d4b8000000c04d8ccccd00000040224913f80000003f441a97000000003f2489fc00000000000000004a", "000b002401bf0701000301"},
			{"179", "00004003dc11e3800000c04d8ccccd000000401e002858000000bc8fb87200000000bf7ff5ea00000000000000004a", "000d002401bf0701000301"},
			{"-180", "00004004000000000000c04d8ccccd000000401e000000000000a50d313200000000bf80000000000000000000004a", "000f002401bf0701000301"},
			{"270", "0000400c000000000000c04d8ccccd00000040210000000000003f800000000000000000000000000000000000004a", "0011002401bf0701000301"},
			{"-20.25", "00004006c4c628000000c04d8ccccd0000004022e058020000003eb1318a000000003f702c0100000000000000004a", "0013002400"},
		} {
			if i%4 == 0 {
				movingBorderReply(t, capturePlayCommand(t, guest, "execute if entity @s[name=RelGuest]"), "commands.execute.conditional.pass_count")
			}
			d.command("tp @s 2.5 -60 8.5 "+tc.yaw+" 0", "commands.teleport.success.location.single")
			item := "iron_sword"
			if i == 8 {
				item += "[damage=249]"
			}
			d.command("item replace entity @s weapon.mainhand with "+item, "commands.item.entity.set.success.single")
			d.advance(14)
			a := spawnStandTarget(t, d, i, "")
			want := "wobble sweep particles." + tc.particles
			if i == 8 {
				want += fmt.Sprintf(" event%d.47", d.peer.EntityID)
			}
			a.attack(d, want+" slot."+tc.slot)
			d.observe = nil
			relData(t, d, "data get entity @e[tag=Target,limit=1] Health", "20.0f")
			if v := d.playerScore("used"); v != int64(i+1) {
				t.Fatalf("angle %s: %d uses", tc.yaw, v)
			}
			if i == 8 {
				relReplies(t, d, "data get entity @s SelectedItem", "arguments.nbtpath.nothing_found")
				if v := d.playerScore("snapped"); v != 1 {
					t.Fatalf("broken count %d", v)
				}
			}
			d.command("kill @e[tag=Target,limit=1]", "commands.kill.success.single")
		}
	})
}
func TestArmorStandEnchantedAttackParity(t *testing.T) {
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		readyStandAttack(t, d)
		d.command("gamemode survival", "commands.gamemode.success.self")
		d.advance(12)
		for i, tc := range []struct{ effect, fire, motion, tail, exhaustion string }{
			{"fire_aspect:1", "80s", "[0.0d,0.0d,0.0d]", "slot.0003002401bf0702000d010a010301", "0.1f"},
			{"knockback:2", "0s", "[0.0d,0.0d,1.0d]", "motion.f9fffffcfffd slot.0005002401bf0702000d0111020301", "0.2f"},
		} {
			d.command("item replace entity @s weapon.mainhand with iron_sword[enchantments={"+tc.effect+"}]", "commands.item.entity.set.success.single")
			d.waitPlayerFrames("hitClock", 14)
			a := spawnStandTarget(t, d, i, "")
			a.attack(d, "wobble sweep "+standStraightSweep+" "+tc.tail)
			d.observe = nil
			const target = "@e[tag=Target,limit=1]"
			const get = "data get entity " + target + " "
			relData(t, d, get+"Health", "20.0f")
			relData(t, d, get+"Fire", tc.fire)
			relData(t, d, get+"Motion", tc.motion)
			relData(t, d, "data get entity @s foodExhaustionLevel", tc.exhaustion)
			d.command("kill "+target, "commands.kill.success.single")
		}
	})
}
