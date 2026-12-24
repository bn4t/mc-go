//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// The saved number can be positive before the client sees any fire.
// The tracker packs flags with health when both change on the same frame.
func TestLivingBurnWireParity(t *testing.T) {
	runMobAirProbe(t, "BurnFlags", func(p *mobAirProbe) {
		t := p.t
		type sample struct {
			kind           string
			fire           int16
			extra          string
			initial, dirty string
		}
		const pig = "0408010508010903412000000f0001ff"
		const blaze = "040801050801090341a000000f0001ff"
		cases := []sample{
			{"pig", 1, "", pig, pig},
			{"pig", 2, "", pig, pig},
			{"pig", 20, "", pig, pig},
			{"pig", 21, "", pig, pig},
			{"blaze", 20, "", blaze, blaze},
			{"pig", 25, ",Invulnerable:1b", pig, pig},
			{"pig", 0, "", pig, pig},
			{"pig", 40, `,active_effects:[{id:"minecraft:fire_resistance",duration:200,amplifier:0b}]`, pig, "0408010508010903412000000a11011cffff99000f0001ff"},
		}
		entities := make([]int32, len(cases))
		seen := make([][]string, len(cases))
		observe := func(q conformance.Packet) {
			if q.ID != server.IDPlayDamageEvent && q.ID != server.IDPlayEntityMetadata {
				return
			}
			r := protocol.NewPacketReader(q.Data)
			id, err := r.VarInt()
			if err != nil {
				t.Fatal(err)
			}
			i := slices.Index(entities, id)
			if i == -1 {
				return
			}
			body := fmt.Sprintf("%x", q.Data[len(q.Data)-r.Remaining():])
			if q.ID == server.IDPlayDamageEvent {
				if body != "1f000000" {
					t.Errorf("unexpected burn damage %x", q.Data)
				}
				body = "damage"
			}
			seen[i] = append(seen[i], body)
		}
		check := func(i int, want ...string) {
			t.Helper()
			if !slices.Equal(seen[i], want) {
				t.Errorf("tick %d case %d packets %v, want %v", p.tick, i, seen[i], want)
			}
			seen[i] = nil
		}
		state := func(i int, fire, hurt int16, hp float32) {
			t.Helper()
			data := p.query(entities[i], observe)
			if data["Fire"] != fire || data["HurtTime"] != hurt || data["Health"] != hp {
				t.Errorf("tick %d case %d fire %v hurt %v hp %v, expected %d %d %g", p.tick, i, data["Fire"], data["HurtTime"], data["Health"], fire, hurt, hp)
			}
		}
		for i, tc := range cases {
			key := fmt.Sprintf("fire%d", i)
			p.spawn(key, tc.kind, float64(i*3)-3.5, -60, fmt.Sprintf("NoAI:1b,NoGravity:1b,Fire:%ds%s", tc.fire, tc.extra))
			entities[i] = p.ids[key]
			hp := float32(10)
			if tc.kind == "blaze" {
				hp = 20
			}
			state(i, tc.fire, 0, hp)
			// Pairing and the initial dirty replay precede the first living frame.
			if len(seen[i]) < 2 {
				waitNoteUsePacket(t, p.ctx, p.client, fmt.Sprintf("initial burn metadata %d", i), func(q conformance.Packet) bool { observe(q); return len(seen[i]) >= 2 })
			}
			check(i, tc.initial, tc.dirty)
		}
		step := func(to int, want map[int][]string) {
			t.Helper()
			p.stepWatching(to-p.tick, observe)
			for i, id := range entities {
				p.query(id, observe)
				check(i, want[i]...)
			}
		}
		const on, off = "000001ff", "000000ff"
		step(1, map[int][]string{1: {on}, 2: {"damage", "000001090341100000ff"}, 3: {on}, 5: {on}, 7: {on}})
		state(0, 0, 0, 10)
		state(1, 1, 0, 10)
		state(2, 19, 9, 9)
		state(4, 0, 0, 20)
		state(7, 39, 0, 10)
		step(2, map[int][]string{1: {off}, 3: {"damage", "090341100000ff"}})
		for _, v := range []struct {
			i    int
			fire int16
		}{{5, 0}, {6, 21}} {
			notePowerCommand(t, p.ctx, p.client, fmt.Sprintf("data merge entity @e[tag=fire%d,limit=1] {Fire:%ds}", v.i, v.fire), "commands.data.entity.modified", fmt.Sprintf("burn-edit-%d", v.i), observe)
			state(v.i, v.fire, 0, 10)
			check(v.i)
		}
		step(3, map[int][]string{5: {off}, 6: {on}})
		step(4, map[int][]string{6: {"damage", "090341100000ff"}})
		step(20, map[int][]string{2: {off}})
		step(21, map[int][]string{3: {off}})
		step(23, map[int][]string{6: {off}})
		step(40, map[int][]string{7: {off}})
		state(7, 0, 0, 10)
		step(41, nil)
	})
}
