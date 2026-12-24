package blackbox

// TestThrowTridentParity charges a trident past the 10-tick floor,
// releases at a NoAI pig, and diffs the advancement flush:
// adventure/throw_trident's shot_trident criterion is
// player_hurt_entity with direct_entity trident + the is_projectile
// damage tag. The parent (adventure/kill_a_mob) is granted first so
// the child is visible — vanilla hides it otherwise.
//
// Geometry: pig stands 9 blocks north of the player; pitch 8 down
// lands the bolt inside the pig's box (0.9 high, inflated 0.3).
// Both players start in Survival and release one fully charged trident.

import (
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestThrowTridentParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{"gamemode": "survival", "view-distance": "3", "command-spam-threshold-seconds": "0"}, map[string]string{
		"ops.json": opsJSONFor("Trident"),
	}, func(s *server.Server) {
		s.GameMode = server.GameModeSurvival
		s.ViewDistance = 3
	})
	defer targets.cleanup()

	run := func(addr string) *advFlush {
		f := &advFlush{defs: map[string][]byte{}, prog: map[string]map[string]bool{}, removed: map[string]bool{}}
		lane := joinAdvancementShot(t, addr, "Trident", f)
		pw := lane.pw
		sendCommand(t, pw, "advancement grant @s only minecraft:adventure/kill_a_mob")
		sendCommand(t, pw, "tp @s 8.5 -60 14.5 180 8")
		lane.after(8)
		if lane.pos != [3]float64{8.5, -60, 14.5} {
			t.Fatalf("throw position %v", lane.pos)
		}
		sendCommand(t, pw, "summon minecraft:pig 8.5 -60 5.5 {NoAI:1b}")
		sendCommand(t, pw, "execute if entity @s[gamemode=survival] run item replace entity @s weapon.mainhand with minecraft:trident")
		var target int32
		for _, event := range lane.await(12, "trident", 1) {
			if event.kind == "spawn" && event.etype == mustEType(t, "pig") && event.sx == 8.5 && event.sy == -60 && event.sz == 5.5 {
				target = event.eid
			}
		}
		if target == 0 {
			t.Fatal("no pig at target")
		}
		sendUseItemAim(t, pw, 0, 1, 180, 8)
		assertHasAck(t, "charge", lane.after(16), 1)
		var ab protocol.Buffer
		ab.VarInt(5)
		ab.Position(0, 0, 0)
		ab.Byte(0)
		ab.VarInt(2)
		if err := pw.WritePacket(server.IDPlayPlayerActionSB, ab.Bytes()); err != nil {
			t.Fatal(err)
		}
		events := lane.after(60)
		checkChargedRelease(t, lane, events, "trident")
		assertHasSlotShrink(t, "throw", events)

		return f
	}

	want := run(targets.vanilla)
	got := run(targets.mcgo)
	if !want.prog["minecraft:adventure/throw_trident"]["shot_trident"] {
		t.Fatalf("vanilla: shot_trident not obtained: %v", want.prog["minecraft:adventure/throw_trident"])
	}
	if diffs := diffAdvFlush(want, got); len(diffs) > 0 {
		t.Fatalf("throw_trident parity: %d diffs\n%s", len(diffs), joinLines(diffs))
	}
}
