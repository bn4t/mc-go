//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Count only scores between the two sprint messages. A frozen player
// can earn more play time before the command is handled or after the
// report. Neither is a sprint frame.
func TestSprintPlayerFramesParity(t *testing.T) {
	const owner, objective = "SprintFrames", "PlayerFrames"
	runMobAirProbe(t, owner, func(p *mobAirProbe) {
		t, c := p.t, p.client
		movingBorderReply(t, p.command("scoreboard objectives add "+objective+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
		movingBorderReply(t, p.command("scoreboard objectives setdisplay sidebar "+objective), "commands.scoreboard.objectives.display.set")
		var frame int32
		var started, finished int32
		observe := func(q conformance.Packet) {
			switch q.ID {
			case server.IDPlayUpdateScore:
				r := protocol.NewPacketReader(q.Data)
				who, a := r.String()
				obj, b := r.String()
				score, d := r.VarInt()
				if a != nil || b != nil || d != nil {
					t.Fatalf("invalid score %x", q.Data)
				}
				if who == owner && obj == objective {
					if frame != 0 && score != frame+1 {
						t.Fatalf("play_time gap %d to %d", frame, score)
					}
					frame = score
				}
			case server.IDPlaySystemChatCB:
				line := fmt.Sprintf("%#x:%s", q.ID, q.Data)
				if k, _, ok := componentArgs(line); ok && k == "commands.tick.status.sprinting" {
					if started != 0 || frame == 0 {
						t.Fatalf("unexpected start at frame %d, previous %d", frame, started)
					}
					started = frame
				}
				if copperSprintReport(line) {
					if started == 0 || finished != 0 {
						t.Fatalf("unexpected sprint report at frame %d", frame)
					}
					finished = frame
				}
			}
		}
		wait := func(label string, done func() bool) {
			t.Helper()
			waitNoteUsePacket(t, p.ctx, c, label, func(q conformance.Packet) bool { observe(q); return done() })
		}
		wait("admitted player score", func() bool { return frame > 0 })
		for _, n := range []int{1, 2, 10, 35, 100} {
			started, finished = 0, 0
			if err := c.Command(fmt.Sprintf("tick sprint %d", n)); err != nil {
				t.Fatal(err)
			}
			wait("sprint report", func() bool { return finished != 0 })
			p.tick += n + 1
			age := readNotePlaybackAge(t, p.ctx, c, observe)
			if got := age - p.start; got != int64(p.tick) {
				t.Fatalf("sprint %d world age delta %d, want %d", n, got, p.tick)
			}
			t.Logf("sprint %d player %d to %d, cumulative world delta %d", n, started, finished, p.tick)
			if got := int(finished - started); got != n+1 {
				t.Errorf("sprint %d ran %d player frames, want %d", n, got, n+1)
			}
			// Frozen players keep advancing normally after the report, while
			// the world stays exactly at the final sprint age.
			wait("next frozen player frame", func() bool { return frame > finished })
			if got := readNotePlaybackAge(t, p.ctx, c, observe); got != age {
				t.Fatalf("sprint %d did not refreeze at %d, got %d", n, age, got)
			}
		}
	})
}
