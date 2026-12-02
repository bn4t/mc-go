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
	"strconv"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

const fractionalAbsorptionName = "AbsorptionProbe"
const fractionalAbsorptionPool = float32(2.75)
const fractionalAbsorptionYaw, fractionalAbsorptionPitch = float32(176.25), float32(14.5)

func TestFractionalAbsorptionNativeSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	port, ok := freePort()
	if !ok {
		t.Skip("loopback unavailable")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	props := map[string]string{"gamemode": "adventure", "view-distance": "2", "simulation-distance": "2", "generate-structures": "false"}
	ops := map[string]string{"ops.json": opsJSONFor(fractionalAbsorptionName)}
	sourceDir := t.TempDir()
	addr, say, wait := vanillaConsole(t, jar, port, props, ops, sourceDir)
	seedPos := [3]float64{8.5, -60, -8.5}
	seedFractionalAbsorption(t, ctx, addr, seedPos)
	say("stop")
	if code := wait(); code != 0 {
		t.Fatalf("official source exited %d:\n%s", code, vanillaLogTailText(sourceDir))
	}
	source := filepath.Join(sourceDir, "world")
	checkFractionalAbsorptionFile(t, source, "stopped official file", seedPos)
	if t.Failed() {
		return
	}

	goWorld := filepath.Join(t.TempDir(), "world")
	copyFractionalAbsorptionWorld(t, source, goWorld, "Go cold input")
	runtime, addr, stop := nativeSavePublicServer(t, goWorld)
	defer stop()
	c := compactSaveOpen(t, ctx, addr, 776, fractionalAbsorptionName)
	defer c.Close()
	checkFractionalAbsorptionJoin(t, ctx, c, "Go cold join", seedPos)

	writePos := [3]float64{6.5, -60, 0.5}
	// Preserve the loaded angles while making the flushed position distinct.
	if err := c.Command(fmt.Sprintf("tp @s %g %g %g", writePos[0], writePos[1], writePos[2])); err != nil {
		t.Fatal(err)
	}
	waitFractionalPlayerPosition(t, c, writePos)
	if err := runtime.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	checkFractionalAbsorptionFile(t, goWorld, "Go public flush", writePos)
	if t.Failed() {
		return
	}

	// Copy the completed public flush before logout or shutdown can write again.
	readbackDir := t.TempDir()
	copyFractionalAbsorptionWorld(t, goWorld, filepath.Join(readbackDir, "world"), "official cold input")
	_ = c.Close()
	stop()
	port, ok = freePort()
	if !ok {
		t.Fatal("no loopback port for official cold readback")
	}
	addr, closeVanilla := startVanillaInDir(t, jar, port, props, ops, readbackDir)
	defer closeVanilla()
	readback := compactSaveOpen(t, ctx, addr, 776, fractionalAbsorptionName)
	defer readback.Close()
	checkFractionalAbsorptionJoin(t, ctx, readback, "official cold join", writePos)
}

func seedFractionalAbsorption(t *testing.T, ctx context.Context, addr string, pos [3]float64) {
	t.Helper()
	c := compactSaveOpen(t, ctx, addr, 776, fractionalAbsorptionName)
	defer c.Close()
	d := movingBorderDriver{t: t, ctx: ctx, client: c}
	movingBorderReply(t, d.command("gamerule minecraft:natural_health_regeneration false"), "commands.gamerule.set")
	movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
	age := d.age()
	if err := c.Command(fmt.Sprintf("tp @s %g %g %g %g %g", pos[0], pos[1], pos[2], fractionalAbsorptionYaw, fractionalAbsorptionPitch)); err != nil {
		t.Fatal(err)
	}
	checkAnchorSync(t, "official seed position", waitFractionalPlayerPosition(t, c, pos).Data, pos, fractionalAbsorptionYaw, fractionalAbsorptionPitch)

	movingBorderReply(t, d.command("scoreboard objectives add "+effectiveSpawnFrameObjective+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
	movingBorderReply(t, d.command("effect give @s minecraft:instant_health 1 0 true"), "commands.effect.give.success.single")
	waitEffectiveSpawnFrames(t, &d, "official health setup")
	if !fractionalAbsorptionStateMatches(&d, `if entity @s[gamemode=adventure] if data entity @s {Health:20.0f,AbsorptionAmount:0.0f}`) {
		t.Fatal("official setup did not establish full health and zero absorption")
	}
	movingBorderReply(t, d.command("effect give @s minecraft:absorption infinite 0 true"), "commands.effect.give.success.single")
	checkFractionalAbsorptionLive(t, &d, "official applied effect", 4)
	// The fresh join can have recent damage even after the heal.
	// Use admitted player frames to let that cooldown expire.
	const goal = "AbsorptionHitAge"
	movingBorderReply(t, d.command("scoreboard objectives add "+goal+" dummy"), "commands.scoreboard.objectives.add.success")
	movingBorderReply(t, d.command("scoreboard players operation @s "+goal+" = @s "+effectiveSpawnFrameObjective), "commands.scoreboard.players.operation.success.single")
	movingBorderReply(t, d.command("scoreboard players add @s "+goal+" 25"), "commands.scoreboard.players.add.success.single")
	deadline := time.Now().Add(10 * time.Second)
	for !fractionalAbsorptionStateMatches(&d, "if score @s "+effectiveSpawnFrameObjective+" >= @s "+goal) {
		if time.Now().After(deadline) {
			t.Fatal("official damage cooldown did not see 25 admitted player frames")
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Log("official verified 25 admitted player frames before fractional damage")
	movingBorderReply(t, d.command("damage @s 1.25 minecraft:generic"), "commands.damage.success")
	checkFractionalAbsorptionLive(t, &d, "official fractional hit", fractionalAbsorptionPool)
	d.expectAge(age)
	movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
}

func fractionalAbsorptionStateMatches(d *movingBorderDriver, condition string) bool {
	const token = "fractional-absorption-state"
	return slices.ContainsFunc(d.command("execute "+condition+` run tellraw @s "`+token+`"`), func(p conformance.Packet) bool {
		return compactSaveLiteralToken(p, token)
	})
}

func checkFractionalAbsorptionJoin(t *testing.T, ctx context.Context, c *conformance.PlayClient, label string, pos [3]float64) {
	t.Helper()
	var syncs int
	for _, initial := range c.InitialPackets() {
		if initial.ID == server.IDPlaySyncPos {
			syncs++
			checkAnchorSync(t, label, initial.Data, pos, fractionalAbsorptionYaw, fractionalAbsorptionPitch)
		}
	}
	if syncs != 1 {
		t.Fatalf("%s initial Sync Position count %d, want one", label, syncs)
	}
	d := movingBorderDriver{t: t, ctx: ctx, client: c}
	movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
	checkFractionalAbsorptionLive(t, &d, label, fractionalAbsorptionPool)
}

func checkFractionalAbsorptionLive(t *testing.T, d *movingBorderDriver, label string, want float32) {
	t.Helper()
	args := movingBorderReply(t, d.command("data get entity @s AbsorptionAmount"), "commands.data.entity.query")
	if len(args) != 2 {
		t.Fatalf("%s live AbsorptionAmount args %#v", label, args)
	}
	value := mobKBComponentTextBB(args[1])
	condition := fmt.Sprintf(`if entity @s[gamemode=adventure] if data entity @s {Health:20.0f,AbsorptionAmount:%gf,active_effects:[{id:"minecraft:absorption",duration:-1}]}`, want)
	if !fractionalAbsorptionStateMatches(d, condition) {
		t.Errorf("%s live AbsorptionAmount = %q, want exact TagFloat %g with Health20 and infinite Absorption I", label, value, want)
	}
	capArgs := movingBorderReply(t, d.command("attribute @s minecraft:max_absorption get"), "commands.attribute.value.get.success")
	if len(capArgs) != 3 {
		t.Fatalf("%s max-absorption args %#v", label, capArgs)
	}
	wrapped, _ := capArgs[2].(map[string]any)
	maximum, err := strconv.ParseFloat(fmt.Sprint(wrapped[""]), 64)
	if err != nil || maximum != 4 {
		t.Errorf("%s max-absorption value = %#v, want 4", label, capArgs[2])
	}
	t.Logf("%s live AbsorptionAmount=%s max_absorption=%g", label, value, maximum)
}

func checkFractionalAbsorptionFile(t *testing.T, world, label string, wantPos [3]float64) {
	t.Helper()
	data := readPlayerSaveNBT(t, world, fractionalAbsorptionName)
	pool, poolOK := data["AbsorptionAmount"].(float32)
	pos, _ := data["Pos"].(nbt.List)
	rot, _ := data["Rotation"].(nbt.List)
	t.Logf("%s AbsorptionAmount=%T %v (bits=%08x), Health=%T %v Pos=%#v Rotation=%#v",
		label, data["AbsorptionAmount"], data["AbsorptionAmount"], math.Float32bits(pool),
		data["Health"], data["Health"], pos, rot)
	if !poolOK || pool != fractionalAbsorptionPool || data["Health"] != float32(20) {
		t.Errorf("%s want TagFloat AbsorptionAmount=%g and Health20", label, fractionalAbsorptionPool)
	}
	if pos.Elem != nbt.TagDouble || !slices.Equal(pos.Items, []any{wantPos[0], wantPos[1], wantPos[2]}) ||
		rot.Elem != nbt.TagFloat || !slices.Equal(rot.Items, []any{fractionalAbsorptionYaw, fractionalAbsorptionPitch}) {
		t.Errorf("%s want exact typed pose %v with angles %g,%g", label, wantPos, fractionalAbsorptionYaw, fractionalAbsorptionPitch)
	}
	effects, _ := data["active_effects"].(nbt.List)
	attrs, _ := data["attributes"].(nbt.List)
	hasEffect := effects.Elem == nbt.TagCompound && slices.ContainsFunc(effects.Items, func(item any) bool {
		entry, _ := item.(map[string]any)
		_, hasAmplifier := entry["amplifier"]
		return entry["id"] == "minecraft:absorption" && entry["duration"] == int32(-1) && !hasAmplifier
	})
	hasModifier := attrs.Elem == nbt.TagCompound && slices.ContainsFunc(attrs.Items, func(item any) bool {
		entry, _ := item.(map[string]any)
		mods, _ := entry["modifiers"].(nbt.List)
		return entry["id"] == "minecraft:max_absorption" && entry["base"] == float64(0) &&
			mods.Elem == nbt.TagCompound && slices.ContainsFunc(mods.Items, func(item any) bool {
			mod, _ := item.(map[string]any)
			return mod["id"] == "minecraft:effect.absorption" && mod["amount"] == float64(4) && mod["operation"] == "add_value"
		})
	})
	if !hasEffect || !hasModifier {
		t.Errorf("%s saved infinite Absorption I=%t and permanent max-absorption +4=%t", label, hasEffect, hasModifier)
	} else {
		t.Logf("%s saved infinite Absorption I and max-absorption base0 with +4 add_value", label)
	}
}

func copyFractionalAbsorptionWorld(t *testing.T, source, destination, label string) {
	t.Helper()
	uuid := server.DashUUID(server.OfflineUUID(fractionalAbsorptionName))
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
		t.Fatalf("%s player file SHA-256 %x, want %x", label, got, want)
	}
	t.Logf("%s physical player file SHA-256 %x", label, want)
}
