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

// A compound, including {}, takes the saved-field path. A bare summon
// instead chooses a value from the spawn distribution. Never require a
// particular random draw or compare unrelated random sequences.
func TestSummonVariantDefaultsParity(t *testing.T) {
	runMobAirProbe(t, "SpawnMorph", func(p *mobAirProbe) {
		t, c := p.t, p.client
		p.command("gamerule minecraft:spawn_mobs false")
		p.command("difficulty normal")
		for _, kind := range []string{"parrot", "axolotl", "rabbit", "tropical_fish", "llama", "trader_llama", "horse", "panda", "salmon", "goat"} {
			for j := 0; j < 10; j++ {
				tag := " {}"
				if j >= 2 {
					tag = " {NoAI:1b,Silent:1b,NoGravity:1b}"
				}
				bare := j >= 6
				if bare {
					tag = ""
				}
				if err := c.Command("summon " + kind + " 10.5 -60 .5" + tag); err != nil {
					t.Fatal(err)
				}
				id := waitEntityAtBB(t, c, kind, 10.5, -60, .5)
				d := p.query(id, nil)
				number := func(key string, zero int32) int32 {
					t.Helper()
					n, ok := d[key].(int32)
					if !ok || !bare && n != zero {
						t.Fatalf("%s %q %s=%#v, default %d", kind, tag, key, d[key], zero)
					}
					return n
				}
				var valid bool
				switch kind {
				case "goat":
					scream, left, right := d["IsScreamingGoat"], d["HasLeftHorn"], d["HasRightHorn"]
					if !bare {
						valid = scream == int8(0) && left == int8(1) && right == int8(1)
					} else {
						valid = (scream == int8(0) || scream == int8(1)) && (left == int8(0) || left == int8(1)) && (right == int8(0) || right == int8(1)) && (left == int8(1) || right == int8(1))
					}
					if !valid {
						t.Fatalf("goat %q scream=%v horns=%v/%v", tag, scream, left, right)
					}
				case "llama", "trader_llama":
					strength, skin := number("Strength", 1), number("Variant", 0)
					valid = strength >= 1 && strength <= 5 && skin >= 0 && skin <= 3
				case "parrot", "axolotl":
					v := number("Variant", 0)
					valid = v >= 0 && (v < 4 || kind == "parrot" && v == 4)
				case "rabbit":
					v := number("RabbitType", 0)
					valid = v == 0 || v == 2 || v == 5
				case "tropical_fish":
					v := number("Variant", 0)
					valid = v&255 <= 1 && (v>>8)&255 < 6 && (v>>16)&255 < 16 && uint32(v)>>24 < 16
				case "horse":
					v := number("Variant", 0)
					valid = v >= 0 && v&255 < 7 && v>>8 < 5
				case "panda":
					valid = true
					for _, key := range []string{"MainGene", "HiddenGene"} {
						switch d[key] {
						case "normal":
						case "lazy", "worried", "playful", "aggressive", "weak", "brown":
							valid = valid && bare
						default:
							valid = false
						}
					}
				case "salmon":
					valid = d["type"] == "medium" || bare && (d["type"] == "small" || d["type"] == "large")
				}
				if !valid {
					t.Fatalf("%s %q Variant=%v Strength=%v RabbitType=%v type=%v genes=%v/%v", kind, tag, d["Variant"], d["Strength"], d["RabbitType"], d["type"], d["MainGene"], d["HiddenGene"])
				}
				p.command("tp @e[type=" + kind + ",distance=..3,limit=1] 30.5 -60 20.5")
			}
		}
		// Strength is also the slot layout of a newly chested animal.
		p.command("clear @s")
		p.command("gamemode survival")
		for i, kind := range []string{"llama", "trader_llama"} {
			cmd := fmt.Sprintf("summon %s 10.5 -60 .5 {NoAI:1b,Tame:1b,ChestedHorse:1b}", kind)
			if err := c.Command(cmd); err != nil {
				t.Fatal(err)
			}
			id := waitEntityAtBB(t, c, kind, 10.5, -60, .5)
			window := int32(i + 1)
			cells := packCells{}
			d := cells.open(p.entityReachProbe, id, window, 1, false, kind+"Columns")
			cells.checkSave(t, d, 1)
			closePlacedBookMenu(t, c, window)
			p.command("tp @e[type=" + kind + ",distance=..3,limit=1] 30.5 -60 20.5")
		}
	})
}

// Each mutation starts from the same frozen fixture. Compare the
// stored value and its changed metadata entry, including a reset to
// the default. Dry fish can also send air updates in these frames.
func TestAnimalVariantEditParity(t *testing.T) {
	runMobAirProbe(t, "EditMorph", func(p *mobAirProbe) {
		t, c := p.t, p.client
		p.command("difficulty normal")
		p.command("gamerule minecraft:spawn_mobs false")
		for i, tc := range []struct {
			kind, key, value, other string
			initial, changed, final any
			index                   int
			first, second, last     string
		}{
			{"llama", "Strength", "4", "-3", int32(1), int32(4), int32(1), 20, "1:1", "1:4", "1:1"},
			{"llama", "Variant", "3", "-2", int32(0), int32(3), int32(0), 21, "1:0", "1:3", "1:0"},
			{"trader_llama", "Variant", "1", "99", int32(0), int32(1), int32(3), 21, "1:0", "1:1", "1:3"},
			{"parrot", "Variant", "2", "99", int32(0), int32(2), int32(4), 20, "1:0", "1:2", "1:4"},
			{"axolotl", "Variant", "4", "99", int32(0), int32(4), int32(0), 18, "1:0", "1:4", "1:0"},
			{"tropical_fish", "Variant", "117506305", "-1", int32(0), int32(117506305), int32(0), 17, "1:0", "1:117506305", "1:0"},
			{"horse", "Variant", "769", "-1", int32(0), int32(769), int32(-1), 19, "1:0", "1:769", "1:-1"},
			{"rabbit", "RabbitType", "5", "-3", int32(0), int32(5), int32(0), 18, "1:0", "1:5", "1:0"},
			{"salmon", "type", `"large"`, `"test"`, "medium", "large", "medium", 17, "1:1", "1:2", "1:1"},
			{"salmon", "type", `"small"`, `"minecraft:large"`, "medium", "small", "medium", 17, "1:1", "1:0", "1:1"},
			{"panda", "MainGene", `"lazy"`, `"test"`, "normal", "lazy", "normal", 21, "0:0", "0:1", "0:0"},
			{"panda", "HiddenGene", `"weak"`, `"Weak"`, "normal", "weak", "normal", 22, "0:0", "0:5", "0:0"},
			{"axolotl", "FromBucket", "1b", "-1b", int8(0), int8(1), int8(1), 20, "8:0", "8:1", ""},
			{"goat", "IsScreamingGoat", "-0.5d", `"true"`, int8(0), int8(1), int8(0), 18, "8:0", "8:1", "8:0"},
			{"goat", "HasLeftHorn", "0b", "-1b", int8(1), int8(0), int8(1), 19, "8:1", "8:0", "8:1"},
			{"goat", "HasRightHorn", "256", "0.7f", int8(1), int8(0), int8(0), 20, "8:1", "8:0", ""},
			{"pufferfish", "PuffState", "2", "-3", int32(0), int32(2), int32(-3), 17, "1:0", "1:2", "1:-3"},
		} {
			tag := fmt.Sprintf("morph%d", i)
			target := "@e[tag=" + tag + ",limit=1]"
			p.spawn(tag, tc.kind, 12.5, -60, "NoAI:1b,NoGravity:1b")
			id := p.ids[tag]
			p.stepWatching(1, func(conformance.Packet) {})
			if initial := p.query(id, nil)[tc.key]; initial != tc.initial {
				t.Fatalf("%s.%s default %#v, want %#v", tc.kind, tc.key, initial, tc.initial)
			}
			prefix := "data merge entity " + target + " {" + tc.key + ":"
			edit := prefix + tc.value + "}"
			for j, op := range []struct {
				cmd  string
				want any
				wire string
			}{
				{edit, tc.changed, tc.second},
				{"data remove entity " + target + " " + tc.key, tc.initial, tc.first},
				{edit, tc.changed, tc.second},
				{prefix + tc.other + "}", tc.final, tc.last},
			} {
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
					if eid != id {
						return
					}
					body, _ := r.Read(r.Remaining())
					if entry, ok := decodeMetaEntries(t, body)[tc.index]; ok {
						got = append(got, metaEntryValue(entry))
					}
				}
				if err := c.Command(op.cmd); err != nil {
					t.Fatal(err)
				}
				noteUseFence(t, p.ctx, c, fmt.Sprintf("var%dX%d", i, j), watch)
				p.stepWatching(1, watch)
				value := p.query(id, watch)[tc.key]
				if value != op.want || strings.Join(got, ",") != op.wire {
					t.Fatalf("%s.%s step %d saved %#v field %d %v, want %#v / %q", tc.kind, tc.key, j, value, tc.index, got, op.want, op.wire)
				}
			}
			p.command("tp " + target + " 30.5 -60 20.5")
		}
	})
}
