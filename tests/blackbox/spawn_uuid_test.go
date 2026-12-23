//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestSpawnEntityUUIDParity(t *testing.T) {
	runEntityReach(t, "EntityUUID", func(p *entityReachProbe) {
		t := p.t
		seen := make(map[[16]byte]int32)
		for i, kind := range []string{"piglin", "piglin", "pig", "pig"} {
			extra := ""
			if i == 3 {
				extra = ",UUID:[I;1,2,3,4]"
			}
			x := float64(i) + 2.5
			if err := p.client.Command(fmt.Sprintf("summon minecraft:%s %g -59 0.5 {NoAI:1b,NoGravity:1b,Silent:1b%s}", kind, x, extra)); err != nil {
				t.Fatal(err)
			}
			var entity dfSpawn
			typ := mustEType(t, kind)
			waitNoteUsePacket(t, p.ctx, p.client, "spawn "+kind, func(pkt conformance.Packet) bool {
				if pkt.ID != server.IDPlaySpawnEntity {
					return false
				}
				var ok bool
				entity, ok = dfDecodeSpawn(pkt.Data)
				return ok && entity.typ == typ && entity.x == x && entity.y == -59 && entity.z == 0.5
			})
			id := entity.uuid
			if extra != "" {
				if id != ([16]byte{3: 1, 7: 2, 11: 3, 15: 4}) {
					t.Fatalf("explicit UUID changed to %x", id)
				}
			} else if id[6]>>4 != 4 || id[8]>>6 != 2 {
				t.Errorf("%s entity %d UUID %x, want RFC variant version 4", kind, entity.eid, id)
			}
			if previous, ok := seen[id]; ok {
				t.Fatalf("entities %d and %d share UUID %x", previous, entity.eid, id)
			}
			seen[id] = entity.eid
			tag := p.query(entity.eid, nil)
			if got, _ := tag["UUID"].([]int32); !slices.Equal(got, coldMotionUUIDNBT(id)) {
				t.Fatalf("query UUID %v differs from spawn %x", got, id)
			}
		}
	})
}
