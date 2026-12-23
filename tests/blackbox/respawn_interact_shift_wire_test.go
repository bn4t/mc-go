//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func sendShiftInteraction(t *testing.T, peer *conformance.PlayClient, target int32, secondary byte) {
	t.Helper()
	var b protocol.Buffer
	b.VarInt(target)
	b.VarInt(0)
	b.Byte(0)
	b.Byte(secondary)
	sendChatWirePacket(t, peer, server.IDPlayInteractSB, b.Bytes())
}

// Try the same secondary action and minecart interaction on both sides
// of Player Loaded. The original body knew the cart's ID before death.
func TestRespawnInteractShiftWireParity(t *testing.T) {
	withRespawnTarget(t, "ShiftReturn", "ShiftSetup", "minecart", func(a *entityReachProbe, p *respawnGraceProbe, cart, before int32) {
		t, ctx, c := p.t, p.ctx, p.c
		var events []string
		observe := func(packet conformance.Packet) {
			p.observe(packet)
			r := protocol.NewPacketReader(packet.Data)
			switch packet.ID {
			case server.IDPlayEntityMetadata:
				id, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				if id == c.EntityID {
					events = append(events, fmt.Sprintf("%x", packet.Data[len(packet.Data)-r.Remaining():]))
				}
			case server.IDPlaySyncPos:
				events = append(events, "sync")
			case server.LatestVersion().IDs.PlaySetPassengers:
				if seats, ok := teleportPassengerList(t, packet, cart); ok {
					if !slices.Equal(seats, []int32{c.EntityID}) {
						t.Fatalf("unexpected seats %v", seats)
					}
					events = append(events, "mount")
				}
			}
		}
		settle := func() {
			a.query(c.EntityID, observe)
			end := p.frame + 4
			waitNoteUsePacket(t, ctx, c, "replacement frames", func(packet conformance.Packet) bool { observe(packet); return p.frame >= end })
			if !p.resident || p.frame-before >= 60 || p.frame < before {
				t.Fatalf("column %t frames %d to %d", p.resident, before, p.frame)
			}
		}
		settle()
		interact := func(label string, flag byte, want ...string) {
			t.Helper()
			events = nil
			sendShiftInteraction(t, c, cart, flag)
			settle()
			t.Logf("%s after %d frames %v", label, p.frame-before, events)
			if !slices.Equal(events, want) {
				t.Errorf("%s %v want %v", label, events, want)
			}
		}
		interact("early secondary", 1)
		interact("early primary", 0)
		sendChatWirePacket(t, c, server.IDPlayPlayerLoadedSB, nil)
		sendChatWirePacket(t, c, server.IDPlayMoveStatusSB, []byte{1})
		settle()
		interact("secondary", 1, "000002ff", "061405ff")
		interact("primary", 0, "sync", "mount", "000000061400ff")
	})
}

// Keep the original target ID across a real death and watch the replacement
// body on the actor's play_time clock, with the world clock stopped.
func withRespawnTarget(t *testing.T, name, watcher, kind string, run func(*entityReachProbe, *respawnGraceProbe, int32, int32)) {
	t.Helper()
	withRespawnPeers(t, name, watcher, func(a, w *entityReachProbe, p *respawnGraceProbe) {
		id := oldBodyTarget(w, p, kind)
		before := p.respawn(kind, [3]float64{8.5, -59.9, 3.5})
		run(a, p, id, before)
	})
}

func oldBodyTarget(w *entityReachProbe, p *respawnGraceProbe, kind string) int32 {
	id := w.spawnAt(kind, 8.5, -60, `["RespawnTarget"]`)
	p.wait("original "+kind, func(packet conformance.Packet) bool {
		if packet.ID != server.IDPlaySpawnEntity {
			return false
		}
		spawn, err := protocol.NewPacketReader(packet.Data).VarInt()
		return err == nil && spawn == id
	})
	return id
}

func withRespawnPeers(t *testing.T, name, watcher string, run func(*entityReachProbe, *entityReachProbe, *respawnGraceProbe)) {
	t.Helper()
	hosts := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(name, watcher)}, nil)
	defer hosts.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", hosts.vanilla}, {"mc-go", hosts.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			w := joinBoatViewer(t, ctx, host.addr, watcher, 4.5)
			c := openRespawnInputPeer(t, host.addr, name)
			a := &entityReachProbe{movingBorderDriver: &movingBorderDriver{t: t, ctx: ctx, client: c}}
			placeNoteUsePlayer(t, ctx, c, [3]float64{8.5, -60, 3.5})
			movingBorderReply(t, w.command("spawnpoint "+name+" 8 -60 3 170 0"), "commands.spawnpoint.success.single")
			movingBorderReply(t, w.command("tick freeze"), "commands.tick.status.frozen")
			age := w.age()
			w.command("scoreboard objectives add " + frozenGateObjective + " minecraft.custom:minecraft.play_time")
			w.command("scoreboard objectives setdisplay sidebar " + frozenGateObjective)
			p := respawnGraceProbe{t: t, ctx: ctx, c: c}
			p.wait("live old body", func(conformance.Packet) bool { return p.frame >= 3 })
			run(a, w, &p)
			w.expectAge(age)
		})
	}
}
