//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type riderFieldCase struct {
	kind, fields string
	want         []string
}

// Check the same fields on a stand-alone entity, a rider reached through
// execute and that rider's record inside its vehicle. Compare complete
// value components on each path as well as the explicit field checks.
func compareRiderRecords(t *testing.T, cases []riderFieldCase) {
	t.Helper()
	var oracle []any
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		vanilla := strings.HasSuffix(t.Name(), "/vanilla")
		n := 0
		for i, tc := range cases {
			tag := fmt.Sprintf("Twin%d", i)
			get := func(cmd, id string) {
				t.Helper()
				values := relReplies(t, d, cmd, "commands.data.entity.query")[0]
				if len(values) != 2 {
					t.Fatalf("bad data reply for %s", cmd)
				}
				body := mobKBComponentTextBB(values[1])
				for _, field := range append([]string{id}, tc.want...) {
					if !strings.Contains(body, field) {
						t.Fatalf("%s missing %q in %s", cmd, field, body)
					}
				}
				if vanilla {
					oracle = append(oracle, values[1])
				} else if n >= len(oracle) {
					t.Fatal("missing vanilla record")
				} else if !reflect.DeepEqual(oracle[n], values[1]) {
					t.Errorf("%s got %s want %s", cmd, body, mobKBComponentTextBB(oracle[n]))
				}
				n++
			}
			ride := fmt.Sprintf("[I; 91, 1, 3, %d]", i)
			alone := fmt.Sprintf("[I; 91, 5, 0, %d]", i)
			cmd := fmt.Sprintf("summon oak_boat 7 -59 8 {Tags:[%s],NoGravity:1b,UUID:[I;91,2,6,%d],Passengers:[{id:%s,UUID:%s,Tags:[%sK],NoAI:1b%s}]}", tag, i, tc.kind, ride, tag, tc.fields)
			relReplies(t, d, cmd, "commands.summon.success")
			sel := "@e[tag=" + tag + ",limit=1]"
			get("data get entity "+sel+" Passengers[0]", ride)
			get("execute as "+sel+" on passengers run data get entity @s", ride)
			relReplies(t, d, fmt.Sprintf("summon %s 7 -59 8 {Tags:[%sR],UUID:%s,NoAI:1b%s}", tc.kind, tag, alone, tc.fields), "commands.summon.success")
			get("data get entity @e[tag="+tag+"R,limit=1]", alone)
		}
		if n != 3*len(cases) || n != len(oracle) {
			t.Fatalf("read %d records, vanilla count %d", n, len(oracle))
		}
	})
}

func TestSummonedRiderFieldsParity(t *testing.T) {
	const owner = "Owner: [I; 2, 1, 1, 4]"
	compareRiderRecords(t, []riderFieldCase{
		{"chicken", ",EggLayTime:731,IsChickenJockey:1b,Age:-31,Health:1.5f", []string{"EggLayTime: 731", "Age: -31", "IsChickenJockey: 1b", "Health: 1.5f"}},
		{"chicken", ",EggLayTime:0,ForcedAge:13,Age:-27,InLove:33", []string{"EggLayTime: 0", "ForcedAge: 13", "Age: -27", "InLove: 33"}},
		{"llama", "", []string{"Strength: 1"}},
		{"trader_llama", ",Strength:8,Variant:2,Tame:1b,Temper:12,ChestedHorse:1b", []string{"Strength: 5", "ChestedHorse: 1b", "Items: []", "Variant: 2", "Temper: 12"}},
		{"llama", ",Strength:3,Variant:2,Tame:1b,Owner:[I;2,1,1,4],Temper:3,ChestedHorse:1b", []string{"Strength: 3", "Tame: 1b, " + owner, "Items: []"}},
		{"pig", ",CustomName:'Young',Silent:1b,NoGravity:1b,PersistenceRequired:1b,Age:-30,InLove:24,ForcedAge:2,Motion:[0.1d,0.2d,0.3d],Rotation:[44f,55f]", []string{`CustomName: "Young"`, "Motion: [0.1d, 0.2d, 0.3d]", "Rotation: [44.0f, 55.0f]", "InLove: 24", "Silent: 1b", "NoGravity: 1b"}},
		{"horse", ",Tame:1b,Owner:[I;2,1,1,4],Temper:11,Variant:257", []string{"Tame: 1b, " + owner, "Temper: 11", "Variant: 257"}},
		{"cat", ",Owner:[I;2,1,1,4],Sitting:1b,CollarColor:14b", []string{owner, "Sitting: 1b", "CollarColor: 14b"}},
		{"parrot", ",Owner:[I;2,1,1,4],Sitting:1b,Variant:3", []string{owner, "Sitting: 1b", "Variant: 3"}},
		{"camel", ",Tame:1b,Owner:[I;2,1,1,4],Temper:13,LastPoseTick:-1L", []string{"Tame: 1b, " + owner, "LastPoseTick: -1L", "Temper: 13"}},
		{"zombie", ",IsBaby:1b,CanPickUpLoot:1b,LeftHanded:1b,PersistenceRequired:1b,Silent:1b", []string{"IsBaby: 1b", "CanPickUpLoot: 1b", "LeftHanded: 1b", "PersistenceRequired: 1b", "Silent: 1b"}},
		{"sheep", ",Color:3b,Sheared:1b", []string{"Color: 3b", "Sheared: 1b"}},
	})
}

// Both owners refer to the group root. Follow each relation from a
// different depth and check the other child's independent state.
func TestNestedRiderOwnerParity(t *testing.T) {
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		const root = "@e[tag=Chain,limit=1]"
		const id = "[I;9,8,7,6]"
		relReplies(t, d, "summon cow 7 -59 8 {Tags:[Chain],UUID:"+id+",NoAI:1b,Passengers:[{id:llama,Tame:1b,ChestedHorse:1b,Strength:8,Variant:2,Temper:13,Owner:"+id+",NoAI:1b,Passengers:[{id:cat,Owner:"+id+",Sitting:1b,CollarColor:3b,NoAI:1b},{id:chicken,IsChickenJockey:1b,EggLayTime:731,Age:-31,ForcedAge:11,Rotation:[44f,55f],Silent:1b,NoGravity:1b}]}]}", "commands.summon.success")
		const branch = "execute as " + root + " on passengers "
		relData(t, d, branch+"on owner run data get entity @s UUID", id)
		relData(t, d, branch+"on passengers on owner run data get entity @s UUID", id)
		relData(t, d, branch+"on passengers on vehicle on vehicle run data get entity @s UUID", id, id)
		const get = "data get entity " + root + " Passengers[0]."
		relData(t, d, get+"Strength", "5")
		relData(t, d, get+"Temper", "13")
		relData(t, d, get+"Passengers[0].CollarColor", "3b")
		relData(t, d, get+"Passengers[1].EggLayTime", "731")
		relData(t, d, get+"Passengers[1].Rotation", "[0.0f, 0.0f]")
	})
}

// The mount may alter body rotation during initial seating. Read the
// velocity before the three packed angles and check the saved values too.
func TestSummonedRiderAnglesParity(t *testing.T) {
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		type angles struct {
			kind             string
			pitch, yaw, head byte
		}
		var events []angles
		d.observe = func(f conformance.Packet) {
			if f.ID != server.IDPlaySpawnEntity {
				return
			}
			r := protocol.NewPacketReader(f.Data)
			id, a := r.VarInt()
			_, b := r.UUID()
			typ, c := r.VarInt()
			kind, known := server.EntityTypeName(typ)
			if id <= 0 || a != nil || b != nil || c != nil || !known {
				t.Fatalf("invalid spawn %x", f.Data)
			}
			for range 3 {
				if _, err := r.Double(); err != nil {
					t.Fatal(err)
				}
			}
			if _, _, _, ok := decodeLpVec3(r); !ok {
				t.Fatal("missing velocity")
			}
			p, x := r.Byte()
			y, h := r.Byte()
			head, j := r.Byte()
			_, tail := r.VarInt()
			if x != nil || h != nil || j != nil || tail != nil || r.Remaining() != 0 {
				t.Fatalf("short add %x", f.Data)
			}
			events = append(events, angles{kind, p, y, head})
		}
		for i, kind := range []string{"oak_boat", "bamboo_raft", "minecart", "cow", "pig", "horse", "llama", "trader_llama", "camel", "chicken", "sheep", "donkey", "zombie", "wolf", "armor_stand", "nautilus", "strider", "mule", "camel_husk", "zombie_horse", "skeleton_horse"} {
			tag := fmt.Sprintf("Rot%d", i)
			sel := "@e[tag=" + tag + ",limit=1]"
			events = nil
			cmd := fmt.Sprintf("summon %s 7 -59 8 {Tags:[%s],NoGravity:1b,NoAI:1b,Rotation:[77f,-22f],Passengers:[{id:pig,NoAI:1b,Rotation:[44f,55f]},{id:chicken,Rotation:[33f,66f],IsChickenJockey:1b,Age:-31,NoGravity:1b}]}", kind, tag)
			relReplies(t, d, cmd, "commands.summon.success")
			first, second := "[44.0f,55.0f]", "[33.0f,66.0f]"
			want := []angles{{kind, 0xf0, 0x36, 0x36}, {"pig", 0x27, 0x1f, 0x1f}, {"chicken", 0x2e, 0x17, 0x17}}
			switch kind {
			case "oak_boat", "bamboo_raft", "minecart":
				want[0].head = 0
			case "horse", "donkey", "mule", "skeleton_horse", "zombie_horse", "llama", "trader_llama", "camel", "camel_husk":
				first, second = "[0.0f,-22.0f]", "[0.0f,-22.0f]"
				want[1].pitch, want[1].yaw = 0xf0, 0
				want[2].pitch, want[2].yaw = 0xf0, 0
			}
			relData(t, d, "data get entity "+sel+" Rotation", "[77.0f,-22.0f]")
			relData(t, d, "data get entity "+sel+" Passengers[0].Rotation", first)
			relData(t, d, "data get entity "+sel+" Passengers[1].Rotation", second)
			relData(t, d, "execute as "+sel+" on passengers run data get entity @s Rotation", first, second)
			if !slices.Equal(events, want) {
				t.Fatalf("%s angles %v want %v", kind, events, want)
			}
		}
	})
}
