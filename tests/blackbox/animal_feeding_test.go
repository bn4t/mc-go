//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type animalFeeding struct {
	kind, food       string
	age, love        int32
	hand, count      int32
	extra, mode      string
	gain             int32
	accepted, locked bool
	sound            int32
	voices           int
	effect           string
	duration         int32
}

func (a animalFeeding) checkSound(t *testing.T, pkt conformance.Packet, id int32) {
	t.Helper()
	ids := server.LatestVersion().IDs
	r := protocol.NewPacketReader(pkt.Data)
	holder, err := r.VarInt()
	source, srcErr := r.VarInt()
	if err != nil || srcErr != nil || holder != a.sound+1 || source != 6 {
		t.Fatalf("%s expected eating sound %d, source 6, got %x", a.kind, a.sound, pkt.Data)
	}
	minPitch, maxPitch, volume := float32(.8), float32(1.2), float32(1)
	switch a.kind {
	case "goat", "sniffer", "frog":
		soundID, err := r.VarInt()
		if err != nil || pkt.ID != ids.PlaySoundEntity || soundID != id {
			t.Fatalf("%s expected sound at entity %d, got %x", a.kind, id, pkt.Data)
		}
		if a.kind == "frog" {
			volume, minPitch, maxPitch = 2, 1, 1
		}
	default:
		x, e1 := r.Int()
		y, e2 := r.Int()
		z, e3 := r.Int()
		if e1 != nil || e2 != nil || e3 != nil || pkt.ID != ids.PlaySound || x != 84 || y != -480 || z != 4 {
			t.Fatalf("%s expected positional sound at animal, got %x", a.kind, pkt.Data)
		}
		if a.kind == "fox" {
			minPitch, maxPitch = 1, 1
		}
		if a.age < 0 && (a.kind == "pig" || a.kind == "armadillo") {
			minPitch, maxPitch = 1.3, 1.7
		}
	}
	vol, vErr := r.Float()
	pitch, pErr := r.Float()
	_, sErr := r.Long()
	if vErr != nil || pErr != nil || sErr != nil || r.Remaining() != 0 || vol != volume || !(pitch >= minPitch && pitch <= maxPitch) {
		t.Fatalf("%s invalid sound %x volume %g pitch %g", a.kind, pkt.Data, vol, pitch)
	}
}

// Each trial starts with a new animal, a measured stack in the
// selected hand, and a sentinel in the other hand. Both clients
// capture events until an in-order gameplay query has returned.
func checkAnimalFeeding(t *testing.T, p, q *entityReachProbe, i int, a animalFeeding) {
	t.Helper()
	mode := a.mode
	if mode == "" {
		mode = "survival"
	}
	p.command("gamemode " + mode)
	tag := fmt.Sprintf("food%d", i)
	fields := fmt.Sprintf("Age:%d,InLove:%d,ForcedAge:41,AgeLocked:%t", a.age, a.love, a.locked)
	if a.extra != "" {
		fields += "," + a.extra
	}
	cmd := fmt.Sprintf(`summon %s 10.5 -60 .5 {NoAI:1b,NoGravity:1b,Tags:["%s"],%s}`, a.kind, tag, fields)
	if err := p.client.Command(cmd); err != nil {
		t.Fatal(err)
	}
	id := waitEntityAtBB(t, p.client, a.kind, 10.5, -60, .5)
	if a.count == 0 {
		a.count = 1
	}
	hands := [2]noteUseStack{}
	hands[a.hand] = noteUseStack{"minecraft:" + a.food, a.count}
	hands[1-a.hand] = noteUseStack{"minecraft:stone", int32(i%15) + 3}
	p.command("clear @s")
	for index, slot := range []string{"mainhand", "offhand"} {
		p.command(fmt.Sprintf("item replace entity @s weapon.%s with %s %d", slot, hands[index].Item, hands[index].Count))
	}
	if a.accepted && (a.age == 0 || a.kind == "panda") {
		waitHurtTimePlayerFrames(t, p.movingBorderDriver)
	}
	checkHands := func(tx int32) {
		t.Helper()
		if got := queryNoteUseHands(t, p.ctx, p.client, tx); got != hands {
			t.Fatalf("%d %s hands %v want %v", i, a.kind, got, hands)
		}
	}
	checkAnimal := func(d map[string]any, gain, love int32, cause []int32) {
		t.Helper()
		if a.kind == "frog" {
			if d["Age"] != nil || d["ForcedAge"] != nil || d["AgeLocked"] != nil {
				t.Fatal("frog acquired age fields")
			}
		} else if d["Age"] != a.age+gain || d["ForcedAge"] != int32(41)+gain || d["AgeLocked"] != map[bool]int8{true: 1, false: 0}[a.locked] {
			t.Fatalf("%d %s age=%v forced=%v locked=%v want %d %d %t", i, a.kind, d["Age"], d["ForcedAge"], d["AgeLocked"], a.age+gain, 41+gain, a.locked)
		}
		checkAnimalLove(t, d, love, cause)
	}
	checkHands(1000 + int32(i)*2)
	checkAnimal(p.query(id, nil), 0, a.love, nil)
	checkAnimal(q.query(id, nil), 0, a.love, nil)
	ids := server.LatestVersion().IDs
	var events, raw [2][]string
	observe := func(peer int) func(conformance.Packet) {
		return func(pkt conformance.Packet) {
			switch pkt.ID {
			case server.IDPlayEntityEvent:
				r := protocol.NewPacketReader(pkt.Data)
				target, err := r.Int()
				if err != nil {
					t.Fatal(err)
				}
				if target != id {
					return
				}
				code, err := r.Byte()
				if err != nil || r.Remaining() != 0 {
					t.Fatalf("event %x", pkt.Data)
				}
				events[peer] = append(events[peer], fmt.Sprintf("event%d", code))
			case server.IDPlayEntityAnimation:
				r := protocol.NewPacketReader(pkt.Data)
				actor, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				if actor != p.client.EntityID {
					return
				}
				action, err := r.Byte()
				if err != nil || r.Remaining() != 0 {
					t.Fatalf("animation %x", pkt.Data)
				}
				events[peer] = append(events[peer], fmt.Sprintf("swing%d", action))
			case ids.PlaySound, ids.PlaySoundEntity:
				a.checkSound(t, pkt, id)
				events[peer] = append(events[peer], "eat")
			default:
				return
			}
			raw[peer] = append(raw[peer], fmt.Sprintf("%x:%x", pkt.ID, pkt.Data))
		}
	}
	var use protocol.Buffer
	use.VarInt(id)
	use.VarInt(a.hand)
	use.Raw(lpVec3(0, .2, 0))
	use.Bool(false)
	sendChatWirePacket(t, p.client, server.IDPlayInteractSB, use.Bytes())
	noteUseFence(t, p.ctx, p.client, fmt.Sprintf("fed%d", i), observe(0))
	after := p.query(id, observe(0))
	seen := q.query(id, observe(1))
	var want []string
	var cause []int32
	love := a.love
	if a.accepted {
		if mode != "creative" {
			hands[a.hand].Count--
			if hands[a.hand].Count == 0 {
				hands[a.hand] = noteUseStack{}
			}
			if a.kind == "axolotl" {
				hands[a.hand] = noteUseStack{"minecraft:water_bucket", 1}
			}
		}
		if a.age == 0 && a.effect == "" {
			love = 600
			cause = coldMotionUUIDNBT(server.OfflineUUID(p.client.Username()))
			want = append(want, "event18")
		}
		for range a.voices {
			want = append(want, "eat")
		}
		if a.effect == "" && (a.age == 0 || a.kind == "panda") {
			want = append(want, fmt.Sprintf("swing%d", a.hand*3))
		}
	}
	if !slices.Equal(events[0], want) || !slices.Equal(events[1], want) || !slices.Equal(raw[0], raw[1]) {
		t.Fatalf("%d %+v events %v want %v, raw %v", i, a, events, want, raw)
	}
	for _, d := range []map[string]any{after, seen} {
		if d["Passengers"] != nil {
			t.Fatalf("interaction mounted %s: %v", a.kind, d["Passengers"])
		}
		if a.effect != "" {
			effects, ok := d["active_effects"].(nbt.List)
			if !ok || len(effects.Items) != 1 {
				t.Fatalf("%s effects %v", a.food, d["active_effects"])
			}
			effect, ok := effects.Items[0].(map[string]any)
			if !ok || len(effect) != 3 || effect["id"] != "minecraft:"+a.effect || effect["duration"] != a.duration || effect["show_icon"] != int8(1) {
				t.Fatalf("%s effect %v", a.food, effect)
			}
		} else if d["active_effects"] != nil {
			t.Fatalf("unexpected effect for %s %v", a.food, d["active_effects"])
		}
	}
	checkAnimal(after, a.gain, love, cause)
	checkAnimal(seen, a.gain, love, cause)
	checkHands(1001 + int32(i)*2)
	p.command("tp @e[tag=" + tag + ",limit=1] 30.5 -60 20.5")
}

func runAnimalFeeding(t *testing.T, cases []animalFeeding) {
	t.Helper()
	runAnimalViewers(t, func(t *testing.T, p, q *entityReachProbe) {
		for i, a := range cases {
			checkAnimalFeeding(t, p, q, i, a)
		}
	})
}

func runAnimalViewers(t *testing.T, run func(*testing.T, *entityReachProbe, *entityReachProbe)) {
	t.Helper()
	const actor = "FeedOne"
	const watcher = "FeedTwo"
	targets := requireBlackboxFiles(t, map[string]string{"command-spam-threshold-seconds": "0", "view-distance": "3"}, map[string]string{"ops.json": opsJSONFor(actor, watcher)}, func(s *server.Server) { s.ViewDistance = 3 })
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
			defer cancel()
			p := joinBoatViewer(t, ctx, host.addr, actor, 8.5)
			q := joinBoatViewer(t, ctx, host.addr, watcher, 5.5)
			movingBorderReply(t, p.command("tick freeze"), "commands.tick.status.frozen")
			p.command("difficulty normal")
			p.command("gamerule minecraft:spawn_mobs false")
			movingBorderReply(t, p.command("scoreboard objectives add HurtClock minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
			start := p.age()
			run(t, p, q)
			p.expectAge(start)
		})
	}
}

func TestAnimalFeedingParity(t *testing.T) {
	var trials []animalFeeding
	for i, tc := range []struct {
		kind, food  string
		adult, baby int32
		voices      int
	}{
		{"goat", "wheat", 737, 737, 1},
		{"cow", "wheat", 0, 0, 0},
		{"sheep", "wheat", 0, 0, 0},
		{"mooshroom", "wheat", 0, 0, 0},
		{"chicken", "pitcher_pod", 0, 0, 0},
		{"rabbit", "carrot", 0, 0, 0},
		{"pig", "carrot", 1271, 1265, 1},
		{"fox", "sweet_berries", 652, 652, 1},
		{"turtle", "seagrass", 0, 0, 0},
		{"strider", "warped_fungus", 1544, 1544, 1},
		{"hoglin", "crimson_fungus", 0, 0, 0},
		{"armadillo", "spider_eye", 54, 54, 1},
		{"axolotl", "tropical_fish_bucket", 0, 0, 0},
		{"bee", "dandelion", 0, 0, 0},
		{"panda", "bamboo", 0, 0, 0},
		{"frog", "slime_ball", 682, 682, 1},
		{"sniffer", "torchflower_seeds", 1553, 1553, 2},
		{"ocelot", "cod", 0, 0, 0},
		{"wolf", "beef", 0, 0, 0},
	} {
		trial := animalFeeding{kind: tc.kind, food: tc.food, hand: int32(i % 2), accepted: true, sound: tc.adult, voices: tc.voices}
		trials = append(trials, trial)
		if tc.kind != "frog" {
			trial.age, trial.gain, trial.hand, trial.sound = -1301, 120, 1-trial.hand, tc.baby
			trials = append(trials, trial)
		}
	}
	trials = append(trials, animalFeeding{kind: "happy_ghast", food: "snowball", age: -1301, gain: 120, accepted: true})
	runAnimalFeeding(t, trials)
}

func TestAnimalFeedingLimitsParity(t *testing.T) {
	runAnimalFeeding(t, []animalFeeding{
		{kind: "goat", food: "wheat", count: 2, hand: 1, extra: "IsScreamingGoat:1b,Silent:1b", accepted: true, sound: 746, voices: 2},
		{kind: "goat", food: "wheat", count: 2, extra: "IsScreamingGoat:1b", mode: "adventure", accepted: true, sound: 746, voices: 2},
		{kind: "goat", food: "wheat", hand: 1, locked: true, accepted: true, sound: 737, voices: 1},
		{kind: "goat", food: "wheat", mode: "creative", accepted: true, sound: 737, voices: 2},
		{kind: "goat", food: "wheat", count: 2, age: -24000, gain: 2400, accepted: true, sound: 737, voices: 2},
		{kind: "goat", food: "wheat", count: 2, hand: 1, age: -199, accepted: true, sound: 737, voices: 2},
		{kind: "goat", food: "wheat", count: 2, age: -200, gain: 20, accepted: true, sound: 737, voices: 2},
		{kind: "goat", food: "wheat", age: -201, gain: 20, accepted: true, sound: 737, voices: 1},
		{kind: "goat", food: "wheat", age: -9930, gain: 980, extra: "IsScreamingGoat:1b", mode: "creative", accepted: true, sound: 746, voices: 2},
		{kind: "goat", food: "wheat", age: -1, accepted: true, sound: 737, voices: 1},
		{kind: "goat", food: "wheat", age: -600, locked: true},
		{kind: "goat", food: "wheat", age: 50, hand: 1},
		{kind: "goat", food: "wheat", love: 1},
		{kind: "goat", food: "carrot"},
		{kind: "goat", food: "bucket", age: -200},
		{kind: "cow", food: "wheat", age: -1200, locked: true},
		{kind: "cow", food: "wheat", age: 2},
		{kind: "cow", food: "wheat", love: 9, hand: 1},
		{kind: "cow", food: "wheat", love: -5, hand: 1, accepted: true},
		{kind: "pig", food: "beetroot", extra: `sound_variant:"big"`, accepted: true, sound: 1279, voices: 1},
		{kind: "pig", food: "potato", extra: `sound_variant:"mini"`, accepted: true, sound: 1275, voices: 1},
		{kind: "pig", food: "carrot", extra: `sound_variant:"mini"`, age: -1400, gain: 140, accepted: true, sound: 1265, voices: 1},
		{kind: "polar_bear", food: "cod"},
		{kind: "polar_bear", food: "cod", age: -24000},
		{kind: "happy_ghast", food: "snowball"},
		{kind: "bee", food: "open_eyeblossom", count: 2, accepted: true, effect: "poison", duration: 25},
		{kind: "bee", food: "wither_rose", count: 2, age: -24000, accepted: true, effect: "wither", duration: 40},
		{kind: "bee", food: "wither_rose", hand: 1, mode: "creative", age: -500, locked: true, accepted: true, effect: "wither", duration: 40},
		{kind: "bee", food: "blue_orchid", hand: 1, age: -24000, gain: 2400, accepted: true},
		{kind: "turtle", food: "seagrass", extra: "has_egg:1b"},
		{kind: "pig", food: "carrot", extra: "Silent:1b", accepted: true},
		{kind: "fox", food: "glow_berries", age: -1301, gain: 120, extra: "Silent:1b", accepted: true},
		{kind: "sniffer", food: "torchflower_seeds", extra: "Silent:1b", count: 2, accepted: true, sound: 1553, voices: 2},
		{kind: "frog", food: "slime_ball", hand: 1, extra: "Silent:1b", count: 2, accepted: true, sound: 682, voices: 1},
		{kind: "axolotl", food: "tropical_fish_bucket", hand: 1, mode: "creative", age: -200, accepted: true, gain: 20},
	})
}
