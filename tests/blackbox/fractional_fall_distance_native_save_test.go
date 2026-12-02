//go:build blackbox

package blackbox

import (
	"context"
	"crypto/sha256"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

const fallSaveName = "FallSaveProbe"
const fallSaveYaw, fallSavePitch = float32(22.5), float32(-11.25)
const fallSaveDistance = 0.625 + 0.1875 + 0x1p-26

func TestFractionalFallDistanceNativeSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	port, ok := freePort()
	if !ok {
		t.Skip("loopback unavailable")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	props := map[string]string{
		"gamemode": "adventure", "view-distance": "2", "simulation-distance": "2", "generate-structures": "false",
	}
	ops := map[string]string{"ops.json": opsJSONFor(fallSaveName)}
	sourceDir := t.TempDir()
	source := filepath.Join(sourceDir, "world")
	addr, say, wait := vanillaConsole(t, jar, port, props, ops, sourceDir)
	c := compactSaveOpen(t, ctx, addr, 776, fallSaveName)
	defer c.Close()
	d := movingBorderDriver{t: t, ctx: ctx, client: c}
	movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
	age := d.age()
	seed := [3]float64{0.5, -56, 0.5}
	if err := c.Command("tp @s 0.5 -56 0.5 22.5 -11.25"); err != nil {
		t.Fatal(err)
	}
	checkAnchorSync(t, "official source teleport", waitFractionalPlayerPosition(t, c, seed).Data, seed, fallSaveYaw, fallSavePitch)
	checkFallSavePose(t, &d, "official pre-descent", seed, "if block 0 -57 0 minecraft:air if block 0 -56 0 minecraft:air")
	checkLiveFallDistance(t, &d, "official pre-descent", 0)
	movingBorderReply(t, d.command("scoreboard objectives add "+effectiveSpawnFrameObjective+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
	waitEffectiveSpawnFrames(t, &d, "official pre-descent")
	written := seed
	// The first accepted position delta is strictly wider than a float.
	// Native reports 0.625 accumulated after it. The second increment
	// survives at float width but their sum needs double precision.
	moves := []struct {
		label          string
		delta, accrued float64
	}{
		{"first descent", 0.625 + 0x1p-25, 0.625},
		{"second descent", 0.1875 + 0x1p-26, fallSaveDistance},
	}
	for _, move := range moves {
		written[1] -= move.delta
		if err := c.Move(written[0], written[1], written[2], fallSaveYaw, fallSavePitch, false); err != nil {
			t.Fatal(err)
		}
		checkFallSavePose(t, &d, move.label, written, "if data entity @s {OnGround:0b}")
		checkLiveFallDistance(t, &d, move.label, move.accrued)
		waitEffectiveSpawnFrames(t, &d, move.label)
	}
	d.expectAge(age)
	movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
	checkFallSaveFile(t, source, "official airborne flush", written)
	say("stop")
	if code := wait(); code != 0 {
		t.Fatalf("official source exited %d:\n%s", code, vanillaLogTailText(sourceDir))
	}
	checkFallSaveFile(t, source, "official stopped file", written)
	if t.Failed() {
		return
	}

	t.Run("official-cold", func(t *testing.T) {
		restartPort, ok := freePort()
		if !ok {
			t.Skip("loopback unavailable")
		}
		dir := t.TempDir()
		coldWorld := filepath.Join(dir, "world")
		copyFallSaveWorld(t, source, coldWorld)
		addr, stop := startVanillaInDir(t, jar, restartPort, props, ops, dir)
		defer stop()
		client := compactSaveOpen(t, ctx, addr, 776, fallSaveName)
		defer client.Close()
		cold := checkFallSaveColdJoin(t, ctx, client, "official cold restoration", written)
		movingBorderReply(t, cold.command("save-all flush"), "commands.save.success")
		checkFallSaveFile(t, coldWorld, "official cold flush", written)
	})

	t.Run("go-cold", func(t *testing.T) {
		goWorld := filepath.Join(t.TempDir(), "world")
		copyFallSaveWorld(t, source, goWorld)
		runtime, addr, stop := nativeSavePublicServer(t, goWorld)
		defer stop()
		client := compactSaveOpen(t, ctx, addr, 776, fallSaveName)
		defer client.Close()
		cold := checkFallSaveColdJoin(t, ctx, client, "Go cold restoration", written)
		moved := [3]float64{written[0] + 0.25, written[1], written[2]}
		if err := client.Move(moved[0], moved[1], moved[2], fallSaveYaw, fallSavePitch, false); err != nil {
			t.Fatal(err)
		}
		checkFallSavePose(t, cold, "Go accepted horizontal move", moved, "if data entity @s {OnGround:0b}")
		checkLiveFallDistance(t, cold, "Go moved without descent", fallSaveDistance)
		if err := runtime.SaveWorld(); err != nil {
			t.Fatal(err)
		}
		checkFallSaveFile(t, goWorld, "Go public flush", moved)
		if t.Failed() {
			return
		}

		// Snapshot the public flush before disconnect or shutdown writes again.
		readbackDir := t.TempDir()
		readbackWorld := filepath.Join(readbackDir, "world")
		copyFallSaveWorld(t, goWorld, readbackWorld)
		_ = client.Close()
		stop()
		readbackPort, ok := freePort()
		if !ok {
			t.Skip("loopback unavailable")
		}
		readbackAddr, closeVanilla := startVanillaInDir(t, jar, readbackPort, props, ops, readbackDir)
		defer closeVanilla()
		readback := compactSaveOpen(t, ctx, readbackAddr, 776, fallSaveName)
		defer readback.Close()
		official := checkFallSaveColdJoin(t, ctx, readback, "official cold join from Go flush", moved)
		movingBorderReply(t, official.command("save-all flush"), "commands.save.success")
		checkFallSaveFile(t, readbackWorld, "official reflush from Go file", moved)
	})
}

func checkFallSaveColdJoin(t *testing.T, ctx context.Context, c *conformance.PlayClient, label string, pos [3]float64) *movingBorderDriver {
	t.Helper()
	syncs := 0
	for _, p := range c.InitialPackets() {
		if p.ID == server.IDPlaySyncPos {
			syncs++
			checkAnchorSync(t, label, p.Data, pos, fallSaveYaw, fallSavePitch)
		}
	}
	if syncs != 1 {
		t.Fatalf("%s initial Sync Position count %d, want one", label, syncs)
	}
	d := &movingBorderDriver{t: t, ctx: ctx, client: c}
	movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
	checkFallSavePose(t, d, label, pos, "if data entity @s {OnGround:0b}")
	checkLiveFallDistance(t, d, label, fallSaveDistance)
	return d
}

func checkFallSavePose(t *testing.T, d *movingBorderDriver, label string, pos [3]float64, conditions string) {
	t.Helper()
	const token = "fractional-fall-pose"
	command := fmt.Sprintf("execute if entity @s[gamemode=adventure,x=%g,y=%g,z=%g,distance=..0.000000001] %s run tellraw @s %q",
		pos[0], pos[1], pos[2], conditions, token)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if slices.ContainsFunc(d.command(command), func(p conformance.Packet) bool { return compactSaveLiteralToken(p, token) }) {
			return
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	for _, field := range []string{"Pos", "OnGround", "fall_distance"} {
		args := movingBorderReply(t, d.command("data get entity @s "+field), "commands.data.entity.query")
		t.Logf("%s actual %s args %#v", label, field, args)
	}
	t.Fatalf("%s did not apply pose %v with %s", label, pos, conditions)
}

func checkLiveFallDistance(t *testing.T, d *movingBorderDriver, label string, distance float64) {
	t.Helper()
	args := movingBorderReply(t, d.command("data get entity @s fall_distance"), "commands.data.entity.query")
	if len(args) != 2 {
		t.Fatalf("%s unexpected live fall_distance args %#v", label, args)
	}
	value := mobKBComponentTextBB(args[1])
	t.Logf("%s live fall_distance=%s", label, value)
	const token = "fractional-fall-distance"
	command := fmt.Sprintf("execute if data entity @s {fall_distance:%gd} run tellraw @s %q", distance, token)
	if !slices.ContainsFunc(d.command(command), func(p conformance.Packet) bool { return compactSaveLiteralToken(p, token) }) {
		t.Errorf("%s live fall_distance = %q, want exact TagDouble %.17g", label, value, distance)
	}
}

func checkFallSaveFile(t *testing.T, world, label string, pos [3]float64) {
	t.Helper()
	data := readPlayerSaveNBT(t, world, fallSaveName)
	distance, isDouble := data["fall_distance"].(float64)
	gotPos, _ := data["Pos"].(nbt.List)
	gotRotation, _ := data["Rotation"].(nbt.List)
	t.Logf("%s fall_distance=%T %v (double bits=%016x), Pos=%#v OnGround=%#v",
		label, data["fall_distance"], data["fall_distance"], math.Float64bits(distance), gotPos, data["OnGround"])
	if !isDouble || distance != fallSaveDistance {
		t.Errorf("%s fall_distance wants TagDouble %.17g (%016x)", label, fallSaveDistance, math.Float64bits(fallSaveDistance))
	}
	if gotPos.Elem != nbt.TagDouble || !slices.Equal(gotPos.Items, []any{pos[0], pos[1], pos[2]}) || data["OnGround"] != int8(0) ||
		gotRotation.Elem != nbt.TagFloat || !slices.Equal(gotRotation.Items, []any{fallSaveYaw, fallSavePitch}) {
		t.Errorf("%s want exact airborne typed pose %v with angles %g,%g", label, pos, fallSaveYaw, fallSavePitch)
	}
}

func copyFallSaveWorld(t *testing.T, source, destination string) {
	t.Helper()
	uuid := server.DashUUID(server.OfflineUUID(fallSaveName))
	hash := func(world string) [32]byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(world, "players", "data", uuid+".dat"))
		if err != nil {
			t.Fatal(err)
		}
		return sha256.Sum256(data)
	}
	want := hash(source)
	cpWorld(t, source, destination)
	if got := hash(destination); got != want {
		t.Fatalf("cold copy player file SHA-256 %x, want %x", got, want)
	}
	t.Logf("cold input exact player file SHA-256 %x", want)
}
