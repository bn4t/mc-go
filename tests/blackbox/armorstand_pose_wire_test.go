//go:build blackbox

package blackbox

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestArmorStandPassengerParity(t *testing.T) {
	compareRiderRecords(t, []riderFieldCase{
		{"armor_stand", "", []string{"Pose: {}", "NoBasePlate: 0b", "Brain: {memories: {}}"}},
		{"armor_stand", ",NoGravity:1b,Small:1b,ShowArms:1b,NoBasePlate:1b,DisabledSlots:7,Invisible:1b,Marker:1b,Pose:{Head:[1f,2f,3f],LeftArm:[-10f,0f,-10f]}", []string{"Pose: {Head: [1.0f, 2.0f, 3.0f]}", "NoBasePlate: 1b", "Marker: 1b", "DisabledSlots: 7"}},
		{"armor_stand", ",NoGravity:1b,PersistenceRequired:1b,CanPickUpLoot:1b,LeftHanded:1b,CustomName:'Stand',Silent:1b", []string{"Pose: {}", "NoBasePlate: 0b", "Silent: 1b"}},
	})
}

// A stand pairs with every nondefault angle, followed by an initial
// dirty snapshot. Subsequent edits send only changed fields, in index
// order, including a return to a nonzero default arm or leg rotation.
func TestArmorStandPoseWireParity(t *testing.T) {
	type angle struct {
		index   byte
		x, y, z float32
	}
	packet := func(prefix string, angles ...angle) string {
		b := new(protocol.Buffer)
		for _, a := range angles {
			b.Byte(a.index)
			b.Byte(9)
			b.Float(a.x)
			b.Float(a.y)
			b.Float(a.z)
		}
		b.Byte(255)
		return prefix + fmt.Sprintf("%x", b.Bytes())
	}
	const hp = "090341a00000"
	const see = "000020"
	const gravity = "050801"
	nz := float32(math.Copysign(0, -1))
	fields := []string{
		"",
		",NoBasePlate:1b",
		",NoBasePlate:1b,Small:1b,ShowArms:1b,Marker:1b,Invisible:1b,NoGravity:1b",
		",Pose:{Head:[1f,2f,3f]}",
		",Pose:{Head:[1f,2f,3f],Body:[4f,5f,6f],LeftArm:[7f,8f,9f],RightArm:[10f,11f,12f],LeftLeg:[13f,14f,15f],RightLeg:[16f,17f,18f]}",
		",Pose:{Head:[0f,0f,0f],Body:[0f,0f,0f],LeftArm:[-10f,0f,-10f],RightArm:[-15f,0f,10f],LeftLeg:[-1f,0f,-1f],RightLeg:[1f,0f,1f]}",
		",Pose:{Head:[0f,0f,0f],Body:[0f,0f,0f],LeftArm:[0f,0f,0f],RightArm:[0f,0f,0f],LeftLeg:[0f,0f,0f],RightLeg:[0f,0f,0f]}",
		",Pose:{Head:[720f,-540f,450.5f],Body:[-360f,360f,-720f],LeftArm:[-181d,181d,350d],RightArm:[1000,999,401],LeftLeg:[1b,2b,3b],RightLeg:[1L,2L,3L]}",
		",Pose:{Head:[3f,4f],Body:[1f,2f,3f,4f],LeftArm:[I;1,2,3],RightArm:[B;3b,4b,5b],LeftLeg:[L;3L,4L,5L],RightLeg:['1','2','3']}",
		",Pose:{Head:[1f,2d,3],Body:{x:1,y:2,z:3},LeftArm:[11f,'3',2f],RightArm:[0f,0f,0f,2f],LeftLeg:[1f],RightLeg:[1s,2s,3s]},DisabledSlots:7",
		",Pose:{Head:[359.5f,-359.5f,720.25f],Body:[180f,-180f,360f],LeftArm:[-370f,0f,-10f]},ShowArms:1b,NoBasePlate:1b",
		",Pose:{Head:[-0.0f,0.0f,0f],LeftArm:[-10f,-0.0f,-10f],Body:[1.234567d,-0.5d,0.2d]},NoBasePlate:1,Small:1,ShowArms:1,Marker:1,Invisible:1",
		",NoBasePlate:0b,Marker:0b,Pose:{Other:[1f,2f,3f]},NoAI:1b,CanPickUpLoot:1b,LeftHanded:1b,PersistenceRequired:1b",
	}
	want := []string{
		packet(hp),
		packet(hp + "0f0008"),
		packet(see + gravity + hp + "0f001d"),
		packet(hp, angle{16, 1, 2, 3}),
		packet(hp, angle{16, 1, 2, 3}, angle{17, 4, 5, 6}, angle{18, 7, 8, 9}, angle{19, 10, 11, 12}, angle{20, 13, 14, 15}, angle{21, 16, 17, 18}),
		packet(hp),
		packet(hp, angle{18, 0, 0, 0}, angle{19, 0, 0, 0}, angle{20, 0, 0, 0}, angle{21, 0, 0, 0}),
		packet(hp, angle{16, 0, -180, 90.5}, angle{17, nz, 0, nz}, angle{18, -181, 181, 350}, angle{19, 280, 279, 41}, angle{20, 1, 2, 3}, angle{21, 1, 2, 3}),
		packet(hp, angle{17, 1, 2, 3}, angle{18, 1, 2, 3}, angle{19, 3, 4, 5}, angle{20, 3, 4, 5}),
		packet(hp, angle{16, 1, 2, 3}, angle{19, 0, 0, 0}, angle{21, 1, 2, 3}),
		packet(hp+"0f000c", angle{16, 359.5, -359.5, .25}, angle{17, 180, -180, 0}),
		packet(see+hp+"0f001d", angle{17, 1.234567, -.5, .2}),
		packet(hp),
	}
	edits := []struct{ action, body string }{
		{"data merge entity @s {Pose:{Head:[-45f,550f,2f]},ShowArms:1b,NoBasePlate:1b}", packet("0f000c", angle{16, -45, 190, 2})},
		{"data merge entity @s {Pose:{Head:[-45f,550f,2f]},ShowArms:1b,NoBasePlate:1b}", ""},
		{"data remove entity @s Pose.Head", packet("", angle{16, 0, 0, 0})},
		{"data modify entity @s Pose.Body set value [1,2,3]", packet("", angle{17, 1, 2, 3})},
		{"data remove entity @s Pose", ""},
		{"data merge entity @s {NoBasePlate:0b,Invisible:1b,Marker:1b,Small:1b,Pose:{RightArm:[9f,90f,91f],LeftLeg:[43f,42f,41f]}}", packet(see+"0f0015", angle{19, 9, 90, 91}, angle{20, 43, 42, 41})},
		{"data merge entity @s {Invisible:0b,ShowArms:0b,Marker:0b,Small:0b,Pose:{RightArm:[-15f,0f,10f],LeftLeg:[-1f,0f,-1f]}}", packet("0000000f0000", angle{19, -15, 0, 10}, angle{20, -1, 0, -1})},
	}
	var values []any
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		const clock = "standclock"
		d.command("scoreboard objectives add "+clock+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		d.waitForPlayerClock(clock)
		var ids []int32
		var got []string
		d.observe = func(f conformance.Packet) {
			r := protocol.NewPacketReader(f.Data)
			switch f.ID {
			case server.IDPlaySpawnEntity:
				id, a := r.VarInt()
				_, b := r.UUID()
				typ, c := r.VarInt()
				kind, _ := server.EntityTypeName(typ)
				if a != nil || b != nil || c != nil || kind != "armor_stand" || id <= 0 || slices.Contains(ids, id) {
					t.Fatalf("unexpected add %x", f.Data)
				}
				ids = append(ids, id)
			case server.IDPlayEntityMetadata:
				id, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				if i := slices.Index(ids, id); i >= 0 {
					body, _ := r.Read(r.Remaining())
					got = append(got, fmt.Sprintf("%d/%x", i, body))
				}
			}
		}
		check := func(label string, expected ...string) {
			t.Helper()
			d.waitPlayerFrames(clock, 3)
			if !slices.Equal(got, expected) {
				t.Fatalf("%s metadata %v want %v", label, got, expected)
			}
			got = nil
		}
		// Include style, order and value types of the complete saved data.
		read := 0
		query := func(cmd string) {
			t.Helper()
			pair := relReplies(t, d, cmd, "commands.data.entity.query")[0]
			if len(pair) != 2 {
				t.Fatalf("unexpected query %s %#v", cmd, pair)
			}
			if strings.HasSuffix(t.Name(), "/vanilla") {
				values = append(values, pair[1])
			} else if read >= len(values) {
				t.Fatal("missing vanilla record")
			} else if !reflect.DeepEqual(values[read], pair[1]) {
				t.Errorf("%s got %s want %s", cmd, mobKBComponentTextBB(pair[1]), mobKBComponentTextBB(values[read]))
			}
			read++
		}
		for i, extra := range fields {
			tag := fmt.Sprintf("A%d", i)
			relReplies(t, d, fmt.Sprintf("summon armor_stand 7 -59 8 {Tags:[%s],UUID:[I;17,2,1,%d]%s}", tag, i, extra), "commands.summon.success")
			expect := fmt.Sprintf("%d/%s", i, want[i])
			check(tag, expect, expect)
			cmd := "data get entity @e[tag=" + tag + ",limit=1]"
			query(cmd)
			query(cmd + " Pose")
			query(cmd + " NoBasePlate")
		}
		const actor = "@e[tag=A4,limit=1]"
		for _, change := range edits {
			cmd := strings.Replace(change.action, "@s", actor, 1)
			relReplies(t, d, cmd, "commands.data.entity.modified")
			if change.body == "" {
				check(cmd)
			} else {
				check(cmd, "4/"+change.body)
			}
			query("data get entity " + actor + " Pose")
		}
		d.advance(1)
		check("first world tick")
		if len(ids) != len(fields) || read != 46 || read != len(values) {
			t.Fatalf("got %d stands and %d queries, oracle %d", len(ids), read, len(values))
		}
	})
}
