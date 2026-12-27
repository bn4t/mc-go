//go:build blackbox

package blackbox

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// The wire references a live entity by number, while the saved owner
// can refer to a currently missing entity. Check both before flight.
func TestWindChargeLaunchParity(t *testing.T) {
	withWindCoverServers(t, func(t *testing.T, d *respawnBlockDriver) {
		p := d.client
		d.require("tp @s 10.5 132 10.5 0 0", "commands.teleport.success.location.single")
		const victim = "@e[tag=windPig,limit=1]"
		mob := d.summonTracked("pig", "10.5 132 14.5", "{Tags:[windPig],NoAI:1b,NoGravity:1b,Silent:1b}")
		user, other := d.entityField("@s", "UUID"), d.entityField(victim, "UUID")
		const absent = "[I;7,8,9,10]"
		if user == other || !strings.HasPrefix(user, "[I;") || !strings.HasPrefix(other, "[I;") {
			t.Fatalf("owners %q %q", user, other)
		}
		for _, kind := range []string{"wind_charge", "breeze_wind_charge"} {
			typ, ok := server.EntityTypeID(kind)
			if !ok {
				t.Fatal(kind)
			}
			for i, c := range []struct {
				owner, extra       string
				x, z, v, y         float64
				velocity           string
				source             int32
				stored             string
				left, fired, after bool
			}{
				{user, "", 10.5, 10.5, .200067, 132.65, "69667ffefffe", p.EntityID, user, false, false, false},
				{user, ",LeftOwner:1b", 10.5, 10.5, .200067, 132.65, "69667ffefffe", p.EntityID, user, true, false, true},
				{user, ",HasBeenShot:1b", 10.5, 10.5, .200067, 132.65, "69667ffefffe", p.EntityID, user, false, true, false},
				{other, "", 10.5, 14.5, .200067, 132.65, "69667ffefffe", mob, other, false, false, false},
				{absent, "", 10.5, 10.5, .200067, 132.65, "69667ffefffe", 0, absent, false, false, true},
				{"", "", 10.5, 10.5, .200067, 132.65, "69667ffefffe", 0, "none", false, false, true},
				{user, "", 10.5, 10.5, 1.4562, 132.65, "ba747ffeffff", p.EntityID, user, false, false, false},
				{user, "", 10.5, 10.5, 1.4563, 132.65, "c2747ffeffff", p.EntityID, user, false, false, true},
				{other, "", 10.5, 14.5, 1.6062, 132.65, "229b7ffeffff", mob, other, false, false, false},
				{other, "", 10.5, 14.5, 1.6063, 132.65, "2a9b7ffeffff", mob, other, false, false, true},
				{user, "", 11.98, 10.5, -.35, 132.65, "c94c7ffefffd", p.EntityID, user, false, false, false},
				{user, "", 12.1, 10.5, -.35, 132.65, "c94c7ffefffd", p.EntityID, user, false, false, false},
				{user, "", 12.1, 10.5, -.05, 132.65, "61e67ffefffd", p.EntityID, user, false, false, true},
				{user, ",LeftOwner:1,HasBeenShot:1", 10.5, 10.5, 0, 132.65, "00", p.EntityID, user, true, true, true},
				{user, ",LeftOwner:2b,HasBeenShot:2b", 10.5, 10.5, 0, 132.65, "00", p.EntityID, user, true, true, true},
				{user, ",LeftOwner:0.5d,HasBeenShot:-1d", 10.5, 10.5, 0, 132.65, "00", p.EntityID, user, false, true, false},
				{"[1,2,3,4]", ",LeftOwner:\"true\",HasBeenShot:\"false\"", 10.5, 10.5, 0, 132.65, "00", 0, "[I;1,2,3,4]", false, false, true},
				{"[I;1,2,3]", "", 10.5, 10.5, 0, 132.65, "00", 0, "none", false, false, true},
				{user, "", 10.5, 10.5, 6.12345, 132.65, "d7bf7ffeffff01", p.EntityID, user, false, false, true},
				{user, "", 10.5, 10.5, -6.67891, 132.65, "7f177ffefffc01", p.EntityID, user, false, false, true},
				{user, "", 10.5, 10.5, .000061, 132.65, "01007ffefffe", p.EntityID, user, false, false, false},
				{user, "", 10.5, 10.5, .000024, 132.65, "00", p.EntityID, user, false, false, false},
				{user, "", 11.956250011920929, 10.5, 0, 132.65, "00", p.EntityID, user, false, false, true},
				{user, "", 11.956250011920928, 10.5, 0, 132.65, "00", p.EntityID, user, false, false, false},
				{user, "", 11.95625, 10.5, 0, 132.65, "00", p.EntityID, user, false, false, false},
				{other, "", 12.106249988079071, 14.5, 0, 132.65, "00", mob, other, false, false, true},
				{other, "", 12.10624998807907, 14.5, 0, 132.65, "00", mob, other, false, false, false},
				{user, "", 10.5, 10.5, 0, 134.7999, "00", p.EntityID, user, false, false, false},
				{user, "", 10.5, 10.5, 0, 134.8, "00", p.EntityID, user, false, false, false},
				{user, "", 10.5, 10.5, 0, 134.8001, "00", p.EntityID, user, false, false, false},
				{user, "", 10.5, 10.5, 0, 134.9499, "00", p.EntityID, user, false, false, false},
				{user, "", 10.5, 10.5, 0, 134.95, "00", p.EntityID, user, false, false, true},
				{user, "", 10.5, 10.5, 0, 134.9501, "00", p.EntityID, user, false, false, true},
				{user, "", 10.5, 10.5, 0, 135.0, "00", p.EntityID, user, false, false, true},
				{"[I;1,2,3,4,5]", "", 10.5, 10.5, 0, 132.65, "00", 0, "[I;1,2,3,4]", false, false, true},
				{"[1d,2d,3d,4d]", "", 10.5, 10.5, 0, 132.65, "00", 0, "[I;1,2,3,4]", false, false, true},
				{"[B;1b,-2b,3b,4b]", "", 10.5, 10.5, 0, 132.65, "00", 0, "[I;1,-2,3,4]", false, false, true},
				{"[L;1L,2L,3L,4L]", "", 10.5, 10.5, 0, 132.65, "00", 0, "[I;1,2,3,4]", false, false, true},
				{"\"00000001-0000-0002-0000-000300000004\"", "", 10.5, 10.5, 0, 132.65, "00", 0, "none", false, false, true},
				{"{UUID:[I;1,2,3,4]}", "", 10.5, 10.5, 0, 132.65, "00", 0, "none", false, false, true},
				{"[I;0,0,0,0]", ",LeftOwner:256,HasBeenShot:256", 10.5, 10.5, 0, 132.65, "00", 0, "[I;0,0,0,0]", false, false, true},
				{user, ",LeftOwner:-0.25d,HasBeenShot:-0.25d", 10.5, 10.5, 0, 132.65, "00", p.EntityID, user, true, true, true},
				{user, ",LeftOwner:257.5d,HasBeenShot:257.5d", 10.5, 10.5, 0, 132.65, "00", p.EntityID, user, true, true, true},
				{user, "", 10.5, 10.5, 1.456250011920929, 132.65, "c2747ffeffff", p.EntityID, user, false, false, true},
				{user, "", 10.5, 10.5, -1.456250011920929, 132.65, "328b7ffefffc", p.EntityID, user, false, false, true},
				{user, "", 10.5, 10.5, -1.45625, 132.65, "328b7ffefffc", p.EntityID, user, false, false, false},
			} {
				const shot = "@e[tag=windFlight,limit=1]"
				extra := c.extra
				if c.owner != "" {
					extra += ",Owner:" + c.owner
				}
				data := fmt.Sprintf("{Tags:[windFlight],Motion:[%gd,0d,0d],acceleration_power:0d%s}", c.v, extra)
				if err := p.Command(fmt.Sprintf("summon %s %g %g %g %s", kind, c.x, c.y, c.z, data)); err != nil {
					t.Fatal(err)
				}
				waitNoteUsePacket(t, d.ctx, p, kind, func(q conformance.Packet) bool {
					if q.ID != server.IDPlaySpawnEntity {
						return false
					}
					r := protocol.NewPacketReader(q.Data)
					_, _ = r.VarInt()
					_, _ = r.UUID()
					id, err := r.VarInt()
					if err != nil || id != typ {
						return false
					}
					motion, err := hex.DecodeString(c.velocity)
					if err != nil {
						t.Fatal(err)
					}
					var b protocol.Buffer
					b.Double(c.x)
					b.Double(c.y)
					b.Double(c.z)
					b.Raw(motion)
					b.Raw([]byte{0, 0, 0})
					b.VarInt(c.source)
					got, err := r.Read(r.Remaining())
					if err != nil || !bytes.Equal(got, b.Bytes()) {
						t.Fatalf("%s trial %d launch %x want %x", kind, i, got, b.Bytes())
					}
					return true
				})
				state := func(x float64, left, fired bool) {
					t.Helper()
					wantLeft, wantFired := "none", "0b"
					if left {
						wantLeft = "1b"
					}
					if fired {
						wantFired = "1b"
					}
					for _, field := range []struct{ key, want string }{{"Owner", c.stored}, {"LeftOwner", wantLeft}, {"HasBeenShot", wantFired}} {
						if got := d.entityField(shot, field.key); got != field.want {
							t.Fatalf("%s trial %d %s %q want %q", kind, i, field.key, got, field.want)
						}
					}
					if pos := windEntityDataVector(t, d.movingBorderDriver, shot, "Pos"); pos != [3]float64{x, c.y, c.z} {
						t.Fatalf("%s trial %d pos %v want X %g", kind, i, pos, x)
					}
				}
				state(c.x, c.left, c.fired)
				d.step(d.frozenAge, 1)
				d.frozenAge++
				state(c.x+c.v, c.after, true)
				d.require("kill "+shot, "commands.kill.success.single")
			}
		}
	})
}

// Check a live change independently of the owner specified at summon.
func TestWindChargeOwnerEditParity(t *testing.T) {
	withWindCoverServers(t, func(t *testing.T, d *respawnBlockDriver) {
		const pig = "@e[tag=editPig,limit=1]"
		d.summonTracked("pig", "8.5 132 10.5", "{Tags:[editPig],NoAI:1b,NoGravity:1b,Silent:1b}")
		user, other := d.entityField("@s", "UUID"), d.entityField(pig, "UUID")
		if user == other || !strings.HasPrefix(user, "[I;") || !strings.HasPrefix(other, "[I;") {
			t.Fatal(user, other)
		}
		for _, kind := range []string{"wind_charge", "breeze_wind_charge"} {
			const shot = "@e[tag=editWind,limit=1]"
			d.summonTracked(kind, "8.5 132.55 10.5", "{Tags:[editWind],acceleration_power:0d,Owner:"+user+"}")
			check := func(owner, left, fired string) {
				t.Helper()
				got := [3]string{d.entityField(shot, "Owner"), d.entityField(shot, "LeftOwner"), d.entityField(shot, "HasBeenShot")}
				if got != [3]string{owner, left, fired} {
					t.Fatalf("%s got %v want %s/%s/%s", kind, got, owner, left, fired)
				}
			}
			const changed = "commands.data.entity.modified"
			check(user, "none", "0b")
			d.require("data modify entity "+shot+" Owner set from entity "+pig+" UUID", changed)
			check(other, "none", "0b")
			d.step(d.frozenAge, 1)
			d.frozenAge++
			check(other, "none", "1b")
			d.require("data merge entity "+shot+" {LeftOwner:1b,HasBeenShot:0b}", changed)
			check(other, "1b", "0b")
			d.require("data remove entity "+shot+" Owner", changed)
			check("none", "1b", "0b")
			d.require("data remove entity "+shot+" LeftOwner", changed)
			check("none", "none", "0b")
			d.require("data merge entity "+shot+" {Owner:[I;1,-9,3,11]}", changed)
			check("[I;1,-9,3,11]", "none", "0b")
			d.step(d.frozenAge, 1)
			d.frozenAge++
			check("[I;1,-9,3,11]", "1b", "1b")
			d.require("kill "+shot, "commands.kill.success.single")
		}
	})
}

// Starting with a suspended stationary player isolates the vertical
// owner range. These values straddle the two faces by about 1e-11.
func TestWindChargeOwnerHeightParity(t *testing.T) {
	withWindCoverServers(t, func(t *testing.T, d *respawnBlockDriver) {
		d.require("attribute @s gravity base set 0", "commands.attribute.base_value.set.success")
		d.require("tp @s 10.5 140 10.5 0 0", "commands.teleport.success.location.single")
		owner := d.entityField("@s", "UUID")
		if !strings.HasPrefix(owner, "[I;") {
			t.Fatal(owner)
		}
		for _, kind := range []string{"wind_charge", "breeze_wind_charge"} {
			for _, row := range []struct {
				height float64
				left   string
			}{
				{138.83750000595046, "1b"}, {138.83750000596046, "1b"}, {138.83750000597047, "none"},
				{142.94999995826674, "none"}, {142.94999995827675, "1b"}, {142.94999995828675, "1b"},
			} {
				const shot = "@e[tag=windHeight,limit=1]"
				d.summonTracked(kind, fmt.Sprintf("10.5 %g 10.5", row.height), "{Tags:[windHeight],Owner:"+owner+",acceleration_power:0d}")
				d.step(d.frozenAge, 1)
				d.frozenAge++
				if got := d.entityField(shot, "LeftOwner"); got != row.left || d.entityField(shot, "HasBeenShot") != "1b" || d.entityField(shot, "Owner") != owner {
					t.Errorf("%s at %.17g LeftOwner %s want %s", kind, row.height, got, row.left)
				}
				d.require("kill "+shot, "commands.kill.success.single")
			}
		}
	})
}
