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
)

func TestWindChargeDispenserParity(t *testing.T) {
	withWindCoverServers(t, func(t *testing.T, d *respawnBlockDriver) {
		d.require("tp @s 4.5 132 4.5", "commands.teleport.success.location.single")
		// The common stand has a bedrock floor. Clear the downward exit.
		d.require("setblock 8 131 8 air", "commands.setblock.success")
		c := &combatClock{t: t, peer: d.client, age: d.frozenAge, extra: []int32{server.IDPlayEntityMotion, 0x87, 0x24}}
		c.advance(10)
		const shot = "@e[type=wind_charge,limit=1]"
		directions := [...]struct {
			name string
			v    [3]float64
		}{
			{"down", [3]float64{0, -1, 0}}, {"up", [3]float64{0, 1, 0}}, {"north", [3]float64{0, 0, -1}},
			{"south", [3]float64{0, 0, 1}}, {"west", [3]float64{-1, 0, 0}}, {"east", [3]float64{1, 0, 0}},
		}
		for i := range 18 {
			face := i % len(directions)
			dir, axis := directions[face].name, directions[face].v
			d.command("setblock 8 132 8 air")
			d.require("setblock 8 132 8 dispenser[facing="+dir+"]", "commands.setblock.success")
			d.command("item replace block 8 132 8 container.0 with minecraft:wind_charge 3")
			pow := "8 131 8"
			if dir == "down" {
				pow = "8 133 8"
			}
			blocked := i >= 12
			exit := fmt.Sprintf("%d %d %d", 8+int(axis[0]), 132+int(axis[1]), 8+int(axis[2]))
			if blocked {
				d.require("setblock "+exit+" stone", "commands.setblock.success")
			}
			var burst explodePkt
			var sp dfSpawn
			var events []string
			var tail []byte
			c.observe = func(q conformance.Packet) {
				r := protocol.NewPacketReader(q.Data)
				switch q.ID {
				case server.IDPlaySpawnEntity:
					got, ok := dfDecodeSpawn(q.Data)
					if !ok || got.typ != mustEType(t, "wind_charge") || got.eid <= 0 || sp.eid != 0 {
						t.Fatalf("trial %d spawn %+v", i, got)
					}
					sp = got
					_, _ = r.VarInt()
					_, _ = r.UUID()
					_, _ = r.VarInt()
					_, _ = r.Read(24)
					tail, _ = r.Read(r.Remaining())
					events = append(events, "spawn")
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
						if id == sp.eid {
							events = append(events, "remove")
						}
					}
				case 0x24:
					burst = decodeExplode(t, q.Data)
					events = append(events, "burst")
				case server.IDPlayLevelEvent:
					events = append(events, fmt.Sprintf("event%x", q.Data))
				case server.IDPlayEntityMotion, 0x87, server.IDPlayEntityMetadata:
					id, _ := r.VarInt()
					if sp.eid != 0 && id == sp.eid {
						rest, _ := r.Read(r.Remaining())
						events = append(events, fmt.Sprintf("%x-%x", q.ID, rest))
					}
				}
			}
			c.command("setblock "+pow+" redstone_block", "commands.setblock.success")
			c.advance(3)
			if len(events) != 0 || !d.matches("if items block 8 132 8 container.0 minecraft:wind_charge[count=3]") || !d.matches("unless entity "+shot) {
				t.Fatalf("%d %s early launch %v", i, dir, events)
			}
			c.advance(1)
			c.now()
			at := [3]float64{8.5 + axis[0], 132.5 + axis[1], 8.5 + axis[2]}
			// Both events carry the dispenser's packed block position.
			want := fmt.Sprintf("spawn event0000041b00000200000080840000000000 event000007d00000020000008084%08x00", face)
			if blocked {
				want += " burst remove"
				c.now()
				if sp.eid == 0 || sp.data != 0 || [3]float64{sp.x, sp.y, sp.z} != at || strings.Join(events, " ") != want || burst.radius != 1.2 || !d.matches("unless entity "+shot) || !d.matches("if items block 8 132 8 container.0 minecraft:wind_charge[count=2]") {
					t.Fatalf("%s blocked launch %+v %v radius %g", dir, sp, events, burst.radius)
				}
				// Starting inside the stone puts the contact 1/1000 of the
				// velocity from the spawn, then a quarter block back along the exit.
				x, y, z, err := protocol.NewPacketReader(tail).ReadLpVec3()
				if err != nil {
					t.Fatal(err)
				}
				for j, v := range [3]float64{x, y, z} {
					center := []float64{burst.x, burst.y, burst.z}[j]
					// The packed velocity has scale 1 or 2. Allow half a step.
					if math.Abs(v-axis[j]) > .115 || math.Abs(center-(at[j]+.001*v-.25*axis[j])) > .001/16383+1e-12 {
						t.Fatalf("%s axis %d burst %g for velocity %g", dir, j, center, v)
					}
				}
			} else {
				id := d.entityField(shot, "UUID")
				if sp.eid == 0 || sp.data != 0 || sp.headYaw != 0 || [3]float64{sp.x, sp.y, sp.z} != at || sp.uuid == [16]byte{} || id != uuidIntArray(sp.uuid) {
					t.Fatalf("%d %s pairing %+v want %v uuid %q want %q data %s", i, dir, sp, at, id, uuidIntArray(sp.uuid), d.entityField(shot, "Motion"))
				}
				v := parseMotionBB(t, d.entityField(shot, "Motion"))
				for j, delta := range v {
					if !(math.Abs(delta-axis[j]) <= .11485000000000001) {
						t.Fatalf("%d %s velocity %v", i, dir, v)
					}
				}
				wantTail := append(lpVec3(v[0], v[1], v[2]), sp.pitch, sp.yaw, 0, 0)
				if !bytes.Equal(tail, wantTail) {
					t.Fatalf("%d %s velocity %v packet %x want %x", i, dir, v, tail, wantTail)
				}
				// A quantized angle covers one 360/256 degree interval. Allow
				// the launcher's angle approximation at the interval endpoints.
				for j, a := range []float64{math.Atan2(v[0], v[2]), math.Atan2(v[1], math.Hypot(v[0], v[2]))} {
					got := []byte{sp.yaw, sp.pitch}[j]
					degrees := a * 180 / math.Pi
					if got != byte(int(math.Floor((degrees-.001)*256/360))) && got != byte(int(math.Floor((degrees+.001)*256/360))) {
						t.Fatalf("%d %s angle %d got %d for %g", i, dir, j, got, degrees)
					}
				}
				if !d.matches("if items block 8 132 8 container.0 minecraft:wind_charge[count=2]") || !d.matches("unless data entity "+shot+" Owner") {
					t.Fatalf("%d %s cost or shooter", i, dir)
				}
				for tick := 1; tick <= 2; tick++ {
					if tick == 2 {
						c.advance(1)
						c.now()
					}
					for j, a := range v {
						at[j] += a
					}
					pos := parseMotionBB(t, d.entityField(shot, "Pos"))
					if pos != at || parseMotionBB(t, d.entityField(shot, "Motion")) != v || d.entityField(shot, "acceleration_power") != "0.0d" || d.entityField(shot, "HasBeenShot") != "1b" || d.entityField(shot, "LeftOwner") != "1b" {
						t.Fatalf("%d %s tick %d got %v want %v at velocity %v", i, dir, tick, pos, at, v)
					}
				}
				if strings.Join(events, " ") != want {
					t.Fatalf("%d %s sequence %v want %s", i, dir, events, want)
				}
			}
			c.observe = nil
			if blocked {
				d.require("setblock "+exit+" air", "commands.setblock.success")
			} else {
				d.require("kill "+shot, "commands.kill.success.single")
			}
			d.require("setblock "+pow+" air", "commands.setblock.success")
			d.command("item replace block 8 132 8 container.0 with air")
			c.advance(2)
		}
	})
}
