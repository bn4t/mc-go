//go:build blackbox

package blackbox

import (
	"context"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Each client first addresses a target that should be ignored, then
// repeats the attack in range with an ordinary weapon and a valid border.
func TestInvalidAttackTargetWireParity(t *testing.T) {
	names := []string{"BadArrow", "BadSpectral", "BadTrident", "BadSelf"}
	hosts := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(names...)}, nil)
	defer hosts.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", hosts.vanilla}, {"mc-go", hosts.mcgo}} {
		for i, kind := range []string{"arrow", "spectral_arrow", "trident", "self"} {
			t.Run(host.name+"/"+kind, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
				defer cancel()
				c := compactSaveOpen(t, ctx, host.addr, 776, names[i])
				m := &entityReachProbe{movingBorderDriver: &movingBorderDriver{t: t, ctx: ctx, client: c}}
				placeNoteUsePlayer(t, ctx, c, [3]float64{0.5, -60, 0.5})
				if i == 0 {
					movingBorderReply(t, m.command("tick freeze"), "commands.tick.status.frozen")
				}
				attack := func(id int32) {
					t.Helper()
					sendChatWirePacket(t, c, server.IDPlayAttackSB, protocol.AppendVarInt(nil, id))
				}
				id := c.EntityID
				if kind != "self" {
					far := m.spawnAt(kind, 10.5, -60, "[]")
					attack(far)
					m.query(c.EntityID, nil)
					id = m.spawnAt(kind, 3.5, -60, "[]")
				} else {
					movingBorderReply(t, m.command("worldborder center 10.0 0.0"), "commands.worldborder.center.success")
				}
				movingBorderReply(t, m.command("worldborder set 6"), "commands.worldborder.set.immediate")
				attack(id)
				m.query(c.EntityID, nil)
				movingBorderReply(t, m.command("worldborder set 1000"), "commands.worldborder.set.immediate")
				for _, item := range []string{"iron_spear", "iron_sword"} {
					movingBorderReply(t, m.command("item replace entity @s weapon.mainhand with "+item), "commands.item.entity.set.success.single")
					if hands := queryNoteUseHands(t, ctx, c, 501); hands[0] != (noteUseStack{"minecraft:" + item, 1}) {
						t.Fatalf("want %s in main hand, got %v", item, hands)
					}
					attack(id)
					if item == "iron_spear" {
						m.query(c.EntityID, nil)
					}
				}
				p := waitNoteUsePacket(t, ctx, c, "invalid attack disconnect", func(p conformance.Packet) bool {
					return p.ID == server.IDPlayDisconnect
				})
				assertChatDisconnect(t, ctx, c, p, "multiplayer.disconnect.invalid_entity_attacked")
			})
		}
	}
}
