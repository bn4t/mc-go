//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// TestNoteBlockRedstoneParity checks power transitions and queued playback
// without issuing any item use or block action on the note.
func TestNoteBlockRedstoneParity(t *testing.T) {
	const actorName, watcherName = "NotePowerActor", "NotePowerWatch"
	targets := requireBlackboxFiles(t,
		map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(actorName, watcherName)},
		func(s *server.Server) {
			s.GameMode = server.GameModeSurvival
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.OpsRequired = true
			s.SetOpLevel(actorName, 4)
			s.SetOpLevel(watcherName, 4)
		})
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			actor := compactSaveOpen(t, ctx, endpoint.addr, 776, actorName)
			watcher := compactSaveOpen(t, ctx, endpoint.addr, 776, watcherName)
			d := movingBorderDriver{t: t, ctx: ctx, client: actor}
			movingBorderReply(t, d.command("fill 4 161 5 11 161 12 minecraft:dirt"), "commands.fill.success")
			placeNoteUsePlayer(t, ctx, actor, [3]float64{7.5, 162, 9.5})
			placeNoteUsePlayer(t, ctx, watcher, [3]float64{8.5, 162, 10.5})
			movingBorderReply(t, d.command("scoreboard objectives add NotePowerTune minecraft.custom:minecraft.tune_noteblock"), "commands.scoreboard.objectives.add.success")
			movingBorderReply(t, d.command("scoreboard players set @s NotePowerTune 0"), "commands.scoreboard.players.set.success.single")

			for i, cover := range []string{"air", "glass"} {
				if !t.Run(cover, func(t *testing.T) {
					d.t = t
					x := 5 + 4*i
					pos := [3]int32{int32(x), 162, 7}
					note := fmt.Sprintf("%d 162 7", x)
					input := fmt.Sprintf("%d 162 7", x+1)
					above := fmt.Sprintf("%d 163 7", x)
					d.command(fmt.Sprintf("fill %d 162 6 %d 163 8 minecraft:air", x-1, x+1))
					movingBorderReply(t, d.command("setblock "+note+" minecraft:note_block[instrument=harp,note=9,powered=false]"), "commands.setblock.success")
					if cover != "air" {
						movingBorderReply(t, d.command("setblock "+above+" minecraft:"+cover), "commands.setblock.success")
					}
					for _, condition := range []string{
						"if block " + note + " minecraft:note_block[instrument=harp,note=9,powered=false]",
						"if block " + input + " minecraft:air",
						"if block " + above + " minecraft:" + cover,
						fmt.Sprintf("if block %d 161 7 minecraft:dirt", x),
						fmt.Sprintf("if block %d 162 7 minecraft:air", x-1),
						fmt.Sprintf("if block %d 162 6 minecraft:air", x),
						fmt.Sprintf("if block %d 162 8 minecraft:air", x),
					} {
						noteUseCondition(t, &d, condition)
					}

					waitNoteUseTicks(&d)
					movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
					age := d.age()
					noteUseFence(t, ctx, watcher, "note-power-ready", nil)
					for _, step := range []struct {
						label, write, source string
						ticks                int64
						powered, plays       bool
					}{
						{"rise", "redstone_block", "redstone_block", 1, true, true},
						{"hold", "", "redstone_block", 4, true, false},
						{"fall", "air", "air", 1, false, false},
						{"rerise", "redstone_block", "redstone_block", 1, true, true},
					} {
						var owner, observer []notePlaybackReceipt
						seeOwner := func(p conformance.Packet) {
							owner = appendNotePlaybackReceipt(t, owner, p, pos)
						}
						seeObserver := func(p conformance.Packet) {
							observer = appendNotePlaybackReceipt(t, observer, p, pos)
						}
						if step.write != "" {
							notePowerCommand(t, ctx, actor, "setblock "+input+" minecraft:"+step.write,
								"commands.setblock.success", "note-power-write", seeOwner)
						}
						if before := readNotePlaybackAge(t, ctx, actor, seeOwner); before != age {
							t.Fatalf("%s world advanced before a step: %d, want %d", step.label, before, age)
						}
						noteUseFence(t, ctx, watcher, "note-power-before-step", seeObserver)
						checkNotePlayback(t, step.label+" owner before step", owner, nil, -1, 0, false)
						checkNotePlayback(t, step.label+" observer before step", observer, nil, -1, 0, false)

						notePowerCommand(t, ctx, actor, fmt.Sprintf("tick step %d", step.ticks),
							"commands.tick.step.success", "note-power-step", seeOwner)
						start := age
						age = waitNotePlaybackAge(t, ctx, actor, start+step.ticks, seeOwner)
						if age != start+step.ticks {
							t.Fatalf("%s world stepped to %d, want %d", step.label, age, start+step.ticks)
						}
						noteUseFence(t, ctx, actor, "note-power-owner-after-step", seeOwner)
						noteUseFence(t, ctx, watcher, "note-power-observer-after-step", seeObserver)

						wantProps := map[string]string{"instrument": "harp", "note": "9", "powered": fmt.Sprint(step.powered)}
						wantState, ok := world.BlockStateOf("note_block", wantProps)
						if !ok {
							t.Fatalf("missing note block state for %v", wantProps)
						}
						wantStates := []world.Block{}
						if step.write != "" {
							wantStates = append(wantStates, wantState)
						}
						soundID, pitch := int32(-1), float32(0)
						if step.plays && cover == "air" {
							soundID, pitch = 1167, 0.8408964
						}
						checkNotePlayback(t, step.label+" owner", owner, wantStates, soundID, pitch, true)
						checkNotePlayback(t, step.label+" observer", observer, wantStates, soundID, pitch, true)

						noteUseCondition(t, &d, "if block "+input+" minecraft:"+step.source)
						noteUseCondition(t, &d, "if block "+above+" minecraft:"+cover)
						noteUseCondition(t, &d, fmt.Sprintf("if block %s minecraft:note_block[instrument=harp,note=9,powered=%t]", note, step.powered))
						score := readEndReturnInteger(t, &d, "scoreboard players get @s NotePowerTune", "commands.scoreboard.players.get.success")
						if score != 0 {
							t.Errorf("redstone phase %s changed tune statistic to %d", step.label, score)
						}
						t.Logf("%s world %d to %d, powered=%t sound=%d on both streams", step.label, start, age, step.powered, soundID)
					}
					d.expectAge(age)
					movingBorderReply(t, d.command("tick unfreeze"), "commands.tick.status.running")
				}) {
					return
				}
			}
		})
	}
}

func notePowerCommand(t *testing.T, ctx context.Context, c *conformance.PlayClient, command, key, marker string, observe func(conformance.Packet)) {
	t.Helper()
	if err := c.Command(command); err != nil {
		t.Fatal(err)
	}
	seen := false
	noteUseFence(t, ctx, c, marker, func(p conformance.Packet) {
		observe(p)
		if p.ID == server.IDPlaySystemChatCB {
			got, _, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
			seen = seen || (ok && got == key)
		}
	})
	if !seen {
		t.Fatalf("missing %s receipt for %q", key, command)
	}
}
