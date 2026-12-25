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

func TestMountedEquipmentTrackingParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"view-distance": "3", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("Lead", "Tail", "Watch")}, func(s *server.Server) { s.ViewDistance = 3 })
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			lead := joinBoatViewer(t, ctx, host.addr, "Lead", 8.5)
			movingBorderReply(t, lead.command("tick freeze"), "commands.tick.status.frozen")
			tail := joinBoatViewer(t, ctx, host.addr, "Tail", 8.5)
			watch := joinBoatViewer(t, ctx, host.addr, "Watch", 140.5)
			enableInventoryClock(lead)
			p := &mobAirProbe{entityReachProbe: lead, start: lead.age()}
			if p.start < 60 {
				p.at(60 - int(p.start))
			}
			p.command("fill 7 -61 -4 14 -61 5 stone")
			p.command("clear @s")
			if err := lead.client.Command(`summon horse 10.5 -60 0.5 {Tags:["Swap"],Tame:1b,Silent:1b,NoAI:1b,NoGravity:1b,PersistenceRequired:1b,equipment:{saddle:{id:"minecraft:saddle",count:1},body:{id:"minecraft:iron_horse_armor",count:1}}}`); err != nil {
				t.Fatal(err)
			}
			id := waitEntityAtBB(t, lead.client, "horse", 10.5, -60, .5)
			riders := []*entityReachProbe{lead, tail, watch}
			events := [3][]string{}
			observe := func(i int) func(conformance.Packet) {
				return func(q conformance.Packet) {
					r := protocol.NewPacketReader(q.Data)
					switch q.ID {
					case server.IDPlaySetEquipment, server.IDPlaySpawnEntity:
						eid, _ := r.VarInt()
						if eid != id {
							return
						}
						body, _ := r.Read(r.Remaining())
						event := "spawn"
						if q.ID == server.IDPlaySetEquipment {
							event = fmt.Sprintf("equip%x", body)
						}
						events[i] = append(events[i], event)
					case server.IDPlayContainerSlot:
						if i == 0 {
							events[0] = append(events[0], fmt.Sprintf("menu%x", q.Data))
						}
					}
				}
			}
			check := func(label string, owner, observer []string) {
				t.Helper()
				for i, peer := range riders {
					waitInventoryFrames(peer, observe(i))
					want := [][]string{owner, observer, nil}[i]
					if !slices.Equal(events[i], want) {
						t.Fatalf("%s peer %d packets %v, want %v", label, i, events[i], want)
					}
				}
				events = [3][]string{}
			}
			// The rider has already consumed the spawn while locating the horse.
			full := []string{"equip8601860a00000701e1060000"}
			check("spawn", full, []string{"spawn", full[0]})
			send := func(command string) {
				if err := lead.client.Command(command); err != nil {
					t.Fatal(err)
				}
			}
			send("ride @s mount @e[tag=Swap,limit=1]")
			check("seat", full, full)
			sendRidingJumpBB(p, id, 5, 0)
			check("open", nil, nil)
			sendTradeClick(lead, 1, 1, 0, 0, 2)
			check("remove", []string{"menu0102000000", "menu0103001d01e1060000", "equip0700"}, []string{"equip0700"})
			sendTradeClick(lead, 1, 3, 0, 0, 2)
			check("replace", []string{"menu0104000001e1060000", "menu0105001d00", "equip0701e1060000"}, []string{"equip0701e1060000"})
			closePlacedBookMenu(t, lead.client, 1)
			p.stepWatching(1, observe(0))
			check("step", nil, nil)
			send("ride @s dismount")
			check("dismount", nil, nil)
			packCells{0: {"saddle", 1, 0}, 1: {"iron_horse_armor", 1, 0}}.open(lead, id, 2, 0, false, "onside")
			sendTradeClick(lead, 2, 1, 1, 1, 2)
			check("side", []string{"menu0202000100", "menu0203001e01860a0000"}, nil)
			p.stepWatching(1, observe(0))
			check("step2", []string{"equip0600"}, []string{"equip0600"})
		})
	}
}
