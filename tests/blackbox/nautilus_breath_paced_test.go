//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Begin seven ticks past a renewal boundary. A grant precedes the score
// for the frame that reaches world age 40, 80 or 120 in every mode.
func TestNautilusBreathTimelineParity(t *testing.T) {
	runMobAirProbe(t, "JetClock", func(p *mobAirProbe) {
		t, c := p.t, p.client
		p.command("gamemode creative")
		enableInventoryClock(p.entityReachProbe)
		p.command("fill 5 -61 -4 14 -61 4 stone")
		p.command("tp @s 8.5 -60 0.5 90 0")
		movingBorderReply(t, p.command("scoreboard objectives setdisplay sidebar ShopClock"), "commands.scoreboard.objectives.display.set")
		if step := int((47 - p.start%40) % 40); step > 0 {
			p.at(step)
		}
		p.spawn("diver", "nautilus", 10.5, -60, "NoAI:1b,NoGravity:1b,PersistenceRequired:1b")
		movingBorderReply(t, p.command("ride @s mount @e[tag=diver,limit=1]"), "commands.ride.mount.success")
		waitInventoryFrames(p.entityReachProbe, func(conformance.Packet) {})

		var frame, start, stop int32
		var renew []int32
		observe := func(q conformance.Packet) {
			r := protocol.NewPacketReader(q.Data)
			switch q.ID {
			case server.IDPlayUpdateScore:
				who, a := r.String()
				obj, b := r.String()
				n, d := r.VarInt()
				if a != nil || b != nil || d != nil {
					t.Fatalf("invalid clock %x", q.Data)
				}
				if who == c.Username() && obj == "ShopClock" {
					if frame != 0 && frame+1 != n {
						t.Fatalf("score gap %d-%d", frame, n)
					}
					frame = n
				}
			case server.IDPlayUpdateMobEffect, server.IDPlayRemoveMobEffect:
				id, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				if id != c.EntityID {
					return
				}
				data, _ := r.Read(r.Remaining())
				if q.ID != server.IDPlayUpdateMobEffect || !bytes.Equal(data, []byte{39, 0, 60, 7}) {
					t.Fatalf("unexpected effect at %d, packet %x %x", frame, q.ID, q.Data)
				}
				renew = append(renew, frame-start)
			case server.IDPlaySystemChatCB:
				switch chatKey(q.Data) {
				case "commands.tick.status.sprinting", "commands.tick.step.success", "commands.tick.status.running":
					if start != 0 {
						t.Fatalf("second start at %d", frame)
					}
					start = frame
				case "commands.tick.status.frozen":
					stop = frame
				default:
					if copperSprintReport(fmt.Sprintf("%#x:%s", q.ID, q.Data)) {
						stop = frame
					}
				}
			}
		}
		wait := func(label string, done func() bool) {
			t.Helper()
			waitNoteUsePacket(t, p.ctx, c, label, func(q conformance.Packet) bool { observe(q); return done() })
		}
		wait("clock", func() bool { return frame > 0 })
		for _, mode := range []string{"sprint", "step", "running"} {
			start, stop, renew = 0, 0, nil
			switch mode {
			case "sprint":
				if err := c.Command("tick sprint 119"); err != nil {
					t.Fatal(err)
				}
				wait("sprint report", func() bool { return stop != 0 })
				if stop-start != 120 {
					t.Fatalf("sprint frames %d to %d", start, stop)
				}
				p.tick += 120
			case "step":
				p.stepWatching(120, observe)
				if frame-start < 120 {
					t.Fatalf("step frames %d to %d", start, frame)
				}
			case "running":
				if err := c.Command("tick unfreeze"); err != nil {
					t.Fatal(err)
				}
				wait("running", func() bool { return start > 0 && frame >= start+116 })
				if err := c.Command("tick freeze"); err != nil {
					t.Fatal(err)
				}
				wait("freeze receipt", func() bool { return stop != 0 })
				p.tick += int(stop - start)
			}
			age := readNotePlaybackAge(t, p.ctx, c, observe)
			if start == 0 || age != p.start+int64(p.tick) {
				t.Fatalf("%s start %d, world age %d, expected %d", mode, start, age, p.start+int64(p.tick))
			}
			want := []int32{32, 72, 112}
			if mode == "running" {
				for n := int32(152); n < stop-start; n += 40 {
					want = append(want, n)
				}
			}
			t.Logf("%s at %d renewals %v final age %d", mode, start, renew, age)
			if !slices.Equal(renew, want) {
				t.Errorf("%s renewals at %v, want %v", mode, renew, want)
			}
		}
	})
}
