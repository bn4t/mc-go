//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"testing"

	"mc-go/conformance"
)

func TestSaddleComponentJumpParity(t *testing.T) {
	runRidingJumpBB(t, func(p *mobAirProbe) {
		t := p.t
		for i, tc := range []struct {
			kind, fields string
			want         []string
		}{
			{"horse", `slot:"saddle"`, []string{"sound865", "120022ff"}},
			{"horse", `slot:"saddle",allowed_entities:[]`, nil},
			{"horse", `slot:"saddle",allowed_entities:["horse"]`, []string{"sound865", "120022ff"}},
			{"horse", `slot:"saddle",allowed_entities:"donkey"`, nil},
			{"horse", `slot:"saddle",allowed_entities:"#can_equip_saddle"`, []string{"sound865", "120022ff"}},
			{"horse", `slot:"saddle",allowed_entities:"#can_wear_nautilus_armor"`, nil},
			{"horse", `slot:"body"`, nil},
			{"horse", `slot:"mainhand"`, nil},
			{"horse", `slot:"saddle",dispensable:0b,swappable:0b,equip_on_interact:0b`, []string{"sound865", "120022ff"}},
			{"donkey", `slot:"saddle",allowed_entities:"horse"`, nil},
			{"nautilus", `slot:"saddle"`, []string{"sound1085", "140801ff"}},
			{"nautilus", `slot:"saddle",allowed_entities:"zombie_nautilus"`, nil},
			{"zombie_nautilus", `slot:"saddle",allowed_entities:"#can_wear_nautilus_armor"`, []string{"sound1887", "140801ff"}},
			{"camel", `slot:"saddle"`, []string{"sound262", "130801ff"}},
			{"camel", `slot:"saddle",allowed_entities:"horse"`, nil},
			{"camel", `slot:"head"`, nil},
			{"camel_husk", `slot:"saddle",allowed_entities:"#can_equip_saddle"`, []string{"sound251", "130801ff"}},
			{"horse", ``, nil},
		} {
			name, key, value := "stone", "minecraft:equippable", tc.fields
			if value == "" {
				name, key = "saddle", "!minecraft:equippable"
			}
			gear := fmt.Sprintf(`,equipment:{saddle:{id:"minecraft:%s",count:1,components:{"%s":{%s}}}}`, name, key, value)
			withJumpMountBB(p, i, tc.kind, riderAdultBB+gear, func(id int32) {
				// Rejection is meaningful only if the stack and the patch were installed.
				equipment, _ := p.query(id, nil)["equipment"].(map[string]any)
				saddle, _ := equipment["saddle"].(map[string]any)
				components, _ := saddle["components"].(map[string]any)
				if _, ok := components[key]; !ok || saddle["id"] != "minecraft:"+name {
					t.Fatalf("case %d: missing test gear %v", i, equipment)
				}
				var events []string
				observe := func(q conformance.Packet) {
					if event := jumpEventBB(t, id, q); event != "" {
						events = append(events, event)
					}
				}
				sendRidingJumpBB(p, -3, 3, 40)
				waitInventoryFrames(p.entityReachProbe, observe)
				p.query(id, observe)
				if !slices.Equal(events, tc.want) {
					t.Errorf("case %d %s %s: %v, want %v", i, tc.kind, tc.fields, events, tc.want)
				}
			})
		}
	})
}
