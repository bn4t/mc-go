package blackbox

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// mobVoiceIds mirrors the mc-go voice table: hurt, death and
// secondary-death sound registry ids per summonable type, all measured
// on vanilla 26.2. {0,0} marks a silent pair (armor stands).
var mobVoiceIds = map[string][3]int32{
	"pig":              {1269, 1270, 0},
	"cow":              {451, 452, 0},
	"chicken":          {357, 358, 0},
	"sheep":            {1440, 1439, 0},
	"zombie":           {1881, 1874, 0},
	"zombie_villager":  {1904, 1903, 0},
	"villager":         {1698, 1697, 0},
	"wandering_trader": {1730, 1726, 0},
	"skeleton":         {1490, 1481, 0},
	"creeper":          {480, 479, 0},
	"spider":           {1580, 1579, 0},
	"sniffer":          {1555, 1556, 0},
	"iron_golem":       {900, 899, 898},
	"horse":            {862, 857, 0},
	"wolf":             {1806, 1804, 0},
	"cat":              {291, 292, 0},
	"ocelot":           {1187, 1189, 0},
	"parrot":           {1213, 1210, 0},
	"armadillo":        {55, 59, 0},
	"cod":              {382, 380, 0},
	"salmon":           {1395, 1393, 0},
	"pufferfish":       {1346, 1344, 0},
	"tropical_fish":    {1640, 1638, 0},
	"pillager":         {1299, 1298, 0},
	"ghast":            {707, 706, 0},
	"piglin":           {1286, 1284, 0},
	"sulfur_cube":      {1964, 1963, 0},
	"allay":            {3, 2, 0},
	"goat":             {738, 736, 0},
	"strider":          {1541, 1540, 0},
	"armor_stand":      {0, 0, 0},
	"husk":             {880, 879, 0},
	"drowned":          {566, 564, 0},
	"stray":            {1607, 1606, 0},
	"wither_skeleton":  {1787, 1786, 0},
	"cave_spider":      {1580, 1579, 0},
	"witch":            {1778, 1776, 0},
	"blaze":            {177, 176, 0},
	"phantom":          {1259, 1257, 0},
	"zombified_piglin": {1898, 1897, 0},
	"turtle":           {1662, 1657, 0},
	"ender_dragon":     {0, 0, 0},
}

// voiceSound is a sound/sound_entity packet decoded far enough to
// compare voices: holder id (minus the +1 inline offset), source,
// position (fixed-point *8) and volume.
type voiceSound struct {
	pkt     string
	id, src int32
	x, y, z int32
	vol     float32
}

func voiceSounds(lines []string) []voiceSound {
	var out []voiceSound
	for _, line := range lines {
		i := strings.IndexByte(line, ':')
		if i < 0 {
			continue
		}
		idHex, payload := line[:i], line[i+1:]
		if idHex != "0x74" && idHex != "0x75" {
			continue
		}
		r := protocol.NewPacketReader([]byte(payload))
		snd, err := r.VarInt()
		if err != nil {
			continue
		}
		srcID, err := r.VarInt()
		if err != nil {
			continue
		}
		ev := voiceSound{pkt: idHex, id: snd - 1, src: srcID}
		if idHex == "0x74" {
			if _, err := r.VarInt(); err != nil {
				continue
			}
		} else {
			var e error
			if ev.x, e = r.Int(); e != nil {
				continue
			}
			if ev.y, e = r.Int(); e != nil {
				continue
			}
			if ev.z, e = r.Int(); e != nil {
				continue
			}
		}
		vol, err := r.Float()
		if err != nil {
			continue
		}
		ev.vol = vol
		out = append(out, ev)
	}
	return out
}

// TestMobHurtDeathSoundParity compares 42 types on a frozen clock.
// A one-point mob_attack plays the type's
// hurt sound, a lethal hit plays the death sound (plus the iron
// golem's secondary damage groan) — both positional packets at the
// entity's feet, and nothing for armor
// stands. Voices are compared as (packet id, sound id, source, x, y,
// z, volume) tuples; pitch is random on both sides and ignored.
// Ambient sounds, splash extras and the witch's random potion drink
// are filtered out — only the type's own voice ids count.
func TestMobHurtDeathSoundParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{"gamemode": "creative", "view-distance": "2", "simulation-distance": "2", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("P")}, func(s *server.Server) {
		s.GameMode = server.GameModeCreative
		s.ViewDistance, s.SimulationDistance = 2, 2
	})
	defer targets.cleanup()

	// Endermen can teleport out of earshot on hurt.
	order := []string{
		"pig", "cow", "chicken", "sheep", "zombie", "zombie_villager",
		"villager", "wandering_trader", "skeleton", "creeper", "spider",
		"sniffer", "iron_golem", "horse", "wolf", "cat", "ocelot",
		"parrot", "armadillo",
		"cod", "salmon", "pufferfish", "tropical_fish", "sulfur_cube",
		"pillager", "ghast", "piglin",
		"allay", "goat", "strider", "armor_stand", "husk", "drowned",
		"stray", "wither_skeleton", "cave_spider", "witch", "blaze",
		"phantom", "zombified_piglin", "turtle", "ender_dragon",
		// Guardians are in the dedicated land/water test below —
		// all their voices split on isInWater.
	}

	voiceSet := map[int32]bool{1793: true, 1792: true} // wolf_armor.damage/crack stay comparable
	for _, v := range mobVoiceIds {
		for _, id := range v {
			if id != 0 {
				voiceSet[id] = true
			}
		}
	}
	filter := func(evs []voiceSound) []voiceSound {
		var out []voiceSound
		for _, ev := range evs {
			if voiceSet[ev.id] {
				out = append(out, ev)
			}
		}
		return out
	}

	run := func(addr string) map[string][]voiceSound {
		ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
		defer cancel()
		c := compactSaveOpen(t, ctx, addr, 776, "P")
		defer c.Close()
		d := &combatClock{t: t, peer: c}
		d.freezeAt(2, 2.5, -60, 8.5, map[[2]int32]bool{{0, 0}: true})
		d.waitForEntityTicks([2]int32{0, 0})
		d.command("time set 18000", "commands.time.set.absolute")
		for _, rule := range []string{"spawn_mobs false", "mob_drops false", "mob_griefing false", "max_entity_cramming 0"} {
			d.command("gamerule minecraft:"+rule, "commands.gamerule.set")
		}
		d.extra = []int32{0x74}
		out := map[string][]voiceSound{}
		for _, tp := range order {
			sel := "@e[type=minecraft:" + tp + ",sort=nearest,limit=1]"
			extra := ""
			if tp == "sulfur_cube" {
				extra = ",Size:0"
			}
			d.command("summon minecraft:"+tp+" 3.5 -60 3.5 {NoAI:1b,PersistenceRequired:1b"+extra+"}", "commands.summon.success")
			d.advance(1)
			d.command("execute if entity "+sel, "commands.execute.conditional.pass_count")
			for _, leg := range []struct{ key, cmd string }{
				{"damage", "damage " + sel + " 1 minecraft:mob_attack"},
				{"kill", "kill " + sel},
			} {
				var sounds []string
				var replies int
				d.observe = func(f conformance.Packet) {
					if f.ID == 0x74 || f.ID == 0x75 {
						sounds = append(sounds, fmt.Sprintf("%#x:%s", f.ID, f.Data))
					}
					if f.ID == server.IDPlaySystemChatCB {
						replies++
					}
				}
				// Voice delivery is synchronous with the command. Drain the
				// reply before advancing past the initial hurt cooldown.
				d.capture(leg.cmd)
				d.observe = nil
				out[tp+":"+leg.key] = filter(voiceSounds(sounds))
				if replies != 1 {
					t.Fatalf("%s %s returned %d chat replies", tp, leg.key, replies)
				}
				if leg.key == "damage" {
					d.advance(12)
				}
			}
		}
		t.Logf("%d voice checks over %d species", len(out), len(order))
		return out
	}
	want := run(targets.vanilla)
	got := run(targets.mcgo)
	for _, tp := range order {
		v := mobVoiceIds[tp]
		for _, leg := range []string{"damage", "kill"} {
			w := want[tp+":"+leg]
			g := got[tp+":"+leg]
			if len(w) != len(g) {
				t.Errorf("%s %s: vanilla sent %v, mc-go sent %v", tp, leg, w, g)
				continue
			}
			for i := range w {
				if w[i] != g[i] {
					t.Errorf("%s %s: event %d vanilla %+v != mc-go %+v", tp, leg, i, w[i], g[i])
				}
			}
			// Anchors: the hurt leg must carry the measured hurt voice
			// first, the kill leg the death voice first.
			if leg == "damage" && (len(w) == 0) != (v[0] == 0) {
				t.Errorf("%s hurt: vanilla silent=%v but table id=%d", tp, len(w) == 0, v[0])
			}
			if leg == "damage" && len(w) > 0 && w[0].id != v[0] {
				t.Errorf("%s hurt: vanilla first voice %d, table has %d", tp, w[0].id, v[0])
			}
			if leg == "kill" && (len(w) == 0) != (v[1] == 0) {
				t.Errorf("%s death: vanilla silent=%v but table id=%d", tp, len(w) == 0, v[1])
			}
			if leg == "kill" && v[2] != 0 && (len(w) != 2 || w[1].id != v[2]) {
				t.Errorf("%s secondary death voice %v want %d", tp, w, v[2])
			}
			if leg == "kill" && len(w) > 0 && w[0].id != v[1] {
				t.Errorf("%s death: vanilla first voice %d, table has %d", tp, w[0].id, v[1])
			}
		}
	}
}

// TestPlayerHurtSoundParity pins the player hurt/death voice: vanilla
// emits a positional sound at the victim's feet on the PLAYERS source
// to every listener EXCEPT the victim — a player's own client plays
// the hurt locally off the damage event. The damage type picks the
// variant (drown/freeze/on_fire/sweet_berry_bush); a lethal hit plays
// entity.player.death.
func TestPlayerHurtSoundParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("P", "Q"),
	}, nil)
	defer targets.cleanup()

	types := []string{
		"mob_attack", "drown", "in_fire", "on_fire", "freeze",
		"sweet_berry_bush", "sting", "fall", "cramming", "magic",
		"explosion", "generic", "fly_into_wall",
	}
	// Only player-voice ids are compared — ambient and secondary noise
	// (e.g. the bee-sting playback) stay out of the diff.
	pvoice := map[int32]bool{1311: true, 1312: true, 1313: true, 1314: true, 1315: true, 1316: true}
	pfilter := func(evs []voiceSound) []voiceSound {
		var out []voiceSound
		for _, ev := range evs {
			if pvoice[ev.id] {
				out = append(out, ev)
			}
		}
		return out
	}

	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 140*time.Second)
			defer cancel()
			owner := compactSaveOpen(t, ctx, host.addr, 776, "P")
			p := &combatClock{t: t, peer: owner}
			p.freeze()
			listener := compactSaveOpen(t, ctx, host.addr, 776, "Q")
			q := &combatClock{t: t, peer: listener, age: p.age}
			q.command("gamemode survival P", "commands.gamemode.success.other")
			q.command("gamemode spectator Q", "commands.gamemode.success.self")
			q.command("tp P 0.5 -60 0.5", "commands.teleport.success.location.single")
			q.command("tp Q 2 -60 2", "commands.teleport.success.location.single")
			q.command("attribute P minecraft:max_health base set 100", "commands.attribute.base_value.set.success")
			q.command("scoreboard objectives add voiceTick minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			p.waitForPlayerClock("voiceTick")
			// Cross the post-login grace period before measuring actual hits.
			p.waitPlayerFrames("voiceTick", 22)
			var heard [2][]voiceSound
			for i, c := range []*combatClock{p, q} {
				c.extra = []int32{0x74}
				c.observe = func(f conformance.Packet) {
					if f.ID == 0x74 || f.ID == 0x75 {
						line := fmt.Sprintf("%#x:%s", f.ID, f.Data)
						heard[i] = append(heard[i], pfilter(voiceSounds([]string{line}))...)
					}
				}
			}
			for _, tp := range append(types, "generic_kill") {
				p.waitPlayerFrames("voiceTick", 12)
				amount := 1
				if tp == "generic_kill" {
					amount = 1000
				}
				p.command(fmt.Sprintf("damage @s %d minecraft:%s", amount, tp), "commands.damage.success")
				q.now()
				p.now()
				id := int32(1312)
				switch tp {
				case "drown":
					id = 1313
				case "in_fire", "on_fire":
					id = 1315
				case "freeze":
					id = 1314
				case "sweet_berry_bush":
					id = 1316
				case "generic_kill":
					id = 1311
				}
				want := voiceSound{"0x75", id, 7, 4, -480, 4, 1}
				if len(heard[0]) != 0 || len(heard[1]) != 1 || heard[1][0] != want {
					t.Fatalf("%s victim %v, observer %v, want silent victim and observer %+v", tp, heard[0], heard[1], want)
				}
				heard = [2][]voiceSound{}
			}
		})
	}
}

// TestGuardianWaterVoiceParity pins the guardian family's
// isInWater-split voices: out of water getHurtSound/getDeathSound
// return the *_land ids, in water the base ids. Voices are compared
// as (packet, sound id, source, pos, volume); pitch is random. Water
// comes from a single source block at the mob's feet; the land mobs
// sit far enough away that the flow can't reach them, and the
// spectator teleports to each mob because vanilla only ships sounds
// within 16*volume blocks of the position.
func TestGuardianWaterVoiceParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("P"),
	}, nil)
	defer targets.cleanup()

	run := func(addr string) [][]voiceSound {
		c, pr, pw := joinPlayBlackbox(t, addr, "P")
		defer c.Close()
		_ = c.SetDeadline(time.Time{})
		_ = pw.WritePacket(server.IDPlayPlayerLoadedSB, nil)
		sink := newChatSink(pr, pw)
		sink.setCaptureLimit(1 << 22)
		time.Sleep(500 * time.Millisecond)
		sendCommand(t, pw, "kill @e[type=!minecraft:player]")
		sendCommand(t, pw, "gamemode spectator P")
		time.Sleep(1200 * time.Millisecond)
		sink.take()
		var out [][]voiceSound
		// Random-cadence voices (ambient calls, guardian flops, water
		// block ambience) can't be pinned — only hurt/death ids count.
		ambient := map[int32]bool{
			703: true, 767: true, 768: true, 769: true, 772: true,
			573: true, 574: true, 575: true, 578: true,
		}
		leg := func(cmds ...string) {
			sink.take()
			for _, c2 := range cmds {
				func() { defer func() { recover() }(); sendCommand(t, pw, c2) }()
			}
			time.Sleep(900 * time.Millisecond)
			var vs []voiceSound
			for _, v := range voiceSounds(sink.take()) {
				if v.src >= 8 || ambient[v.id] {
					continue
				}
				vs = append(vs, v)
			}
			out = append(out, vs)
		}
		leg("tp P -30.5 -60 -30.5", "summon minecraft:guardian -30.5 -60 -30.5 {NoAI:1b}")
		leg("damage @e[type=minecraft:guardian,limit=1] 1 minecraft:generic")
		leg("kill @e[type=minecraft:guardian]")
		leg("tp P 5.5 -60 5.5", "setblock 5 -60 5 minecraft:water",
			"summon minecraft:guardian 5.5 -60 5.5 {NoAI:1b}")
		leg("damage @e[type=minecraft:guardian,limit=1] 1 minecraft:generic")
		leg("kill @e[type=minecraft:guardian]")
		leg("tp P -40.5 -60 -40.5", "summon minecraft:elder_guardian -40.5 -60 -40.5 {NoAI:1b}")
		leg("damage @e[type=minecraft:elder_guardian,limit=1] 1 minecraft:generic")
		leg("kill @e[type=minecraft:elder_guardian]")
		leg("tp P 15.5 -60 15.5", "setblock 15 -60 15 minecraft:water",
			"summon minecraft:elder_guardian 15.5 -60 15.5 {NoAI:1b}")
		leg("damage @e[type=minecraft:elder_guardian,limit=1] 1 minecraft:generic")
		leg("kill @e[type=minecraft:elder_guardian]")
		return out
	}
	want := run(targets.vanilla)
	got := run(targets.mcgo)
	legs := []string{
		"g summon land", "g hurt land", "g death land",
		"g summon water", "g hurt water", "g death water",
		"e summon land", "e hurt land", "e death land",
		"e summon water", "e hurt water", "e death water",
	}
	for i := range want {
		if fmt.Sprintf("%v", want[i]) != fmt.Sprintf("%v", got[i]) {
			t.Errorf("%s: vanilla %v != mc-go %v", legs[i], want[i], got[i])
		}
	}
	// Anchors: land hurt/death = hurt_land/death_land, water = the
	// base ids; land and water differ on both types.
	if fmt.Sprintf("%v", want[1]) != "[{0x75 774 5 -244 -480 -244 1}]" ||
		fmt.Sprintf("%v", want[7]) != "[{0x75 580 5 -324 -480 -324 1}]" {
		t.Fatalf("vanilla anchors drifted: %v %v", want[1], want[7])
	}
}
