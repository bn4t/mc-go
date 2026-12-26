//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// A rider can also have a rider of its own. Each list arrives once
// from either end when pairing and once again on the tracker pass.
func TestSummonedVehiclePassengerParity(t *testing.T) {
	var records []any
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		const clock = "mixClock"
		d.command("scoreboard objectives add "+clock+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		d.waitForPlayerClock(clock)
		list := server.LatestVersion().IDs.PlaySetPassengers
		d.extra = []int32{list}
		next := int32(3)
		cases := []struct {
			root, middle, last string
			innerFirst         bool
		}{
			{"cow", "oak_boat", "pig", true},
			{"oak_boat", "minecart", "cat", false},
			{"horse", "spruce_boat", "chicken", false},
			{"pig", "chest_minecart", "sheep", false},
			{"minecart", "bamboo_raft", "armor_stand", false},
			{"llama", "hopper_minecart", "cow", true},
			{"cow", "oak_chest_boat", "chicken", true},
			{"pig", "furnace_minecart", "llama", true},
			{"pig", "tnt_minecart", "cow", true},
			{"pig", "bamboo_chest_raft", "cat", false},
			{"oak_boat", "oak_boat", "minecart", false},
			{"horse", "zombie_horse", "oak_boat", true},
			{"minecart", "minecart", "minecart", false},
		}
		for i, tc := range cases {
			var events strings.Builder
			base := next
			d.observe = func(f conformance.Packet) {
				r := protocol.NewPacketReader(f.Data)
				switch f.ID {
				case server.IDPlaySpawnEntity:
					id, a := r.VarInt()
					u, b := r.UUID()
					typ, c := r.VarInt()
					name, ok := server.EntityTypeName(typ)
					part := id - base
					if id != next || part < 0 || part >= 3 || a != nil || b != nil || c != nil || !ok || name != [3]string{tc.root, tc.middle, tc.last}[part] || giveUUIDArray(u) != fmt.Sprintf("[I;201,%d,3,%d]", i, part) {
						t.Fatalf("group %d unexpected add %x", i, f.Data)
					}
					events.WriteByte('A')
					next++
				case list:
					id, a := r.VarInt()
					count, b := r.VarInt()
					rider, c := r.VarInt()
					if id < base || id > base+1 || count != 1 || rider != id+1 || a != nil || b != nil || c != nil || r.Remaining() != 0 {
						t.Fatalf("group %d bad list %x", i, f.Data)
					}
					events.WriteByte('0' + byte(id-base))
				case server.IDPlayRemoveEntity:
					t.Fatalf("group %d unexpected removal %x", i, f.Data)
				}
			}
			tag := fmt.Sprintf("Mx%d", i)
			egg := ""
			if tc.last == "chicken" {
				egg = ",EggLayTime:731"
			}
			cmd := fmt.Sprintf("summon %s 7 -59 8 {Tags:[%s],UUID:[I;201,%d,3,0],Rotation:[12f,-22f],NoAI:1b,NoGravity:1b,Passengers:[{id:%s,Tags:[%sChild],UUID:[I;201,%d,3,1],Rotation:[89f,19f],NoAI:1b,NoGravity:1b,Silent:1b,PortalCooldown:22,Passengers:[{id:%s,Tags:[%sLeaf],UUID:[I;201,%d,3,2],Rotation:[17f,27f],NoAI:1b,NoGravity:1b%s}]}]}", tc.root, tag, i, tc.middle, tag, i, tc.last, tag, i, egg)
			relReplies(t, d, cmd, "commands.summon.success")
			d.waitPlayerFrames(clock, 2)
			root := "@e[tag=" + tag + ",limit=1]"
			middle := "@e[tag=" + tag + "Child,limit=1]"
			last := "@e[tag=" + tag + "Leaf,limit=1]"
			values := relReplies(t, d, "data get entity "+root+" Passengers", "commands.data.entity.query")[0]
			if len(values) != 2 {
				t.Fatalf("%s bad passengers %v", tag, values)
			}
			if strings.HasSuffix(t.Name(), "/vanilla") {
				records = append(records, values[1])
			} else if i >= len(records) {
				t.Fatal("missing official passenger record")
			} else if !reflect.DeepEqual(records[i], values[1]) {
				t.Errorf("%s passenger record %s want %s", tag, mobKBComponentTextBB(values[1]), mobKBComponentTextBB(records[i]))
			}
			relData(t, d, "execute as "+root+" on passengers on passengers run data get entity @s UUID", fmt.Sprintf("[I;201,%d,3,2]", i))
			relData(t, d, "execute as "+last+" on vehicle on vehicle run data get entity @s UUID", fmt.Sprintf("[I;201,%d,3,0]", i))
			childAngle, lastAngle := "[89.0f, 19.0f]", "[17.0f, 27.0f]"
			if tc.root == "horse" || tc.root == "llama" {
				childAngle = "[0.0f, -22.0f]"
			}
			if tc.middle == "zombie_horse" {
				lastAngle = "[0.0f, 19.0f]"
			}
			relData(t, d, "data get entity "+middle+" Rotation", childAngle)
			relData(t, d, "data get entity "+last+" Rotation", lastAngle)
			for _, sel := range []string{middle, last} {
				relData(t, d, "data get entity "+sel+" Pos", "[7.5d, -59.0d, 8.5d]")
			}
			relData(t, d, "data get entity "+middle+" PortalCooldown", "22")
			// A denotes an add. Digits identify the root and middle lists.
			want := "A0A10A101"
			if tc.innerFirst {
				want = "A0A10A110"
			}
			if events.String() != want || next != base+3 {
				t.Fatalf("%s events %q want %q", tag, events.String(), want)
			}
		}
		if len(records) != len(cases) {
			t.Fatalf("%d groups recorded", len(records))
		}
	})
}
