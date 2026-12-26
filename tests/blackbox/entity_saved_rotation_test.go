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

// Inspect spawn angles separately from saved values. A marker is
// selectable at the server but has no corresponding client entity.
func TestSummonRotationWireParity(t *testing.T) {
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		const clock = "rotclock"
		d.command("scoreboard objectives add "+clock+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		d.waitForPlayerClock(clock)
		ids := server.LatestVersion().IDs
		d.extra = []int32{ids.PlayMoveEntityPos, ids.PlayMoveEntityPosRot, ids.PlayMoveEntityRot, ids.PlayRotateHead}
		var tracked int32
		var updates []string
		adds := 0
		current := ""
		d.observe = func(f conformance.Packet) {
			r := protocol.NewPacketReader(f.Data)
			switch f.ID {
			case ids.PlayMoveEntityPos, ids.PlayMoveEntityPosRot, ids.PlayMoveEntityRot, ids.PlayRotateHead:
				id, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				if tracked != 0 && id == tracked {
					buf, err := r.Read(r.Remaining())
					if err != nil {
						t.Fatal(err)
					}
					updates = append(updates, fmt.Sprintf("%02x %x", f.ID, buf))
				}
				return
			case server.IDPlaySpawnEntity:
			default:
				return
			}
			id, a := r.VarInt()
			_, b := r.UUID()
			typ, c := r.VarInt()
			kind, ok := server.EntityTypeName(typ)
			if a != nil || b != nil || c != nil || !ok || id <= 0 || kind != current {
				t.Fatalf("bad %s add %x", current, f.Data)
			}
			if _, err := r.Read(24); err != nil {
				t.Fatal(err)
			}
			if _, _, _, err := r.ReadLpVec3(); err != nil {
				t.Fatal(err)
			}
			angles, err := r.Read(3)
			if err != nil {
				t.Fatal(err)
			}
			head := byte(0)
			switch kind {
			case "cow", "horse", "armor_stand":
				head = 0xca
			}
			if angles[0] != 0x40 || angles[1] != 0xca || angles[2] != head {
				t.Fatalf("%s pitch, yaw, head %x want 40ca%02x", kind, angles, head)
			}
			if _, err := r.VarInt(); err != nil || r.Remaining() != 0 {
				t.Fatalf("%s malformed tail %x", kind, f.Data)
			}
			tracked = id
			adds++
		}
		for i, kind := range []string{
			"cow", "horse", "armor_stand", "oak_boat", "minecart", "arrow", "spectral_arrow", "trident", "snowball", "egg", "ender_pearl", "splash_potion", "experience_bottle", "tnt", "firework_rocket", "small_fireball", "fireball", "dragon_fireball", "wither_skull", "wind_charge", "breeze_wind_charge", "shulker_bullet", "area_effect_cloud", "evoker_fangs", "item", "experience_orb", "falling_block", "marker", "end_crystal", "block_display", "interaction", "item_display", "text_display",
		} {
			tag := fmt.Sprintf("Y%d", i)
			sel := "@e[tag=" + tag + ",limit=1]"
			extra := ""
			switch kind {
			case "item":
				extra = ",Item:{id:stone,count:1}"
			case "firework_rocket":
				extra = ",LifeTime:100000"
			}
			current, tracked, updates = kind, 0, nil
			before := adds
			relReplies(t, d, "summon "+kind+" 7 -59 8 {Tags:["+tag+"],NoGravity:1b,NoAI:1b,Rotation:[-435.25f,340f]"+extra+"}", "commands.summon.success")
			d.waitPlayerFrames(clock, 2)
			want := 1
			if kind == "marker" {
				want = 0
			}
			if adds-before != want {
				t.Fatalf("%s got %d adds want %d", kind, adds-before, want)
			}
			first := []string{"35 00000000000000"}
			edited := []string{"38 0dc000"}
			switch kind {
			case "cow", "horse", "armor_stand":
				edited = append(edited, "53 0d")
			case "arrow", "spectral_arrow", "trident":
				first = []string{"36 000000000000ca4000"}
				edited = []string{"36 0000000000000dc000"}
			case "marker":
				first, edited = nil, nil
			}
			get := "data get entity " + sel + " Rotation"
			relData(t, d, get, "[-75.25f, 90.0f]")
			if !slices.Equal(updates, first) {
				t.Fatalf("%s initial tracker %v want %v", kind, updates, first)
			}
			updates = nil
			relReplies(t, d, "data modify entity "+sel+" Rotation set value [739.25f,-100f]", "commands.data.entity.modified")
			d.waitPlayerFrames(clock, 3)
			relData(t, d, get, "[19.25f, -90.0f]")
			if !slices.Equal(updates, edited) {
				t.Fatalf("%s edited tracker %v want %v", kind, updates, edited)
			}
		}
		d.waitPlayerFrames(clock, 2)
		if adds != 32 {
			t.Fatalf("got %d spawns", adds)
		}
	})
}

// Reloading a malformed vector resets both axes, including when
// editing a live entity that previously had nonzero angles.
func TestEntitySavedRotationParity(t *testing.T) {
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		for i, kind := range []string{"cow", "oak_boat", "armor_stand", "arrow", "fireball", "snowball", "tnt", "firework_rocket", "minecart", "bee"} {
			extra := ""
			if kind == "firework_rocket" {
				extra = ",LifeTime:100000"
			}
			tag := fmt.Sprintf("R%d", i)
			sel := "@e[tag=" + tag + ",limit=1]"
			get := "data get entity " + sel + " Rotation"
			relReplies(t, d, "summon "+kind+" 7 -59 8 {Tags:["+tag+"],NoAI:1b,Rotation:[720.5f,350f]"+extra+"}", "commands.summon.success")
			relData(t, d, get, "[0.5f, 90.0f]")
			for _, tc := range []struct{ input, want string }{
				{"[-720f,720f]", "[0.0f, 0.0f]"},
				{"[361f,361f]", "[1.0f, 1.0f]"},
				{"[-723f,-369f]", "[-3.0f, -9.0f]"},
				{"[450f,-359f]", "[90.0f, -90.0f]"},
				{"[123456789d,45.5d]", "[192.0f, 45.5f]"},
				{"[I;390,80]", "[30.0f, 80.0f]"},
				{"[B;-111b,123b]", "[-111.0f, 90.0f]"},
				{"[L;900L,450L]", "[180.0f, 90.0f]"},
				{"[3f,'4']", "[0.0f, 0.0f]"},
				{"[71,20]", "[71.0f, 20.0f]"},
				{"[1f]", "[0.0f, 0.0f]"},
				{"[5f,-20f]", "[5.0f, -20.0f]"},
				{"{}", "[0.0f, 0.0f]"},
				{"[12f,-180f,99f]", "[12.0f, -90.0f]"},
			} {
				relReplies(t, d, "data modify entity "+sel+" Rotation set value "+tc.input, "commands.data.entity.modified")
				relData(t, d, get, tc.want)
			}
			relReplies(t, d, "data remove entity "+sel+" Rotation", "commands.data.entity.modified")
			relData(t, d, get, "[0.0f, 0.0f]")
		}
	})
}
