//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"mc-go/conformance"
)

// Stand flags and the disabled slot mask consume the same number
// at different widths. Check the entire response again after an
// attempted edit of fields belonging to mobs.
func TestArmorStandFlagValuesParity(t *testing.T) {
	var oracle []any
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		read := 0
		for i, tc := range []struct {
			raw  string
			mask int32
		}{
			{"1b", 1}, {"false", 0}, {"true", 1}, {"'true'", 0}, {"'false'", 0}, {"2b", 2}, {"-1s", -1}, {"1L", 1}, {"1d", 1}, {"0.99f", 0}, {"-0.5f", -1}, {"0.0f", 0}, {"256", 256}, {"257", 257}, {"32768", 32768}, {"5.8d", 5}, {"-8.25d", -9}, {"{}", 0}, {"[I;1]", 0}, {"2147483649L", -2147483647},
		} {
			tag := fmt.Sprintf("V%d", i)
			sel := "@e[tag=" + tag + ",limit=1]"
			input := fmt.Sprintf("Small:%[1]s,ShowArms:%[1]s,Marker:%[1]s,NoBasePlate:%[1]s,Invisible:%[1]s,DisabledSlots:%[1]s", tc.raw)
			relReplies(t, d, fmt.Sprintf("summon armor_stand 7 -59 8 {Tags:[%s],UUID:[I;421,0,0,%d],%s}", tag, i, input), "commands.summon.success")
			record := func() any {
				t.Helper()
				args := relReplies(t, d, "data get entity "+sel, "commands.data.entity.query")[0]
				if len(args) != 2 {
					t.Fatalf("bad response for %s", tc.raw)
				}
				return args[1]
			}
			value := record()
			text := mobKBComponentTextBB(value)
			set := byte(tc.mask) != 0
			bit := "0b"
			if set {
				bit = "1b"
			}
			for _, key := range []string{"Small", "ShowArms", "NoBasePlate", "Invisible"} {
				if !strings.Contains(text, key+": "+bit) {
					t.Fatalf("%s %s want %s in %s", tc.raw, key, bit, text)
				}
			}
			if strings.Contains(text, "Marker:") != set || !strings.Contains(text, fmt.Sprintf("DisabledSlots: %d,", tc.mask)) {
				t.Fatalf("bad flags for %s in %s", tc.raw, text)
			}
			if strings.HasSuffix(t.Name(), "/vanilla") {
				oracle = append(oracle, value)
			} else if read >= len(oracle) {
				t.Fatal("missing stand data")
			} else if !reflect.DeepEqual(value, oracle[read]) {
				t.Errorf("%s got %s want %s", tc.raw, text, mobKBComponentTextBB(oracle[read]))
			}
			read++
			relReplies(t, d, "data merge entity "+sel+" {NoAI:1b,LeftHanded:1b,CanPickUpLoot:1b,PersistenceRequired:1b}", "commands.data.entity.modified")
			if after := record(); !reflect.DeepEqual(value, after) {
				t.Errorf("%s edit changed record to %s", tc.raw, mobKBComponentTextBB(after))
			}
		}
		if read != 20 || read != len(oracle) {
			t.Fatalf("got %d records for %d inputs", read, len(oracle))
		}
	})
}
