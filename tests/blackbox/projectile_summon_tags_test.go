//go:build blackbox

package blackbox

import (
	"fmt"
	"mc-go/internal/nbt"
	"testing"
)

func TestSummonedProjectileTagsParity(t *testing.T) {
	runMobAirProbe(t, "NamedShots", func(p *mobAirProbe) {
		t := p.t
		for i, kind := range []string{"fireball", "small_fireball", "dragon_fireball", "wither_skull", "shulker_bullet", "wind_charge", "breeze_wind_charge", "arrow"} {
			label := fmt.Sprintf("shot%d", i)
			p.spawn(label, kind, 4.5+float64(i), -39, "")
			tag := p.query(p.ids[label], nil)
			list, ok := tag["Tags"].(nbt.List)
			if !ok || list.Elem != nbt.TagString || len(list.Items) != 1 || list.Items[0] != label {
				t.Fatalf("%s tag query got %#v", kind, tag["Tags"])
			}
			noteUseCondition(t, p.movingBorderDriver, "if entity @e[type=minecraft:"+kind+",tag="+label+"] unless entity @e[type=minecraft:"+kind+",tag=!"+label+"]")
			t.Logf("%s entity %d tag %s", kind, p.ids[label], label)
		}
	})
}
