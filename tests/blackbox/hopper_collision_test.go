//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestHopperCollisionParity(t *testing.T) {
	var reference []string
	runInitiallyFrozen(t, "RimProbe", func(m *entityReachProbe) {
		t := m.t
		prepareBookMenu(m)
		var rows []string
		type ray struct {
			label               string
			x, y, z, dx, dy, dz float64
		}
		var rays []ray
		for _, x := range []float64{.125, .24999, .25, .25001, .5, .75, .75001, .875} {
			rays = append(rays, ray{fmt.Sprintf("drop-%g", x), x, 1.25, .5, 0, -1.25, 0})
		}
		// The bowl and rim have the same top on every facing.
		drops := len(rays)
		for _, x := range []float64{0, .125, .12501, .24999, .25, .25001, .375, .5, .75, .875, 1} {
			rays = append(rays, ray{fmt.Sprintf("under-%g", x), x, -.5, .5, 0, 1.25, 0})
		}
		for _, y := range []float64{0, .125, .25, .375, .5, .625} {
			rays = append(rays,
				ray{fmt.Sprintf("east-%g", y), -.25, y, .5, 1.5, 0, 0},
				ray{fmt.Sprintf("west-%g", y), 1.25, y, .5, -1.5, 0, 0},
				ray{fmt.Sprintf("north-%g", y), .5, y, 1.25, 0, 0, -1.5},
				ray{fmt.Sprintf("south-%g", y), .5, y, -.25, 0, 0, 1.5},
			)
		}
		rays = append(rays,
			ray{"side-low", -.25, .25, .125, 1.5, 0, 0},
			ray{"side-mid", -.25, .25, .1875, 1.5, 0, 0},
			ray{"side-high", -.25, .5, .1875, 1.5, 0, 0},
			ray{"corner", .05, -.5, .05, 0, 1.25, 0},
			ray{"center-front", .5, -.5, .125, 0, 1.25, 0},
			ray{"center-back", .5, -.5, .875, 0, 1.25, 0},
		)
		type sample struct {
			label string
			id    int32
			pos   [3]int32
		}
		var samples []sample
		typ, ok := server.EntityTypeID("item")
		if !ok {
			t.Fatal("missing item entity type")
		}
		// One body per station. The hopper cooldown spans the measured tick
		// so that collection cannot hide a collision error.
		for _, face := range []string{"down", "north", "east", "west", "south"} {
			for j, r := range rays {
				if face != "down" && j < drops {
					continue
				}
				i := len(samples)
				p := [3]int32{int32(2 + (i%5)*3), int32(169 + (i/25)*4), int32(2 + (i/5%5)*3)}
				movingBorderReply(t, m.command(fmt.Sprintf("setblock %d %d %d hopper[facing=%s]{TransferCooldown:24}", p[0], p[1], p[2], face)), "commands.setblock.success")
				x, y, z := float64(p[0])+r.x, float64(p[1])+r.y, float64(p[2])+r.z
				cmd := fmt.Sprintf("summon item %.9f %.9f %.9f {NoGravity:1b,PickupDelay:32767s,Motion:[%gd,%gd,%gd],Item:{id:'stone',count:3}}", x, y, z, r.dx, r.dy, r.dz)
				if err := m.client.Command(cmd); err != nil {
					t.Fatal(err)
				}
				var id int32
				waitNoteUsePacket(t, m.ctx, m.client, "collision body", func(packet conformance.Packet) bool {
					if packet.ID != server.IDPlaySpawnEntity {
						return false
					}
					a, ok := fwDecodeSpawn(fwPkt{id: packet.ID, data: packet.Data})
					if !ok || a.typ != typ {
						return false
					}
					id = a.eid
					return true
				})
				v := m.query(id, nil)
				if fmt.Sprint(v["Pos"]) != fmt.Sprintf("{6 [%g %g %g]}", x, y, z) || fmt.Sprint(v["Motion"]) != fmt.Sprintf("{6 [%g %g %g]}", r.dx, r.dy, r.dz) {
					t.Fatalf("bad initial ray %s %s %v %v", face, r.label, v["Pos"], v["Motion"])
				}
				if !m.witness(fmt.Sprintf("if block %d %d %d hopper[facing=%s]", p[0], p[1], p[2], face)) {
					t.Fatalf("missing %s hopper", face)
				}
				samples = append(samples, sample{face + "-" + r.label, id, p})
			}
		}
		stepColdAllayHeld(t, m.movingBorderDriver, 1, func(conformance.Packet) {})
		for _, p := range samples {
			h := editorBlockTag(m, p.pos, nil)
			v := m.query(p.id, nil)
			row := fmt.Sprintf("%s %v %v %v %v %v %v", p.label, h["TransferCooldown"], h["Items"], v["Age"], v["Pos"], v["Motion"], v["OnGround"])
			if reference != nil && row != reference[len(rows)] {
				t.Fatalf("got %s\nwant %s", row, reference[len(rows)])
			}
			rows = append(rows, row)
		}
		checkHiveRows(t, "hopper contacts", rows, "3c6ecc49aaf48f177003c546bcbe10ca6ee4d5e9f02b677fe7ef3c0e3fe7ebfd")
		reference = rows
	})
}
