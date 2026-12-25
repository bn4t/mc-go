//go:build blackbox

package blackbox

import (
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Use the two command receipts as the edges of each run. Frozen player
// ticks can advance play time on either side of that window.
func TestResumePlayerFramesParity(t *testing.T) {
	runMobAirProbe(t, "PacedFrames", func(p *mobAirProbe) {
		t, c := p.t, p.client
		enableInventoryClock(p.entityReachProbe)
		movingBorderReply(t, p.command("scoreboard objectives setdisplay sidebar ShopClock"), "commands.scoreboard.objectives.display.set")
		var frame, first, last int32
		var running bool
		observe := func(q conformance.Packet) {
			r := protocol.NewPacketReader(q.Data)
			switch q.ID {
			case server.IDPlayUpdateScore:
				who, a := r.String()
				obj, b := r.String()
				n, d := r.VarInt()
				if a != nil || b != nil || d != nil {
					t.Fatalf("invalid score %x", q.Data)
				}
				if who == c.Username() && obj == "ShopClock" {
					if frame != 0 && n != frame+1 {
						t.Fatalf("play_time gap %d to %d", frame, n)
					}
					frame = n
				}
			case server.IDPlaySystemChatCB:
				switch chatKey(q.Data) {
				case "commands.tick.status.running":
					if running || first != 0 || frame == 0 {
						t.Fatalf("unexpected unfreeze at %d", frame)
					}
					first, running = frame, true
				case "commands.tick.status.frozen":
					if !running || last != 0 {
						t.Fatalf("unexpected freeze at %d", frame)
					}
					last, running = frame, false
				}
			}
		}
		wait := func(label string, done func() bool) {
			t.Helper()
			waitNoteUsePacket(t, p.ctx, c, label, func(q conformance.Packet) bool { observe(q); return done() })
		}
		wait("initial player score", func() bool { return frame > 0 })
		age := readNotePlaybackAge(t, p.ctx, c, observe)
		for i, pause := range []int32{5, 18, 8, 45, 2} {
			first, last = 0, 0
			start := frame
			wait("frozen player ticks", func() bool { return frame >= start+pause })
			if got := readNotePlaybackAge(t, p.ctx, c, observe); got != age {
				t.Fatalf("frozen age %d, want %d", got, age)
			}
			if err := c.Command("tick unfreeze"); err != nil {
				t.Fatal(err)
			}
			wait("running player ticks", func() bool { return running && frame >= first+32 })
			if err := c.Command("tick freeze"); err != nil {
				t.Fatal(err)
			}
			wait("freeze receipt", func() bool { return last != 0 })
			next := readNotePlaybackAge(t, p.ctx, c, observe)
			t.Logf("run %d pause %d players %d-%d world %d-%d", i, pause, first, last, age, next)
			if got, want := int64(last-first), next-age; got != want {
				t.Errorf("run %d had %d player ticks and %d world ticks", i, got, want)
			}
			p.tick += int(last - first)
			age = next
		}
	})
}
