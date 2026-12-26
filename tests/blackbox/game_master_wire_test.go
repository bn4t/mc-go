//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Send the actual UTF-8 bytes. Editor string limits count Java UTF-16
// units, so legal input can exceed the generic packet writer's byte cap.
func editorString(b *protocol.Buffer, s string) {
	b.VarInt(int32(len(s)))
	b.Raw([]byte(s))
}

type editorFrame struct {
	name string
	data []byte
	// A negative count requests a decode failure. Positive counts are
	// trailing bytes. A valid body needs a subsequent gameplay receipt.
	extra int
}

func editorFrames(t *testing.T, id int32, name, class string, cases []editorFrame) {
	t.Helper()
	targets := requireBlackbox(t)
	defer targets.cleanup()
	const decoder = "Internal Exception: io.netty.handler.codec.DecoderException: "
	packet := "serverbound/minecraft:" + name
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			for i, x := range cases {
				t.Run(x.name, func(t *testing.T) {
					peer := openChatTestPeer(t, host.addr, fmt.Sprintf("EditWire%d", i))
					sendChatWirePacket(t, peer, id, x.data)
					switch {
					case x.extra < 0:
						assertPlayControlOutcome(t, peer, decoder+"Failed to decode packet '"+packet+"'")
					case x.extra > 0:
						assertPlayControlOutcome(t, peer, fmt.Sprintf("%sjava.io.IOException: Packet play/%s (%s) was larger than I expected, found %d bytes extra whilst reading packet %s", decoder, packet, class, x.extra, packet))
					default:
						editorReceipt(t, peer, nil)
					}
				})
			}
		})
	}
}

// A Client Status request travels on the gameplay queue and needs no
// operator permissions. Chat responses can overtake a silent edit.
func editorReceipt(t *testing.T, c *conformance.PlayClient, watch func(conformance.Packet)) {
	t.Helper()
	sendChatWirePacket(t, c, server.IDPlayClientStatusSB, []byte{1})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	p, err := c.WaitPacket(ctx, func(p conformance.Packet) bool {
		if watch != nil {
			watch(p)
		}
		return p.ID == server.IDPlayDisconnect || p.ID == server.LatestVersion().IDs.PlayAwardStats
	})
	if err != nil || p.ID == server.IDPlayDisconnect {
		t.Fatalf("editor receipt packet %#x %x, %v", p.ID, p.Data, err)
	}
}

func editorBlockTag(m *entityReachProbe, pos [3]int32, watch func(conformance.Packet)) map[string]any {
	m.t.Helper()
	m.tx++
	var b protocol.Buffer
	b.VarInt(m.tx)
	b.Position(pos[0], pos[1], pos[2])
	sendChatWirePacket(m.t, m.client, server.IDPlayBlockEntityTagQuerySB, b.Bytes())
	return m.queryReply(m.tx, watch)
}

type editorActor struct {
	client *conformance.PlayClient
	name   string
	level  int
}

func runEditorPermissions(t *testing.T, run func(*entityReachProbe, []editorActor)) {
	t.Helper()
	levels := []struct {
		name  string
		level int
	}{{"EditAdmin", 4}, {"EditGM", 2}, {"EditLow", 1}, {"EditGuest", 0}}
	var ops []string
	for _, v := range levels {
		if v.level != 0 {
			ops = append(ops, fmt.Sprintf(`{"uuid":"%s","name":"%s","level":%d,"bypassesPlayerLimit":false}`, server.DashUUID(server.OfflineUUID(v.name)), v.name, v.level))
		}
	}
	targets := requireBlackboxFiles(t, map[string]string{"gamemode": "creative", "view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": "[" + strings.Join(ops, ",") + "]"}, func(s *server.Server) {
		s.GameMode = server.GameModeCreative
		s.OpsRequired = true
		for _, v := range levels {
			if v.level > 0 {
				s.SetOpLevel(v.name, v.level)
			}
		}
	})
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			var actors []editorActor
			for _, v := range levels {
				c := compactSaveOpen(t, ctx, host.addr, 776, v.name)
				actors = append(actors, editorActor{c, v.name, v.level})
			}
			c := actors[0].client
			d := &movingBorderDriver{t: t, ctx: ctx, client: c}
			placeNoteUsePlayer(t, ctx, c, [3]float64{0.5, -60, 0.5})
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			age := d.age()
			m := &entityReachProbe{movingBorderDriver: d}
			enableInventoryClock(m)
			for _, actor := range actors {
				noteUseCondition(t, d, "if entity @a[name="+actor.name+",gamemode=creative]")
			}
			run(m, actors)
			d.expectAge(age)
		})
	}
}
