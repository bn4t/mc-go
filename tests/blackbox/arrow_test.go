package blackbox

// TestShootArrowParity draws a bow, releases at a summoned zombie, and
// diffs the advancement flush: adventure/shoot_arrow's shot_arrow
// criterion is player_hurt_entity with direct_entity #arrows +
// is_projectile — the arrow-hit path has to satisfy all of it.

import (
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func joinAdvancementShot(t *testing.T, addr, name string, f *advFlush) *throwLane {
	t.Helper()
	return joinObservedThrowLane(t, addr, name, func(p protocol.Packet) {
		switch p.ID {
		case server.IDPlayUpdateAdvance:
			decodeUpdateAdv(t, p.Data, f)
		case server.IDPlaySystemChatCB:
			f.chats = append(f.chats, chatKey(p.Data))
		}
	})
}

func checkChargedRelease(t *testing.T, lane *throwLane, events []eggEvent, kind string) {
	t.Helper()
	count := 0
	for _, ev := range events {
		if ev.kind == "ack" {
			t.Fatalf("%s release received ack %d", kind, ev.b0)
		}
		if ev.kind == "spawn" && ev.etype == mustEType(t, kind) {
			count++
			if ev.data != lane.player {
				t.Fatalf("%s owner %d, want %d", kind, ev.data, lane.player)
			}
		}
	}
	if count != 1 {
		t.Fatalf("%s release spawned %d projectiles", kind, count)
	}
}

func TestShootArrowParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "3", "command-spam-threshold-seconds": "0"}, map[string]string{
		"ops.json": opsJSONFor("Arrow"),
	}, func(s *server.Server) {
		s.GameMode = server.GameModeCreative
		s.ViewDistance = 3
	})
	defer targets.cleanup()

	run := func(addr string) *advFlush {
		f := &advFlush{defs: map[string][]byte{}, prog: map[string]map[string]bool{}, removed: map[string]bool{}}
		lane := joinAdvancementShot(t, addr, "Arrow", f)
		pw := lane.pw
		// A zombie in survival draws aggro (and melee AI would chase);
		// NoAI keeps the geometry fixed for the shot. Creative mode on
		// the player avoids the survival arrow consumption check.
		sendCommand(t, pw, "tp @s 4.5 -60 2.5 0 0")
		lane.after(8)
		if lane.pos != [3]float64{4.5, -60, 2.5} {
			t.Fatalf("shot position %v", lane.pos)
		}
		sendCommand(t, pw, "summon minecraft:zombie 4.5 -60 12.5 {NoAI:1b}")
		sendCommand(t, pw, "item replace entity @s weapon.mainhand with minecraft:bow")
		events := lane.await(12, "bow", 1)
		var target int32
		for _, event := range events {
			if event.kind == "spawn" && event.etype == mustEType(t, "zombie") && event.sx == 4.5 && event.sy == -60 && event.sz == 12.5 {
				target = event.eid
			}
		}
		if target == 0 {
			t.Fatal("no zombie at the target")
		}
		// Keep the bow drawn past full charge using consecutive player frames.
		sendUseItemAim(t, pw, 0, 1, 0, 0)
		assertHasAck(t, "draw", lane.after(28), 1)
		var ab protocol.Buffer
		ab.VarInt(5) // RELEASE_USE_ITEM
		ab.Position(0, 0, 0)
		ab.Byte(0) // face (unused)
		ab.VarInt(2)
		if err := pw.WritePacket(server.IDPlayPlayerActionSB, ab.Bytes()); err != nil {
			t.Fatal(err)
		}
		events = lane.after(60)
		checkChargedRelease(t, lane, events, "arrow")
		return f
	}

	want := run(targets.vanilla)
	got := run(targets.mcgo)
	if !want.prog["minecraft:adventure/shoot_arrow"]["shot_arrow"] {
		t.Fatalf("vanilla: shot_arrow not obtained: %v", want.prog["minecraft:adventure/shoot_arrow"])
	}
	if diffs := diffAdvFlush(want, got); len(diffs) > 0 {
		t.Fatalf("shoot_arrow parity: %d diffs\n%s", len(diffs), joinLines(diffs))
	}
}
