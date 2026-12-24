//go:build blackbox

package blackbox

import (
	"fmt"
	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"strings"
	"testing"
)

func TestProjectileFlightPacketsParity(t *testing.T) {
	runMobAirProbe(t, "ThrowWire", func(p *mobAirProbe) {
		t := p.t
		kinds := []string{"arrow", "spectral_arrow", "trident", "egg", "snowball", "splash_potion", "experience_bottle", "ender_pearl", "llama_spit"}
		// Each entry holds the ordered packet bodies following the entity ID,
		// captured on protocol 776 after a single world tick.
		want := map[string][5]string{
			"arrow": {
				"65/b17e781312de 36/04000200ff000e0300",
				"65/697d782705e2 36/03f6012eff031a0500",
				"65/297c783af906 36/03eb005eff05240400",
				"65/e97a784eec4a 36/03e2ff91ff072b0300",
				"65/b1797862dfb2 36/03d8fec5ff0a31ff00",
			},
			"spectral_arrow": {
				"65/f9ff7ffef331 36/000000000000000000",
				"65/f9ff7ffee685 36/0000ff33000000f300",
				"65/f9ff7ffed9f9 36/0000fe69000000e800",
				"65/f9ff7ffecd8d 36/0000fd9f000000e000",
				"65/f9ff7ffec141 36/0000fcd9000000da00",
			},
			"trident": {
				"65/4181507a67cd 36/fc00f733fa00701e00",
				"65/898250f45c89 36/fc0af67dfa0f781000",
				"65/c983516c515d 36/fc15f5c9fa1f7e0500",
				"65/098551e24651 36/fc1ef515fa2e83fc00",
				"65/418652583b5d 36/fc28f465fa3c87f400",
			},
			"egg": {
				"38/a4e900",
				"38/b7ed00",
				"38/c5f100",
				"38/d1f400",
				"38/daf600",
			},
			"snowball": {
				"65/b17e78131812 36/03f60181ff030e0200",
				"65/697d7827103a 36/03eb0104ff051a0400",
				"65/297c783b0876 36/03e20087ff07240400",
				"65/e97a784f00c6 36/03d8000dff0a2b0300",
				"65/b1797862f92a 36/03cdff93ff0d310200",
			},
			"splash_potion": {
				"65/b17e781312fe 36/03f60130ff030e0200",
				"65/697d78270622 36/03eb0062ff051a0200",
				"65/297c783af966 36/03e2ff97ff07240100",
				"65/e97a784eecce 36/03d8fecdff0a2bfe00",
				"65/b1797862e052 36/03cdfe05ff0d31fb00",
			},
			"experience_bottle": {
				"65/b17e78130dee 36/03f600dfff030e0100",
				"65/697d7826fc0e 36/03ebffc1ff051a0000",
				"65/297c783aea5a 36/03e2fea6ff0724fe00",
				"65/e97a784ed8d2 36/03d8fd8dff0a2bf900",
				"65/b1797862c77a 36/03cdfc78ff0d31f500",
			},
			"llama_spit": {
				"36/04000200ff000e0300",
				"36/03f60105ff031a0400",
				"36/03eb000dff05240400",
				"36/03e2ff17ff072b0100",
				"36/03d8fe23ff0a31fd00",
			},
		}
		want["ender_pearl"] = want["snowball"]
		names := map[int32]string{}
		for i, name := range kinds {
			extra := "Motion:[.25d,.125d,-.0625d]"
			switch name {
			case "trident":
				extra = "Motion:[-.25d,-.55d,-.375d],Rotation:[144.5f,65.5f]"
			case "egg":
				extra = "Motion:[0d,0d,0d],NoGravity:1b,Rotation:[-160f,-40f]"
			case "spectral_arrow":
				extra = ""
			}
			p.spawn(name, name, -4.5, float64(-54+i*4), extra)
			names[p.ids[name]] = name
		}
		movingBorderReply(t, p.command("scoreboard objectives add FlightTime minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
		movingBorderReply(t, p.command("scoreboard objectives setdisplay sidebar FlightTime"), "commands.scoreboard.objectives.display.set")
		// Frozen players still advance the tracker. Shafts periodically repeat
		// their last rotation with zero position deltas. A stationary egg can
		// combine a scheduled position refresh with its rotation update.
		angles := map[string]string{"arrow": "000000", "spectral_arrow": "000000", "trident": "662e00"}
		var frame int32
		events := map[string][]string{}
		capture := func(q conformance.Packet) {
			r := protocol.NewPacketReader(q.Data)
			switch q.ID {
			case server.IDPlayUpdateScore:
				who, _ := r.String()
				obj, _ := r.String()
				n, _ := r.VarInt()
				if who == p.client.Username() && obj == "FlightTime" {
					if frame != 0 && n != frame+1 {
						t.Fatalf("missed score %d to %d", frame, n)
					}
					frame = n
				}
			case 0x23, 0x35, 0x36, 0x38, 0x53, 0x65, 0x7d:
				id, e := r.VarInt()
				if e != nil {
					t.Fatal(e)
				}
				if name := names[id]; name != "" {
					body := q.Data[len(q.Data)-r.Remaining():]
					events[name] = append(events[name], fmt.Sprintf("%02x/%x", q.ID, body))
				}
			}
		}
		for step := 0; step <= 5; step++ {
			if step > 0 {
				p.stepWatching(1, capture)
			}
			if frame == 0 {
				waitNoteUsePacket(t, p.ctx, p.client, "flight age", func(q conformance.Packet) bool { capture(q); return frame > 0 })
			}
			endpoint := frame + 23
			waitNoteUsePacket(t, p.ctx, p.client, "flight refresh", func(q conformance.Packet) bool { capture(q); return frame >= endpoint })
			for _, k := range kinds {
				p.query(p.ids[k], capture)
			}
			noteUseFence(t, p.ctx, p.client, fmt.Sprintf("flight%d", step), capture)
			for _, kind := range kinds {
				var got []string
				expected := ""
				if step > 0 {
					expected = want[kind][step-1]
				}
				for _, event := range events[kind] {
					if event == "35/00000000000000" {
						continue
					}
					if last, shaft := angles[kind]; shaft {
						// A still spectral arrow's first motion update must retain its
						// position packet even when the six position bytes are all zero.
						if event == "36/000000000000"+last && !(len(got) == 1 && strings.HasPrefix(got[0], "65/")) {
							continue
						}
						if strings.HasPrefix(event, "36/") && len(event) == 21 {
							angles[kind] = event[15:]
						}
					}
					if kind == "egg" && strings.HasPrefix(event, "36/000000000000") {
						event = "38/" + event[15:]
					}
					got = append(got, event)
				}
				if strings.Join(got, " ") != expected {
					t.Errorf("%s step %d got %v, want %q (all %v)", kind, step, got, expected, events[kind])
				}
			}
			clear(events)
		}
	})
}
