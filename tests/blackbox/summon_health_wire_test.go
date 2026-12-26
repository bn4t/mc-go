//go:build blackbox

package blackbox

import (
	"fmt"
	"math"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// No attributes list is supplied. Compare the first loaded health with
// the result of a separate, out-of-range edit of the same live entity.
func TestSummonHealthBoundsParity(t *testing.T) {
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		for i, tc := range []struct {
			kind string
			max  int
		}{
			{"wolf", 8},
			{"cow", 10},
			{"pig", 10},
			{"cat", 10},
			{"zombie", 20},
			{"horse", 53},
			{"llama", 53},
			{"parrot", 6},
			{"chicken", 4},
			{"sheep", 8},
			{"camel", 32},
			{"donkey", 53},
			{"armor_stand", 20},
			{"iron_golem", 100},
			{"wither", 300},
			{"creeper", 20},
			{"skeleton", 20},
			{"silverfish", 8},
			{"villager", 20},
			{"bee", 10},
			{"breeze", 30},
			{"warden", 500},
			{"goat", 10},
			{"fox", 10},
			{"axolotl", 14},
			{"drowned", 20},
			{"salmon", 3},
			{"nautilus", 15},
			{"slime", 1},
			{"magma_cube", 1},
		} {
			tag := fmt.Sprintf("Mob%d", i)
			sel := "@e[tag=" + tag + ",limit=1]"
			relReplies(t, d, fmt.Sprintf("summon %s 7 -59 8 {Tags:[%s],NoAI:1b,Health:1007f}", tc.kind, tag), "commands.summon.success")
			get := "data get entity " + sel + " Health"
			want := fmt.Sprintf("%d.0f", tc.max)
			relData(t, d, get, want)
			relReplies(t, d, "data merge entity "+sel+" {Health:1107f}", "commands.data.entity.modified")
			relData(t, d, get, want)
		}
	})
}

// Zero health removes the entity from live selectors before it disappears
// from the tracker. Query its actual runtime ID as well as the selector.
func TestSummonHealthCodecParity(t *testing.T) {
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		const clock = "hclock"
		d.command("scoreboard objectives add "+clock+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		d.waitForPlayerClock(clock)
		for i, tc := range []struct {
			input string
			want  float32
		}{
			{"100f", 10}, {"9.25d", 9.25}, {"0f", 0}, {"-1f", 0}, {"-0.0f", 0}, {"0.125d", .125}, {"2b", 2}, {"5s", 5}, {"96L", 10}, {"true", 1}, {"false", 0}, {"'7'", 10}, {"'x'", 10}, {"{}", 10}, {"[I;3]", 10}, {"[5.5f]", 10}, {"0.55f", .55}, {"9.99999999d", 10}, {"1000000000000000d", 10}, {"1e-35f", 1e-35}, {"-1d", 0}, {"0.5f", .5},
		} {
			var id int32
			var bodies []string
			d.observe = func(f conformance.Packet) {
				r := protocol.NewPacketReader(f.Data)
				switch f.ID {
				case server.IDPlaySpawnEntity:
					n, a := r.VarInt()
					_, b := r.UUID()
					typ, c := r.VarInt()
					name, _ := server.EntityTypeName(typ)
					if id != 0 || n <= 0 || a != nil || b != nil || c != nil || name != "cow" {
						t.Fatalf("unexpected spawn %x", f.Data)
					}
					id = n
				case server.IDPlayEntityMetadata:
					n, e := r.VarInt()
					if e != nil {
						t.Fatal(e)
					}
					if n == id && id != 0 {
						body, _ := r.Read(r.Remaining())
						bodies = append(bodies, fmt.Sprintf("%x", body))
					}
				}
			}
			tag := fmt.Sprintf("H%d", i)
			relReplies(t, d, fmt.Sprintf("summon cow 7 -59 8 {Tags:[%s],Health:%s,NoAI:1b,NoGravity:1b}", tag, tc.input), "commands.summon.success")
			d.waitPlayerFrames(clock, 2)
			if id == 0 {
				t.Fatalf("no cow for %s", tc.input)
			}
			tx := int32(i + 401)
			requestEntityDataBB(t, d.peer, tx, id)
			record := readEntityDataBB(t, t.Context(), d.peer, tx, d.observe)
			value, ok := record["Health"].(float32)
			bits := math.Float32bits(tc.want)
			if !ok || math.Float32bits(value) != bits {
				t.Fatalf("input %s saved %#v want %v", tc.input, record["Health"], tc.want)
			}
			key := "commands.data.entity.query"
			if tc.want == 0 {
				key = "argument.entity.notfound.entity"
			}
			relReplies(t, d, "data get entity @e[tag="+tag+",limit=1] Health", key)
			full := fmt.Sprintf("0508010903%08x0f0001ff", bits)
			want := []string{full, full}
			if tc.want == 1 {
				want[0] = "0508010f0001ff"
			}
			if !slices.Equal(bodies, want) {
				t.Fatalf("%s metadata %v want %v", tc.input, bodies, want)
			}
		}
	})
}
