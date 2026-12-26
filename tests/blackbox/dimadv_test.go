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
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer cancel()
		client := compactSaveOpen(t, ctx, addr, 776, "DimHop")
		defer client.Close()
		const objective = "portal_clock"
		const root = "minecraft:nether/root"
		const story = "minecraft:story/enter_the_nether"
		f := &advFlush{defs: map[string][]byte{}, prog: map[string]map[string]bool{}, removed: map[string]bool{}}
		reset := false
		frame, arrival := int32(-1), int32(-1)
		grant, storyGrant := int32(-1), int32(-1)
		dimension := ""
		entrySync := int32(-1)
		awaiting := false
		observe := func(p conformance.Packet) {
			switch p.ID {
			case server.IDPlayUpdateAdvance:
				initial, err := protocol.NewPacketReader(p.Data).Bool()
				if err != nil {
					t.Fatal(err)
				}
				reset = reset || initial
				decodeUpdateAdv(t, p.Data, f)
				if f.prog[root]["entered_nether"] && grant < 0 {
					grant = frame
				}
				if f.prog[story]["entered_nether"] && storyGrant < 0 {
					storyGrant = frame
				}
			case server.IDPlayUpdateScore:
				r := protocol.NewPacketReader(p.Data)
				player, a := r.String()
				name, b := r.String()
				score, c := r.VarInt()
				if a != nil || b != nil || c != nil {
					t.Fatal("short score update")
				}
				if player == "DimHop" && name == objective {
					frame = score
				}
			case server.IDPlaySyncPos:
				if awaiting && entrySync < 0 {
					pose := decodeEndCreditsPose(t, p.Data)
					if pose.pos != [3]float64{4.5, -60, 2.5} || pose.flags != 0 {
						t.Fatalf("entry pose %+v", pose)
					}
					entrySync = frame
				}
			case server.IDPlayRespawn:
				if dimension != "" {
					t.Fatalf("second transfer from %s at %d", dimension, frame)
				}
				destination := decodeRespawnBlackbox(t, "DimHop", p.Data)
				arrival = frame
				dimension = destination.dim
				if dimension != "minecraft:the_nether" || destination.mode != server.GameModeSurvival {
					t.Fatalf("bad survival transfer %+v", destination)
				}
			}
		}
		for _, p := range client.InitialPackets() {
			observe(p)
		}
		c := combatClock{t: t, peer: client, receiptTimeout: time.Minute, observe: observe, extra: []int32{server.IDPlayUpdateAdvance, server.IDPlayUpdateScore, server.IDPlayRespawn, server.IDPlaySyncPos}}
		c.command("gamemode survival @s", "commands.gamemode.success.self")
		c.command("scoreboard objectives add "+objective+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		c.command("scoreboard objectives setdisplay sidebar "+objective, "commands.scoreboard.objectives.display.set")
		c.waitForPlayerClock(objective)
		c.command("setblock 4 -60 2 minecraft:nether_portal", "commands.setblock.success")
		c.command("execute if block 4 -60 2 minecraft:nether_portal", "commands.execute.conditional.pass")
		if !reset || frame < 0 || f.prog[root]["entered_nether"] {
			t.Fatalf("before entry reset=%v frame=%d progress=%v", reset, frame, f.prog[root])
		}
		before := frame
		awaiting = true
		c.command("tp @s 4.5 -60 2.5 0 0", "commands.teleport.success.location.single")
		c.command("execute positioned 4.5 -60 2.5 if entity @s[distance=..0.015625,gamemode=survival]", "commands.execute.conditional.pass_count")
		entry := frame
		if entrySync < before || entrySync > entry || arrival >= 0 || grant >= 0 || storyGrant >= 0 {
			t.Fatalf("entry not established before travel: frames %d..%d..%d, respawn=%d grant=%d", before, entrySync, entry, arrival, grant)
		}
		deadline, stop := context.WithTimeout(ctx, 45*time.Second)
		defer stop()
		last, err := client.WaitPacket(deadline, func(p conformance.Packet) bool {
			observe(p)
			return p.ID == server.IDPlayDisconnect || frame > entry+135 || grant >= 0 && arrival >= 0 && frame >= arrival+4
		})
		t.Logf("portal %s at frame %d, %d frames after the teleport, grant %d", dimension, arrival, arrival-entrySync, grant)
		if err != nil || last.ID == server.IDPlayDisconnect || arrival != entrySync+81 || grant != arrival+1 || storyGrant != grant || frame < arrival+4 || !f.prog[root]["entered_nether"] || !f.prog[story]["entered_nether"] {
			t.Fatalf("portal transfer: frame=%d respawn=%d grant=%d story=%d criteria %v and %v: %v", frame, arrival, grant, storyGrant, f.prog[root], f.prog[story], err)
		}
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
