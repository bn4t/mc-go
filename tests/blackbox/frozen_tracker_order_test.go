//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Both players occupy tracker slots. Flip the same flag on every
// stand in one command so all the updates belong to one pass.
// Retain the whole wire order across growth, removal and reuse.
func TestFrozenTrackerOrderParity(t *testing.T) {
	groups := []int{4, 12, 22, 23, 35, 46, 47, 55, 30, 10, 20}
	anchors := map[int][]int32{
		4:  {6, 4, 3, 5},
		10: {12, 13, 24, 57, 23, 35, 11, 34, 46, 45},
		20: {66, 58, 12, 13, 67, 65, 61, 24, 57, 59, 23, 63, 62, 64, 35, 60, 11, 34, 46, 45},
	}
	var reference [][]int32
	withRelationPair(t, func(t *testing.T, d *combatClock, guest *conformance.PlayClient) {
		const clock = "orderClock"
		d.command("scoreboard objectives add "+clock+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		d.waitForPlayerClock(clock)
		var orders [][]int32
		live := map[int32]bool{}
		var got []int32
		var metadata []byte
		nextID := int32(3)
		d.observe = func(p conformance.Packet) {
			r := protocol.NewPacketReader(p.Data)
			switch p.ID {
			case server.IDPlaySpawnEntity:
				spawn, ok := dfDecodeSpawn(p.Data)
				if !ok {
					t.Fatalf("invalid spawn %x", p.Data)
				}
				if spawn.typ == mustEType(t, "armor_stand") {
					if spawn.eid != nextID || live[spawn.eid] {
						t.Fatalf("stand ID=%d, want %d", spawn.eid, nextID)
					}
					nextID++
					live[spawn.eid] = true
				}
			case server.IDPlayEntityMetadata:
				id, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				if !live[id] || metadata == nil {
					return
				}
				rest, err := r.Read(r.Remaining())
				if err != nil || !bytes.Equal(rest, metadata) || slices.Contains(got, id) {
					t.Fatalf("unexpected update %x, previous IDs %v", p.Data, got)
				}
				got = append(got, id)
			case server.IDPlayRemoveEntity:
				count, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				for range count {
					id, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					delete(live, id)
				}
			}
		}
		last := 0
		for j, n := range groups {
			movingBorderReply(t, capturePlayCommand(t, guest, "execute if entity @s[name=RelGuest]"), "commands.execute.conditional.pass_count")
			if last > n {
				d.command(fmt.Sprintf("kill @e[tag=Order,limit=%d,sort=nearest]", last-n), "commands.kill.success.multiple")
			} else {
				for k := last; k < n; k++ {
					d.command(fmt.Sprintf("summon armor_stand %d -60 %d {Tags:[Order],NoGravity:1b,ShowArms:%db}", 2+k%11, 2+k/11, j%2), "commands.summon.success")
				}
			}
			d.waitPlayerFrames(clock, 3)
			if len(live) != n {
				t.Fatalf("round %d has %d stands, want %d", j, len(live), n)
			}
			last = n
			got = nil
			next := 1 - j%2
			metadata = []byte{15, 0, byte(next * 4), 255}
			_ = d.capture(fmt.Sprintf("execute as @e[tag=Order] run data merge entity @s {ShowArms:%db}", next))
			d.waitPlayerFrames(clock, 4)
			metadata = nil
			if len(got) != n || len(live) != n {
				t.Fatalf("round %d produced %d of %d updates, %d stands", j, len(got), n, len(live))
			}
			if want, ok := anchors[n]; ok && !slices.Equal(got, want) {
				t.Fatalf("round %d order %v want %v", j, got, want)
			}
			if reference != nil && !slices.Equal(got, reference[j]) {
				t.Fatalf("round %d order %v, vanilla %v", j, got, reference[j])
			}
			orders = append(orders, got)
		}
		if reference == nil {
			reference = orders
		}
	})
}
