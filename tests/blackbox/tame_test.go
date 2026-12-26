package blackbox

import (
	"slices"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Observe every roll and the advancement stream from login through the
// announcement. A tame on the first bone and one after failures have
// the same criteria and chat, but different event and slot histories.
func TestTameAnimalParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "3", "command-spam-threshold-seconds": "0"}, map[string]string{
		"ops.json": opsJSONFor("TameW"),
	}, func(s *server.Server) { s.GameMode = server.GameModeCreative; s.ViewDistance = 3 })
	defer targets.cleanup()
	const task = "minecraft:husbandry/tame_an_animal"
	run := func(addr string) *advFlush {
		f := &advFlush{defs: map[string][]byte{}, prog: map[string]map[string]bool{}, removed: map[string]bool{}}
		lane := joinAdvancementShot(t, addr, "TameW", f)
		defer lane.c.Close()
		pw := lane.pw
		sendCommand(t, pw, "gamemode survival @s")
		sendCommand(t, pw, "tp @s 30 -60 28 0 0")
		lane.after(4)
		if lane.pos != [3]float64{30.5, -60, 28.5} || !lane.loaded[[2]int32{1, 1}] {
			t.Fatalf("missing pen at %v", lane.pos)
		}
		sendCommand(t, pw, "fill 29 -60 29 32 -59 32 minecraft:stone")
		sendCommand(t, pw, "fill 30 -60 30 31 -59 30 minecraft:air")
		sendCommand(t, pw, "summon minecraft:wolf 30.5 -60 30.5")
		sendCommand(t, pw, "item replace entity @s weapon.mainhand with minecraft:bone 64")
		var wolf int32
		for _, e := range lane.await(4, "bone", 64) {
			if e.kind == "spawn" && e.etype == mustEType(t, "wolf") && e.sx == 30.5 && e.sy == -60 && e.sz == 30.5 {
				if wolf != 0 {
					t.Fatal("duplicate wolf add")
				}
				wolf = e.eid
			}
		}
		if wolf == 0 {
			t.Fatal("no wolf in the pen")
		}
		if f.prog[task]["tamed_animal"] {
			t.Fatal("criterion already granted")
		}
		before := len(f.chats)
		for i := 1; i <= 64; i++ {
			var ib protocol.Buffer
			ib.VarInt(wolf)
			ib.VarInt(0)
			ib.VarInt(0)
			ib.Bool(false)
			if err := pw.WritePacket(server.IDPlayInteractSB, ib.Bytes()); err != nil {
				t.Fatal(err)
			}
			var status int32
			for _, e := range lane.after(5) {
				if e.kind == "event" && e.eid == wolf && (e.b0 == 6 || e.b0 == 7) {
					if status != 0 {
						t.Fatalf("bone %d sent two statuses", i)
					}
					status = e.b0
				}
			}
			if status == 0 {
				t.Fatalf("no result for bone %d", i)
			}
			if status == 7 {
				lane.after(70)
				if !f.prog[task]["tamed_animal"] {
					t.Fatalf("no advancement on success: %v", f.prog[task])
				}
				if !slices.Contains(f.chats[before:], "chat.type.advancement.task") {
					t.Fatalf("missing tame announcement: %v", f.chats[before:])
				}
				t.Logf("wolf %d tamed on bone %d", wolf, i)
				return f
			}
			if f.prog[task]["tamed_animal"] {
				t.Fatalf("advancement granted on failed roll %d", i)
			}
		}
		t.Fatal("64 unsuccessful taming attempts")
		return nil
	}

	want := run(targets.vanilla)
	got := run(targets.mcgo)
	if diffs := diffAdvFlush(want, got); len(diffs) > 0 {
		t.Fatalf("tame_animal parity: %d diffs\n%v", len(diffs), diffs)
	}
}
