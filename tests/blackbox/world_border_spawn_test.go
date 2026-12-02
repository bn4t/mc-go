//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func readBorderAdjustedJoinSpawn(t *testing.T, client *conformance.PlayClient) [3]float64 {
	t.Helper()
	var pos [3]float64
	var sawPosition, sawSuggestion bool
	for _, p := range client.InitialPackets() {
		switch p.ID {
		case server.IDPlaySyncPos:
			if sawPosition {
				continue
			}
			r := protocol.NewPacketReader(p.Data)
			if _, err := r.VarInt(); err != nil {
				t.Fatal(err)
			}
			for axis := range pos {
				coord, err := r.Double()
				if err != nil {
					t.Fatal(err)
				}
				pos[axis] = coord
			}
			if _, err := r.Read(32); err != nil { // velocity and rotation
				t.Fatal(err)
			}
			flags, err := r.Int()
			if err != nil || flags != 0 || r.Remaining() != 0 {
				t.Fatalf("malformed absolute initial position %x", p.Data)
			}
			sawPosition = true
		case server.IDPlayDefaultSpawn:
			r := protocol.NewPacketReader(p.Data)
			dim, dimErr := r.String()
			x, y, z, posErr := r.Position()
			_, rotationErr := r.Read(8)
			if dimErr != nil || posErr != nil || rotationErr != nil || r.Remaining() != 0 || dim != "minecraft:overworld" || x != 0 || y != -45 || z != 0 {
				t.Fatalf("default spawn packet %x did not carry the input suggestion in Overworld", p.Data)
			}
			sawSuggestion = true
		}
	}
	if !sawPosition || !sawSuggestion {
		t.Fatalf("join position received=%t, default spawn suggestion received=%t", sawPosition, sawSuggestion)
	}
	return pos
}

// TestWorldBorderAdjustedSpawnParity gives the candidate search exactly one
// dry column at a time. The border decides whether the search can reach it.
func TestWorldBorderAdjustedSpawnParity(t *testing.T) {
	jar := blackboxJar(t)
	const driverName = "SpawnBorderOp"
	run := func(t *testing.T, addr string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		client := compactSaveOpen(t, ctx, addr, 776, driverName)
		defer client.Close()
		d := movingBorderDriver{t: t, ctx: ctx, client: client}
		receipt := func(command, key string) []any {
			t.Helper()
			return movingBorderReply(t, d.command(command), key)
		}
		predicate := func(condition, token string) {
			t.Helper()
			for _, p := range d.command("execute " + condition + ` run tellraw @s "` + token + `"`) {
				if compactSaveLiteralToken(p, token) {
					return
				}
			}
			t.Fatalf("missing predicate receipt for %s", condition)
		}
		receipt("tick freeze", "commands.tick.status.frozen")
		age := d.age()
		predicate("if entity @s[gamemode=creative]", "border-creative")
		for _, command := range []string{
			"fill -6 -55 -6 6 -55 6 minecraft:stone",
			"fill -6 -54 -6 6 -54 6 minecraft:water",
		} {
			if args := receipt(command, "commands.fill.success"); len(args) != 1 || args[0] != int32(169) {
				t.Fatalf("%s changed blocks %#v, want 169", command, args)
			}
		}
		receipt("setblock 4 -49 0 minecraft:stone", "commands.setblock.success")
		predicate("if block -2 -54 -2 minecraft:water[level=0] if block 2 -54 2 minecraft:water[level=0] if block 0 -55 0 minecraft:stone if block 0 -54 0 minecraft:water[level=0] if block 0 -53 0 minecraft:air", "border-wet-floor")
		predicate("if block 4 -49 0 minecraft:stone if block 4 -48 0 minecraft:air if block 4 -47 0 minecraft:air", "border-dry-floor")
		receipt("setworldspawn 0 -45 0", "commands.setworldspawn.success")
		receipt("gamerule minecraft:respawn_radius 6", "commands.gamerule.set")
		receipt("worldborder center 7.75 0.0", "commands.worldborder.center.success")
		receipt("tp @s 12.5 -45 3.5", "commands.teleport.success.location.single")
		d.expectAge(age)
		t.Logf("creative flat spawn suggestion (0,-45,0), water at y=-54, dry floor at (4,-49,0), frozen game age %d", age)

		observe := func(name string, elapsed int64, border borderLerpState, want [3]float64) {
			t.Helper()
			observer := compactSaveOpen(t, ctx, addr, 776, name)
			defer observer.Close()
			gotBorder := readBorderLerpJoin(t, observer)
			if gotBorder != border {
				t.Errorf("%s initialized border %+v, want %+v", name, gotBorder, border)
			}
			got := readBorderAdjustedJoinSpawn(t, observer)
			t.Logf("%s border %+v at game age %d initial position %v", name, gotBorder, age+elapsed, got)
			if got != want {
				t.Errorf("%s initial position %v, want %v", name, got, want)
			}
			d.expectAge(age + elapsed)
		}
		observeStatic := func(name string, diameter float64, want [3]float64) {
			t.Helper()
			receipt(fmt.Sprintf("worldborder set %g", diameter), "commands.worldborder.set.immediate")
			observe(name, 0, borderLerpState{diameter, diameter, 0}, want)
		}
		fallback := [3]float64{0.5, -53, 0.5}
		observeStatic("BorderSpawnTight", 20, fallback)
		observeStatic("BorderSpawnWide", 64, [3]float64{4.5, -48, 0.5})

		// With a roomy border, radius zero still considers only the submerged
		// suggestion column. At distance 0.75 the border forces radius one.
		receipt("setblock 1 -51 0 minecraft:stone", "commands.setblock.success")
		predicate("if block 1 -51 0 minecraft:stone if block 1 -50 0 minecraft:air if block 1 -49 0 minecraft:air", "border-edge-floor")
		receipt("gamerule minecraft:respawn_radius 0", "commands.gamerule.set")
		nearFloor := [3]float64{1.5, -50, 0.5}
		observeStatic("BorderSpawnZero", 48, fallback)
		observeStatic("BorderSpawnEdge", 17, nearFloor)

		// While moving, spawn search uses the previous tick's edges. The join
		// packet simultaneously exposes the current diameter of 19.
		receipt("worldborder set 21", "commands.worldborder.set.immediate")
		movingBorderUpdate(t, d.command("worldborder set 17 2t"), borderLerpState{21, 17, 2})
		d.expectAge(age)
		d.step(age, 1)
		observe("BorderSpawnLerp", 1, borderLerpState{19, 17, 1}, fallback)
		d.step(age+1, 1)
		observe("BorderSpawnDone", 2, borderLerpState{17, 17, 0}, nearFloor)
	}
	t.Run("vanilla", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Skip("loopback binds blocked in this environment")
		}
		addr, stop := startVanillaInDir(t, jar, port, map[string]string{
			"gamemode": "creative", "view-distance": "2", "simulation-distance": "2",
		}, map[string]string{"ops.json": opsJSONFor(driverName)}, t.TempDir())
		defer stop()
		run(t, addr)
	})
	t.Run("mc-go", func(t *testing.T) {
		_, addr, stop := nativeSavePublicServer(t, t.TempDir())
		defer stop()
		run(t, addr)
	})
}
