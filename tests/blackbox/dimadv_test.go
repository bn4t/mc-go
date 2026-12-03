package blackbox

// TestChangedDimensionParity stands the player inside a setblock'd
// nether_portal and waits out the survival 80-tick charge: vanilla's
// changed_dimension trigger lights nether/root's entered_nether and
// story/enter_the_nether on the hop, and the flush diff covers the
// grant plus the nether tree's def fan-out.

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestChangedDimensionParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("DimHop"),
	}, func(s *server.Server) {
		s.GameMode = server.GameModeCreative
	})
	defer targets.cleanup()

	run := func(addr string) *advFlush {
		f := &advFlush{defs: map[string][]byte{}, prog: map[string]map[string]bool{}, removed: map[string]bool{}}
		c, pr, pw := joinPlayBlackbox(t, addr, "DimHop")
		defer c.Close()
		_ = c.SetDeadline(time.Time{})
		advCollect(t, c, pr, pw, 1200*time.Millisecond, f)
		sendCommand(t, pw, "gamemode survival @s")
		sendCommand(t, pw, "setblock 4 -60 2 minecraft:nether_portal")
		sendCommand(t, pw, "tp @s 4 -60 2 0 0")
		// 80-tick survival portal charge + travel + flush.
		advCollect(t, c, pr, pw, 8*time.Second, f)
		return f
	}

	want := run(targets.vanilla)
	got := run(targets.mcgo)
	if !want.prog["minecraft:nether/root"]["entered_nether"] {
		t.Fatalf("vanilla: nether/root entered_nether not obtained: %v", want.prog["minecraft:nether/root"])
	}
	if diffs := diffAdvFlush(want, got); len(diffs) > 0 {
		t.Fatalf("changed_dimension parity: %d diffs\n%s", len(diffs), joinLines(diffs))
	}
}

// TestEnterEndGatewayParity checks the built-in criterion and its
// advancement updates after a verified entry into an End Gateway.
func TestEnterEndGatewayParity(t *testing.T) {
	const name = "Gater"
	const objective = "gate_frames"
	const advancement = "minecraft:end/enter_end_gateway"
	const criterion = "entered_end_gateway"
	targets := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor(name),
	}, func(s *server.Server) {
		s.GameMode = server.GameModeCreative
	})
	defer targets.cleanup()

	run := func(label, addr string) *advFlush {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		client := compactSaveOpen(t, ctx, addr, 776, name)
		defer client.Close()
		f := &advFlush{defs: map[string][]byte{}, prog: map[string]map[string]bool{}, removed: map[string]bool{}}
		reset, frame := false, int32(-1)
		capture := func(p conformance.Packet) {
			switch p.ID {
			case server.IDPlayUpdateAdvance:
				initial, err := protocol.NewPacketReader(p.Data).Bool()
				if err != nil {
					t.Fatalf("%s advancement reset flag: %v", label, err)
				}
				reset = reset || initial
				decodeUpdateAdv(t, p.Data, f)
			case server.IDPlayUpdateScore:
				r := protocol.NewPacketReader(p.Data)
				holder, holderErr := r.String()
				obj, objErr := r.String()
				value, valueErr := r.VarInt()
				if holderErr == nil && objErr == nil && holder == name && obj == objective {
					if valueErr != nil {
						t.Fatalf("%s frame score: %v", label, valueErr)
					}
					frame = value
				}
			}
		}
		for _, p := range client.InitialPackets() {
			capture(p)
		}
		await := func(phase string, match func(conformance.Packet) bool) {
			t.Helper()
			deadline, stop := context.WithTimeout(ctx, 25*time.Second)
			defer stop()
			if _, err := client.WaitPacket(deadline, func(p conformance.Packet) bool {
				capture(p)
				return match(p)
			}); err != nil {
				t.Fatalf("%s %s at player frame %d: %v", label, phase, frame, err)
			}
		}
		send := func(command string) {
			t.Helper()
			if err := client.Command(command); err != nil {
				t.Fatalf("%s %q: %v", label, command, err)
			}
		}
		command := func(text, translation string) {
			t.Helper()
			send(text)
			await(text, func(p conformance.Packet) bool {
				if p.ID != server.IDPlaySystemChatCB {
					return false
				}
				key, _, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
				return ok && key == translation
			})
		}
		predicate := func(condition, marker string) {
			t.Helper()
			send("execute " + condition + " run tellraw @s \"" + marker + "\"")
			await(marker, func(p conformance.Packet) bool { return compactSaveLiteralToken(p, marker) })
		}

		if !reset {
			await("initial advancement reset", func(conformance.Packet) bool { return reset })
		}
		command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
		command("setblock 4 -60 8 minecraft:end_gateway", "commands.setblock.success")
		predicate("if block 4 -60 8 minecraft:end_gateway", "GATEWAY_BLOCK_READY")
		command("tp @s 4.5 -60 2.5", "commands.teleport.success.location.single")
		predicate("positioned 4.5 -60 2.5 if entity @s[distance=..0.015625]", "GATEWAY_APPROACH_READY")
		command("scoreboard objectives add "+objective+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		command("scoreboard objectives setdisplay sidebar "+objective, "commands.scoreboard.objectives.display.set")
		if frame < 0 {
			await("first play-time score", func(conformance.Packet) bool { return frame >= 0 })
		}
		if f.prog[advancement][criterion] {
			t.Fatalf("%s obtained the gateway criterion before entry", label)
		}

		command("tp @s 4.5 -60 8.5", "commands.teleport.success.location.single")
		predicate("positioned 4.5 -60 8.5 if entity @s[distance=..0.015625]", "GATEWAY_ENTRY_READY")
		entryFrame := frame
		await("play-time frames after entry", func(conformance.Packet) bool { return frame >= entryFrame+2 })
		if !f.prog[advancement][criterion] {
			t.Fatalf("%s gateway progress missing through player frame %d after entry frame %d", label, frame, entryFrame)
		}
		predicate("if entity @s[advancements={"+advancement+"=true}]", "GATEWAY_CRITERION_CONFIRMED")
		t.Logf("%s advancement progress received after entry at player frame %d and before the query", label, entryFrame)
		return f
	}

	want := run("Java", targets.vanilla)
	got := run("Go", targets.mcgo)
	if diffs := diffAdvFlush(want, got); len(diffs) > 0 {
		t.Fatalf("enter_block parity: %d diffs\n%s", len(diffs), joinLines(diffs))
	}
}
