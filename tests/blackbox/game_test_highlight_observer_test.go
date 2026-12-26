package blackbox

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestGameTestHighlightObserverParity(t *testing.T) {
	const name = "AimSource"
	const other = "AimPlayer"
	tg := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, func(s *server.Server) { s.OpsRequired = true; s.SetOpLevel(name, 4) })
	defer tg.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			actor := openChatTestPeer(t, target.addr, name)
			viewer := openChatTestPeer(t, target.addr, other)
			for _, cmd := range []string{"tick freeze", "fill -7 69 11 -3 69 11 stone", "fill -7 71 7 -3 71 7 stone",
				`setblock -6 69 4 minecraft:test_instance_block{data:{size:[I;4,4,5],rotation:"none",ignore_entities:0b,status:"cleared",test:"minecraft:always_pass"}}`,
				"tp " + other + " -3.5 70 11.5 180 0", "tp @s -4.5 70 11.5 180 0"} {
				capturePlayCommand(t, actor, cmd, server.IDPlaySyncPos)
			}
			assertPlayControlOutcome(t, actor, "")
			assertPlayControlOutcome(t, viewer, "")
			summoned := capturePlayCommand(t, actor, "summon marker ~ ~ ~ {Tags:[\"aim_marker\"]}")
			if len(summoned) != 1 || chatKey(summoned[0].Data) != "commands.summon.success" {
				t.Fatalf("marker setup: %v", summoned)
			}

			for _, text := range []string{"test pos", "test pos var", "execute as @s run test pos"} {
				var rec []string
				for _, p := range capturePlayCommand(t, viewer, text, 0x28) {
					if p.ID == 0x28 {
						rec = append(rec, fmt.Sprintf("body=%x", p.Data))
					} else {
						rec = append(rec, chatTextBlackbox(t, p.Data))
					}
				}
				if !slices.Equal(rec, []string{"command.unknown.command", text + "command.context.here"}) {
					t.Fatalf("non-operator %q: %q", text, rec)
				}
			}
			i := 0
			// Use a separate receipt on each connection so that a quiet result
			// proves the intended recipient did not get a highlight.
			probe := func(command string, source, asPlayer []string) {
				t.Helper()
				i++
				marker := fmt.Sprintf("aim.barrier.%d.", i)
				if err := actor.Command(command); err != nil {
					t.Fatal(err)
				}
				if err := actor.Command("tellraw @a \"" + marker + "\""); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				for j, peer := range []*conformance.PlayClient{actor, viewer} {
					var got []string
					for {
						p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
							return p.ID == server.IDPlayDisconnect || p.ID == server.IDPlaySystemChatCB || p.ID == 0x28
						})
						if err != nil || p.ID == server.IDPlayDisconnect {
							t.Fatalf("command %q peer %d: %v", command, j, err)
						}
						if p.ID == 0x28 {
							got = append(got, fmt.Sprintf("body=%x", p.Data))
							continue
						}
						msg := chatTextBlackbox(t, p.Data)
						if strings.Contains(msg, marker) {
							break
						}
						if strings.Contains(msg, "commands.test.") || strings.Contains(msg, "command.unknown") || strings.Contains(msg, "permissions.requires") {
							got = append(got, msg)
						}
					}
					want := source
					if j == 1 {
						want = asPlayer
					}
					if !slices.Equal(got, want) {
						t.Fatalf("%q peer %d: %v, want %v", command, j, got, want)
					}
				}
			}
			// The command source receives feedback, but the executing player
			// receives the two packed positions. Preserve order within each stream.
			const own = "commands.test.relative_positioncommands.test.coordinates112"
			const otherPos = "commands.test.relative_positioncommands.test.coordinates212"
			const ownMark = "body=fffffec0000070470000004000002001"
			const otherMark = "body=ffffff00000070470000008000002001"
			const miss = "commands.test.error.no_test_containing_pos-5717"
			probe("test pos", []string{own, ownMark}, nil)
			probe("execute at @s run test pos", []string{own, ownMark}, nil)
			probe("execute as @s run test pos one", []string{own, ownMark}, nil)
			probe("execute as "+other+" run test pos two", []string{otherPos}, []string{otherMark})
			probe("execute at "+other+" run test pos three", []string{own, ownMark}, nil)
			probe("execute as @a run test pos many", []string{own, ownMark, otherPos}, []string{otherMark})
			probe("execute as @a at @s run test pos fork", []string{own, ownMark, otherPos}, []string{otherMark})
			probe("execute if entity @s run test pos", []string{own, ownMark}, nil)
			probe("execute as @a run execute positioned 50 50 50 run test pos", []string{own, ownMark, otherPos}, []string{otherMark})
			probe("execute as @s run test pos after", []string{own, ownMark}, nil)
			probe("execute in the_nether run test pos", []string{miss}, nil)
			probe("execute as @a in the_nether run test pos", nil, nil)
			probe("gamerule minecraft:send_command_feedback false", nil, nil)
			probe("test pos", []string{ownMark}, nil)
			probe("execute as @a run test pos silent", []string{ownMark}, []string{otherMark})
			probe("gamerule minecraft:send_command_feedback true", nil, nil)
			probe("execute as @a run test pos again", []string{own, ownMark, otherPos}, []string{otherMark})
			probe("execute as @a run execute as @a run test pos double", []string{own, ownMark, otherPos, own, ownMark, otherPos}, []string{otherMark, otherMark})
			probe("execute as @a run execute at @s run test pos here", []string{own, ownMark, otherPos}, []string{otherMark})
			probe("execute at @a run test pos multi", []string{own, ownMark, own, ownMark}, nil)
			probe("execute as @e[tag=aim_marker] run test pos entity", nil, nil)
			probe("execute as @a run execute in the_nether run test pos", nil, nil)
			probe("execute as @a run execute as "+other+" run test pos second", []string{otherPos, otherPos}, []string{otherMark, otherMark})
			probe("execute as @a run execute if entity @s run test pos yes", []string{own, ownMark, otherPos}, []string{otherMark})
			probe("execute if entity @a run execute as @a run test pos count", []string{own, ownMark, otherPos}, []string{otherMark})
		})
	}
}
