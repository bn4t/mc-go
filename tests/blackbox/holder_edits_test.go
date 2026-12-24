//go:build blackbox

package blackbox

import (
	"fmt"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// A holder can be restored from either form of a valid key. Invalid
// inputs and deletions leave a live choice in place. A fresh entity
// starts with the registry default even if its tag is malformed.
func TestAnimalHolderEditParity(t *testing.T) {
	runMobAirProbe(t, "EditHolder", func(p *mobAirProbe) {
		t, c := p.t, p.client
		p.command("difficulty normal")
		p.command("gamerule minecraft:spawn_mobs false")
		for i, tc := range []struct {
			kind, key, initial, next string
			index                    int
			selected, reset          string
		}{
			{"cat", "variant", "black", "jellie", 20, "21:4", "21:1"},
			{"cat", "sound_variant", "classic", "royal", 24, "22:1", "22:0"},
			{"cow", "variant", "temperate", "warm", 18, "23:2", "23:1"},
			{"cow", "sound_variant", "classic", "moody", 19, "24:1", "24:0"},
			{"wolf", "variant", "pale", "snowy", 23, "25:5", "25:3"},
			{"wolf", "sound_variant", "classic", "sad", 24, "26:6", "26:2"},
			{"frog", "variant", "temperate", "warm", 18, "27:2", "27:1"},
			{"pig", "variant", "temperate", "cold", 19, "28:0", "28:1"},
			{"pig", "sound_variant", "classic", "big", 20, "29:0", "29:1"},
			{"chicken", "variant", "temperate", "cold", 18, "30:0", "30:1"},
			{"chicken", "sound_variant", "classic", "picky", 19, "31:1", "31:0"},
			{"zombie_nautilus", "variant", "temperate", "warm", 21, "32:1", "32:0"},
		} {
			tag := fmt.Sprintf("holder%d", i)
			target := "@e[tag=" + tag + ",limit=1]"
			p.spawn(tag, tc.kind, 12.5, -60, "NoAI:1b,NoGravity:1b,"+tc.key+`:"other:`+tc.next+`"`)
			id := p.ids[tag]
			var got []string
			watch := func(pkt conformance.Packet) {
				if pkt.ID != server.IDPlayEntityMetadata {
					return
				}
				r := protocol.NewPacketReader(pkt.Data)
				eid, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				if eid == id {
					data, _ := r.Read(r.Remaining())
					if entry, ok := decodeMetaEntries(t, data)[tc.index]; ok {
						got = append(got, metaEntryValue(entry))
					}
				}
			}
			prefix := "data merge entity " + target + " {" + tc.key + ":"
			merge := func(name string) string { return prefix + fmt.Sprintf("%q}", name) }
			for j, change := range []struct{ cmd, want, wire string }{
				{"", tc.initial, ""},
				{merge(tc.next), tc.next, tc.selected},
				{"data remove entity " + target + " " + tc.key, tc.next, ""},
				{merge("minecraft:missing"), tc.next, ""},
				{merge("other:" + tc.initial), tc.next, ""},
				{prefix + "7}", tc.next, ""},
				{merge("minecraft:" + tc.initial), tc.initial, tc.reset},
			} {
				if change.cmd != "" {
					if err := c.Command(change.cmd); err != nil {
						t.Fatal(err)
					}
					noteUseFence(t, p.ctx, c, fmt.Sprintf("hold%dX%d", i, j), watch)
				}
				p.stepWatching(1, watch)
				d := p.query(id, watch)
				if d[tc.key] != "minecraft:"+change.want || strings.Join(got, ",") != change.wire {
					t.Fatalf("%s.%s %q saved %v, field %d %v, want %s and %q", tc.kind, tc.key, change.cmd, d[tc.key], tc.index, got, change.want, change.wire)
				}
				got = nil
			}
			p.command("tp " + target + " 30.5 -60 20.5")
		}
	})
}

// Follow the same UUID through both disk transfers. Check vanilla's
// values on Go before changing them, then check the new values in the
// saved region and on a fresh official server.
func TestAnimalTraitNativeHandoff(t *testing.T) {
	for _, tc := range []struct {
		kind, initial, change string
		before, after         map[string]any
	}{
		{"goat", `IsScreamingGoat:1b,HasLeftHorn:0b`, `IsScreamingGoat:0b,HasLeftHorn:1b,HasRightHorn:0b`,
			map[string]any{"IsScreamingGoat": int8(1), "HasLeftHorn": int8(0), "HasRightHorn": int8(1)},
			map[string]any{"IsScreamingGoat": int8(0), "HasLeftHorn": int8(1), "HasRightHorn": int8(0)}},
		{"wolf", `variant:"minecraft:snowy",sound_variant:"minecraft:sad"`, `variant:"rusty",sound_variant:"angry"`,
			map[string]any{"variant": "minecraft:snowy", "sound_variant": "minecraft:sad"},
			map[string]any{"variant": "minecraft:rusty", "sound_variant": "minecraft:angry"}},
		{"zombie_nautilus", `variant:"minecraft:warm"`, `variant:"minecraft:temperate"`,
			map[string]any{"variant": "minecraft:warm"}, map[string]any{"variant": "minecraft:temperate"}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			h := mobHandoff{name: "TraitHandoff", kind: tc.kind, tag: "cold_traits"}
			want := tc.before
			h.check = func(d map[string]any) {
				for key, v := range want {
					if d[key] != v {
						t.Fatalf("%s %s got %#v, want %#v", tc.kind, key, d[key], v)
					}
				}
			}
			h.create = func(p *entityReachProbe) int32 {
				if err := p.client.Command("summon " + tc.kind + ` 8.5 -60 9.5 {Tags:["cold_traits"],NoAI:1b,NoGravity:1b,Silent:1b,PersistenceRequired:1b,` + tc.initial + "}"); err != nil {
					t.Fatal(err)
				}
				return waitEntityAtBB(t, p.client, tc.kind, 8.5, -60, 9.5)
			}
			h.resume = func(p *entityReachProbe, id int32, phase string) {
				h.check(p.query(id, nil))
				if phase == "Go" {
					p.command("data merge entity @e[tag=cold_traits,limit=1] {" + tc.change + "}")
					want = tc.after
					h.check(p.query(id, nil))
				}
			}
			h.run(t)
		})
	}
}
