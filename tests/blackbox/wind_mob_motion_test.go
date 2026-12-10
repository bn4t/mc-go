//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"math"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestWindChargeMobMotionParity(t *testing.T) {
	const player = "WindMotion"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(player)}, nil)
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			client := compactSaveOpen(t, ctx, endpoint.addr, 776, player)
			defer client.Close()
			d := &movingBorderDriver{t: t, ctx: ctx, client: client}
			if err := client.Command("tp @s 4.5 -60 8.5 0 0"); err != nil {
				t.Fatal(err)
			}
			waitReconfigurationPosition(t, ctx, client, [3]float64{4.5, -60, 8.5}, 0, 0)
			d.command("tick freeze")
			age := d.age()
			position := [3]float64{10.5, -60, 8.5}
			pigType, _ := server.EntityTypeID("pig")
			prior := [3]float64{0.2, 0.1, -0.15}
			var rest, center [3]float64
			for i, row := range []struct {
				label, snbt string
				motion      [3]float64
			}{
				{"zero", "0d,0d,0d", [3]float64{}},
				{"moving", "0.2d,0.1d,-0.15d", prior},
			} {
				selector := "@e[tag=WindMotion_" + row.label + ",limit=1]"
				movingBorderReply(t, d.command("summon minecraft:wind_charge 8.5 -60.2 8.5 {Motion:[0d,-0.2d,0d]}"), "commands.summon.success")
				pig := fmt.Sprintf(`summon minecraft:pig 10 -60 8.5 {NoAI:1b,NoGravity:1b,Tags:["WindMotion_%s"],Motion:[%s]}`, row.label, row.snbt)
				var pigID int32
				isPig := func(p conformance.Packet) bool {
					if p.ID != server.IDPlaySpawnEntity {
						return false
					}
					r := protocol.NewPacketReader(p.Data)
					id, e1 := r.VarInt()
					_, e2 := r.UUID()
					kind, e3 := r.VarInt()
					x, e4 := r.Double()
					y, e5 := r.Double()
					z, e6 := r.Double()
					if e1 != nil || e2 != nil || e3 != nil || e4 != nil || e5 != nil || e6 != nil || kind != pigType || [3]float64{x, y, z} != position {
						return false
					}
					pigID = id
					return true
				}
				summon := capturePlayCommand(t, client, pig, server.IDPlaySpawnEntity)
				movingBorderReply(t, summon, "commands.summon.success")
				for _, p := range summon {
					if isPig(p) {
						break
					}
				}
				if pigID == 0 {
					if _, err := client.WaitPacket(ctx, isPig); err != nil {
						t.Fatalf("%s pig did not enter tracking: %v", row.label, err)
					}
				}
				readVec := func(path string) [3]float64 { return windEntityDataVector(t, d, selector, path) }
				if pos, motion := readVec("Pos"), readVec("Motion"); pos != position || motion != row.motion {
					t.Fatalf("%s setup pos=%v motion=%v, want %v and %v", row.label, pos, motion, position, row.motion)
				}
				d.expectAge(age)

				const explodeID = 0x24
				var burst conformance.Packet
				var tracked [3]float64
				var gotMotion bool
				observe := func(p conformance.Packet) bool {
					switch p.ID {
					case explodeID:
						burst = p
					case server.IDPlayEntityMotion:
						r := protocol.NewPacketReader(p.Data)
						id, err := r.VarInt()
						if err == nil && id == pigID {
							x, y, z, ok := decodeLpVec3(r)
							if !ok || r.Remaining() != 0 {
								t.Fatalf("%s pig motion update is malformed: %x", row.label, p.Data)
							}
							tracked, gotMotion = [3]float64{x, y, z}, true
						}
					}
					return burst.ID == explodeID && gotMotion
				}
				for _, p := range capturePlayCommand(t, client, "tick step 1", explodeID, server.IDPlayEntityMotion) {
					observe(p)
				}
				if burst.ID != explodeID || !gotMotion {
					if _, err := client.WaitPacket(ctx, observe); err != nil {
						t.Fatalf("%s burst or motion for pig %d missing: %v", row.label, pigID, err)
					}
				}
				exploded := decodeExplode(t, burst.Data)
				if exploded.radius != 1.2 || exploded.hasKB {
					t.Fatalf("%s unexpected wind explosion: %+v", row.label, exploded)
				}
				age++
				d.expectAge(age)
				if pos := readVec("Pos"); pos != position {
					t.Fatalf("%s pig moved during burst: %v, want %v", row.label, pos, position)
				}
				got, at := readVec("Motion"), [3]float64{exploded.x, exploded.y, exploded.z}
				t.Logf("%s burst at %v left live motion %v and tracked motion %v", row.label, at, got, tracked)
				for axis := range got {
					if math.Abs(tracked[axis]-got[axis]) > 1.0/16383 {
						t.Errorf("tracked velocity axis %d = %g, want live velocity %g within LpVec3 precision", axis, tracked[axis], got[axis])
					}
				}
				if i == 0 {
					if got[0] <= 0 || got[1] <= 0 || got[2] != 0 {
						t.Fatalf("unexpected stationary pig impulse: %v", got)
					}
					rest, center = got, at
					movingBorderReply(t, d.command("kill "+selector), "commands.kill.success.single")
					continue
				}
				if at != center {
					t.Fatalf("burst centers differ within fixture: %v and %v", center, at)
				}
				for axis, want := range prior {
					if delta := got[axis] - rest[axis]; math.Abs(delta-want) > 1e-12 {
						t.Errorf("retained velocity axis %d = %g, want %g (moving %v, stationary %v)", axis, delta, want, got, rest)
					}
				}
			}
		})
	}
}

func windEntityDataVector(t *testing.T, d *movingBorderDriver, selector, path string) [3]float64 {
	t.Helper()
	args := movingBorderReply(t, d.command("data get entity "+selector+" "+path), "commands.data.entity.query")
	if len(args) != 2 {
		t.Fatalf("unexpected %s %s receipt: %#v", selector, path, args)
	}
	value := playerRotationTextBB(args[1])
	reader := &snbtReader{s: value}
	list, ok := reader.value().([]any)
	if !ok || reader.truncated || len(list) != 3 {
		t.Fatalf("%s %s is not a vector: %q", selector, path, value)
	}
	var vec [3]float64
	for axis, part := range list {
		var ok bool
		vec[axis], ok = part.(float64)
		if !ok || math.IsNaN(vec[axis]) || math.IsInf(vec[axis], 0) {
			t.Fatalf("invalid %s %s component %d: %#v", selector, path, axis, part)
		}
	}
	return vec
}
