//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

func TestEntityTagLimitParity(t *testing.T) {
	var reference []string
	runInitiallyFrozen(t, "TagLimit", func(m *entityReachProbe) {
		t := m.t
		prepareBookMenu(m)
		var rows []string
		var all []string
		for i := 0; i < 1027; i++ {
			all = append(all, fmt.Sprintf("v%04d", i))
		}
		list := func(keys []string) string { return "[" + strings.Join(keys, ",") + "]" }
		const target = "@e[type=pig,limit=1]"
		typ, ok := server.EntityTypeID("pig")
		if !ok {
			t.Fatal("missing pig type")
		}
		if e := m.client.Command("summon pig 4.5 168 4.5 {NoAI:1b,Tags:" + list(all) + "}"); e != nil {
			t.Fatal(e)
		}
		var id int32
		waitNoteUsePacket(t, m.ctx, m.client, "tagged pig", func(p conformance.Packet) bool {
			if p.ID != server.IDPlaySpawnEntity {
				return false
			}
			a, ok := fwDecodeSpawn(fwPkt{id: p.ID, data: p.Data})
			if !ok || a.typ != typ {
				return false
			}
			id = a.eid
			return true
		})
		for _, tc := range []struct{ label, cmd string }{
			{"initial", ""},
			{"add", "tag " + target + " add Last"},
			{"remove", "tag " + target + " remove v0020"},
			{"reuse", "tag " + target + " add Last"},
			{"dedup", "data merge entity " + target + " {Tags:" + list(append([]string{"v0000", "v0000"}, all...)) + "}"},
			{"append", "data modify entity " + target + " Tags append value Bonus"},
		} {
			key := "-"
			if tc.cmd != "" {
				for _, p := range m.command(tc.cmd) {
					if p.ID == server.IDPlaySystemChatCB {
						if k, _, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data)); ok {
							key = k
						}
					}
				}
				if key == "-" {
					t.Fatalf("%s missing reply", tc.label)
				}
			}
			v := m.query(id, nil)
			set, ok := v["Tags"].(nbt.List)
			if !ok || set.Elem != nbt.TagString {
				t.Fatalf("%s invalid tag list", tc.label)
			}
			var keys []string
			for _, q := range set.Items {
				tag, ok := q.(string)
				if !ok {
					t.Fatalf("%s tag has type %T", tc.label, q)
				}
				keys = append(keys, tag)
			}
			slices.Sort(keys)
			// Check the entire saved set as well as the selector and reply probes.
			want := all[:1024]
			switch tc.label {
			case "remove", "reuse":
				want = slices.Concat(all[:20], all[21:1024])
				if tc.label == "reuse" {
					want = append([]string{"Last"}, want...)
				}
			case "dedup":
				want = all[:1022]
			case "append":
				want = append([]string{"Bonus"}, all[:1022]...)
			}
			if !slices.Equal(keys, want) {
				t.Fatalf("%s got %d tags, expected the complete set of %d", tc.label, len(keys), len(want))
			}
			var found []bool
			for _, tag := range []string{"v0000", "v0020", "v1021", "v1022", "v1023", "v1024", "Last", "Bonus"} {
				found = append(found, m.witness("if entity @e[type=pig,tag="+tag+"]"))
			}
			row := fmt.Sprintf("%s %s %d %v %v", tc.label, key, len(keys), found, keys[max(0, len(keys)-4):])
			if reference != nil && row != reference[len(rows)] {
				t.Fatalf("got %s\nwant %s", row, reference[len(rows)])
			}
			rows = append(rows, row)
		}
		checkHiveRows(t, "bounded command tags", rows, "8e7543728be56cebb1585792b128eaed4b622a2dc1484d1faf830ddff7f3ac34")
		reference = rows
	})
}
