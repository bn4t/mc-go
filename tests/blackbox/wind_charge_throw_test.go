//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"math"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// Use the velocity reported by each randomized shot to check its
// pairing bytes and the first tick of flight independently.
func TestWindChargeThrowParity(t *testing.T) {
	withWindCoverServers(t, func(t *testing.T, d *respawnBlockDriver) {
		p := d.client
		d.require("gamemode survival", "commands.gamemode.success.self")
		d.require("attribute @s gravity base set 0", "commands.attribute.base_value.set.success")
		d.step(d.frozenAge, 68)
		d.frozenAge += 68
		user := d.entityField("@s", "UUID")
		const shot = "@e[type=wind_charge,limit=1]"
		type shotCase struct {
			scale      float64
			yaw, pitch float32
			hand       int32
			pose       string
			frames     int
			clears     bool
		}
		cases := []shotCase{
			{1, 0, 0, 0, "stand", 0, true},
			{1, -90, 0, 1, "stand", 0, true},
			{.5, 0, -45, 0, "stand", 0, false},
			{1.5, 90, -20, 1, "stand", 0, false},
			{2, 175, -45, 0, "stand", 0, false},
			{1, 0, -90, 1, "stand", 0, true},
			{1.25, -45, -30, 0, "stand", 0, false},
			{1, 67, 0, 1, "stand", 0, false},
			{1, -90, 0, 0, "crouch", 0, true},
			{2, 180, 0, 1, "crouch", 0, false},
			{.75, 0, -15, 1, "crouch", 0, true},
			{1.25, 45, -30, 0, "crouch", 0, false},
		}
		for hand, mode := range []string{"air", "ground"} {
			for n := range 3 {
				cases = append(cases, shotCase{1, 0, 0, int32(hand), mode, n, n == 2})
			}
			// Aim along +X in the use packet after teleporting facing +Z.
			cases = append(cases, shotCase{1, -90, 0, int32(hand), mode, 0, true})
		}
		for i, c := range cases {
			moving := c.pose == "air" || c.pose == "ground"
			facing := c.yaw
			if moving {
				facing = 0
			}
			d.require(fmt.Sprintf("attribute @s scale base set %g", c.scale), "commands.attribute.base_value.set.success")
			d.require(fmt.Sprintf("tp @s 8.5 132 8.5 %g %g", facing, c.pitch), "commands.teleport.success.location.single")
			eye := float32(1.62)
			var flags byte
			if c.pose == "crouch" {
				eye = 1.27
				flags = 0x20
			}
			sendChatWirePacket(t, p, server.IDPlayPlayerInputSB, []byte{flags})
			hand := []string{"mainhand", "offhand"}[c.hand]
			d.command("item replace entity @s weapon." + hand + " with minecraft:wind_charge 3")
			d.step(d.frozenAge, 3)
			d.frozenAge += 3
			wantPos := [3]float64{8.5, 132 + float64(eye*float32(c.scale)), 8.5}
			var carry [3]float64
			if moving {
				// The first client tick end retains the last accepted move.
				// The next one with no new movement clears it.
				var move protocol.Buffer
				move.Double(8.75)
				move.Double(132.25)
				move.Double(8.375)
				if c.pose == "ground" {
					move.Byte(1)
				} else {
					move.Byte(0)
				}
				sendChatWirePacket(t, p, server.IDPlayMovePosSB, move.Bytes())
				wantPos = [3]float64{8.75, 132.25 + float64(eye), 8.375}
				carry = [3]float64{.25, .25, -.125}
				if c.pose == "ground" {
					carry[1] = 0
				}
				for range c.frames {
					sendChatWirePacket(t, p, server.IDPlayClientTickEndSB, nil)
				}
				if c.frames == 2 {
					carry = [3]float64{}
				}
			}
			var body protocol.Buffer
			seq := int32(i + 1)
			body.VarInt(c.hand)
			body.VarInt(seq)
			body.Float(c.yaw)
			body.Float(c.pitch)
			sendChatWirePacket(t, p, server.IDPlayUseItemSB, body.Bytes())
			var sp dfSpawn
			var events []string
			var packet []byte
			done := false
			observe := func(q conformance.Packet) {
				r := protocol.NewPacketReader(q.Data)
				switch q.ID {
				case server.IDPlaySpawnEntity:
					got, ok := dfDecodeSpawn(q.Data)
					if !ok || got.typ != mustEType(t, "wind_charge") || got.eid <= 0 || sp.eid != 0 {
						t.Fatalf("shot %d unexpected spawn %+v", i, got)
					}
					sp = got
					_, _ = r.VarInt()
					_, _ = r.UUID()
					_, _ = r.VarInt()
					_, _ = r.Read(24)
					rest, _ := r.Read(r.Remaining())
					packet = rest
					events = append(events, "spawn")
				case server.IDPlayEntityMetadata:
					id, _ := r.VarInt()
					if sp.eid != 0 && id == sp.eid {
						rest, _ := r.Read(r.Remaining())
						events = append(events, fmt.Sprintf("meta%x", rest))
					}
				case server.LatestVersion().IDs.PlayCooldown:
					id, a := r.String()
					ticks, b := r.VarInt()
					if a != nil || b != nil || r.Remaining() != 0 {
						t.Fatalf("bad cooldown %x", q.Data)
					}
					events = append(events, fmt.Sprintf("%s=%d", id, ticks))
					done = ticks == 0
				case server.IDPlayBlockChangedAck:
					v, err := r.VarInt()
					if err != nil || r.Remaining() != 0 {
						t.Fatalf("bad ack %x", q.Data)
					}
					events = append(events, fmt.Sprintf("ack%t", v == seq))
				case server.LatestVersion().IDs.PlayContainerContent:
					menu, a := r.VarInt()
					_, b := r.VarInt()
					count, err := r.VarInt()
					if a != nil || b != nil || err != nil || menu != 0 || count != 46 {
						t.Fatalf("shot %d inventory %x", i, q.Data)
					}
					for j := 0; j < 46; j++ {
						it, err := readSlotBB(r)
						if err != nil {
							t.Fatal(err)
						}
						if j == []int{36, 45}[c.hand] && (it.ID != world.ItemIDs["wind_charge"] || it.Count != 2) {
							t.Fatalf("shot %d slot %d %+v", i, j, it)
						}
					}
					cursor, err := r.VarInt()
					if cursor != 0 || err != nil || r.Remaining() != 0 {
						t.Fatalf("shot %d cursor %x", i, q.Data)
					}
					events = append(events, "inventory")
				}
			}
			waitNoteUsePacket(t, d.ctx, p, "wind held", func(q conformance.Packet) bool { observe(q); return done })
			if strings.Join(events, " ") != "spawn minecraft:wind_charge=10 inventory acktrue minecraft:wind_charge=0" {
				t.Fatalf("shot %d sequence %v", i, events)
			}
			if [3]float64{sp.x, sp.y, sp.z} != wantPos || sp.data != p.EntityID || sp.uuid == [16]byte{} || d.entityField(shot, "UUID") != uuidIntArray(sp.uuid) || user == "none" || d.entityField(shot, "Owner") != user {
				t.Fatalf("shot %d pairing %+v at %v for %s", i, sp, wantPos, user)
			}
			vel := parseMotionBB(t, d.entityField(shot, "Motion"))
			yaw, pitch := float64(c.yaw)*math.Pi/180, float64(c.pitch)*math.Pi/180
			aim := [3]float64{-math.Sin(yaw) * math.Cos(pitch), -math.Sin(pitch), math.Cos(yaw) * math.Cos(pitch)}
			shotVelocity := vel
			for axis := range shotVelocity {
				shotVelocity[axis] -= carry[axis]
			}
			for axis, v := range shotVelocity {
				// Include the look vector's float angle quantization.
				if !(math.Abs(v-aim[axis]*1.5) < .0261) {
					t.Fatalf("shot %d aim %v velocity %v", i, aim, vel)
				}
			}
			rot := playerRotationPairBB(d.entityField(shot, "Rotation"))
			if !(math.Abs(float64(rot[0])-math.Atan2(shotVelocity[0], shotVelocity[2])*180/math.Pi) < .001 && math.Abs(float64(rot[1])-math.Atan2(shotVelocity[1], math.Hypot(shotVelocity[0], shotVelocity[2]))*180/math.Pi) < .001) {
				t.Fatalf("shot %d rotation %v velocity %v", i, rot, shotVelocity)
			}
			angle := func(a float32) byte { return byte(int(math.Floor(float64(a * 256 / 360)))) }
			var suffix protocol.Buffer
			suffix.Raw(lpVec3(vel[0], vel[1], vel[2]))
			suffix.Byte(angle(rot[1]))
			suffix.Byte(angle(rot[0]))
			suffix.Byte(0)
			suffix.VarInt(p.EntityID)
			if !bytes.Equal(packet, suffix.Bytes()) {
				t.Fatalf("shot %d got %x want %x for %v %v", i, packet, suffix.Bytes(), vel, rot)
			}
			check := func(left, fired string) {
				t.Helper()
				pos := parseMotionBB(t, d.entityField(shot, "Pos"))
				motion := parseMotionBB(t, d.entityField(shot, "Motion"))
				if pos != wantPos || motion != vel {
					t.Fatalf("shot %d position %v velocity %v want %v %v", i, pos, motion, wantPos, vel)
				}
				for j, field := range []string{"LeftOwner", "HasBeenShot", "acceleration_power"} {
					want := []string{left, fired, "0.0d"}[j]
					if got := d.entityField(shot, field); got != want {
						t.Fatalf("shot %d %s got %s want %s", i, field, got, want)
					}
				}
			}
			check("none", "0b")
			d.step(d.frozenAge, 1)
			d.frozenAge++
			for axis, v := range vel {
				wantPos[axis] += v
			}
			left := "none"
			if c.clears {
				left = "1b"
			}
			check(left, "1b")
			d.require("kill "+shot, "commands.kill.success.single")
		}
	})
}
