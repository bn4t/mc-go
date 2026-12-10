//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestColdInvulnerablePlayerNativeSaveParity(t *testing.T) {
	const flagged, control, source = "SavedInvuln", "ByteWrapControl", "CreativeDamage"
	const clock = "InvulnerableTime"
	jar := blackboxJar(t)
	seed := filepath.Join(t.TempDir(), "world")
	for _, fixture := range []struct {
		name string
		flag any
		mode int32
	}{
		{flagged, int8(1), server.GameModeSurvival},
		{control, int16(256), server.GameModeSurvival},
		{source, int8(0), server.GameModeCreative},
	} {
		writeColdNativePlayer(t, seed, fixture.name, map[string]any{
			"DataVersion":    int32(world.DataVersion26_2),
			"Dimension":      "minecraft:overworld",
			"UUID":           coldMotionUUIDNBT(server.OfflineUUID(fixture.name)),
			"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{0.5, -60.0, 0.5}},
			"Health":         float32(20),
			"Invulnerable":   fixture.flag,
			"playerGameType": fixture.mode,
		})
	}

	startOfficial := func(t *testing.T, dir string) (string, func()) {
		t.Helper()
		port, ok := freePort()
		if !ok {
			t.Fatal("loopback port unavailable")
		}
		return startVanillaInDir(t, jar, port,
			map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2", "generate-structures": "false"},
			map[string]string{"ops.json": opsJSONFor(flagged, control)}, dir)
	}
	checkSaved := func(t *testing.T, worldDir, actor string, flag int8, health float32) {
		t.Helper()
		saved := readPlayerSaveNBT(t, worldDir, actor)
		if saved["Invulnerable"] != flag || saved["Health"] != health {
			t.Fatalf("%s saved Invulnerable %T(%v), Health %T(%v), want byte %d and float %g",
				actor, saved["Invulnerable"], saved["Invulnerable"], saved["Health"], saved["Health"], flag, health)
		}
	}
	exportPlayer := func(t *testing.T, original, next string) {
		t.Helper()
		path := filepath.Join("players", "data", server.DashUUID(server.OfflineUUID(flagged))+".dat")
		data, err := os.ReadFile(filepath.Join(original, path))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(next, path), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	checkLive := func(d *movingBorderDriver, flag int8, health int) {
		d.t.Helper()
		const marker = "saved-invulnerability"
		command := fmt.Sprintf("execute if data entity @s {Invulnerable:%db,Health:%df} run tellraw @s %q", flag, health, marker)
		if !slices.ContainsFunc(d.command(command), func(p conformance.Packet) bool {
			return compactSaveLiteralToken(p, marker)
		}) {
			gotFlag := movingBorderReply(d.t, d.command("data get entity @s Invulnerable"), "commands.data.entity.query")
			gotHealth := movingBorderReply(d.t, d.command("data get entity @s Health"), "commands.data.entity.query")
			d.t.Fatalf("live state Invulnerable %#v and Health %#v, want %db and %df", gotFlag, gotHealth, flag, health)
		}
	}
	waitFrames := func(d *movingBorderDriver, frames int32) {
		d.t.Helper()
		const ready = "invulnerability-frame"
		for !slices.ContainsFunc(d.command(`execute if score @s `+clock+` matches 0.. run tellraw @s "`+ready+`"`), func(p conformance.Packet) bool {
			return compactSaveLiteralToken(p, ready)
		}) {
			if d.ctx.Err() != nil {
				d.t.Fatal("missing player clock")
			}
		}
		frame := func() int32 {
			return readEndReturnInteger(d.t, d, "scoreboard players get @s "+clock, "commands.scoreboard.players.get.success")
		}
		target := frame() + frames
		for frame() < target {
			if d.ctx.Err() != nil {
				d.t.Fatal("player clock stopped advancing")
			}
		}
	}
	run := func(t *testing.T, addr, worldDir, export string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
		defer cancel()
		peer := compactSaveOpen(t, ctx, addr, 776, flagged)
		defer peer.Close()
		d := movingBorderDriver{t: t, ctx: ctx, client: peer}
		movingBorderReply(t, d.command("gamerule minecraft:natural_health_regeneration false"), "commands.gamerule.set")
		movingBorderReply(t, d.command("scoreboard objectives add "+clock+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
		// Await actual player ticks beyond the initial damage grace window.
		waitFrames(&d, 65)
		checkLive(&d, 1, 20)
		movingBorderReply(t, d.command("damage @s 3 minecraft:generic"), "commands.damage.invulnerable")
		checkLive(&d, 1, 20)
		movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
		checkSaved(t, worldDir, flagged, 1, 20)
		if export != "" {
			exportPlayer(t, worldDir, export)
		}

		other := compactSaveOpen(t, ctx, addr, 776, source)
		defer other.Close()
		movingBorderReply(t, d.command("execute if entity @a[name="+source+",gamemode=creative]"), "commands.execute.conditional.pass_count")
		movingBorderReply(t, d.command("damage @s 3 minecraft:generic by "+source), "commands.damage.success")
		checkLive(&d, 1, 17)
		waitFrames(&d, 22)
		movingBorderReply(t, d.command("damage @s 6 minecraft:out_of_world"), "commands.damage.success")
		checkLive(&d, 1, 11)
		waitFrames(&d, 22)
		movingBorderReply(t, d.command("damage @s 25 minecraft:generic_kill"), "commands.damage.success")
		checkLive(&d, 1, 0)
		movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
		checkSaved(t, worldDir, flagged, 1, 0)

		sendChatWirePacket(t, peer, server.IDPlayClientStatusSB, []byte{0})
		if _, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
			return p.ID == server.IDPlayRespawn
		}); err != nil {
			t.Fatalf("waiting for respawn: %v", err)
		}
		if _, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
			if p.ID != server.IDPlaySetHealth {
				return false
			}
			health, err := protocol.NewPacketReader(p.Data).Float()
			return err == nil && health == 20
		}); err != nil {
			t.Fatalf("waiting for respawn health: %v", err)
		}
		checkLive(&d, 0, 20)
		movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
		checkSaved(t, worldDir, flagged, 0, 20)
		other.Close()
		peer.Close()

		unflagged := compactSaveOpen(t, ctx, addr, 776, control)
		defer unflagged.Close()
		d = movingBorderDriver{t: t, ctx: ctx, client: unflagged}
		waitFrames(&d, 65)
		checkLive(&d, 0, 20)
		movingBorderReply(t, d.command("damage @s 3 minecraft:generic"), "commands.damage.success")
		checkLive(&d, 0, 17)
		movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
		checkSaved(t, worldDir, control, 0, 17)
	}

	vanillaDir, goDir, readbackDir := t.TempDir(), t.TempDir(), t.TempDir()
	vanillaWorld, goWorld, readbackWorld := filepath.Join(vanillaDir, "world"), filepath.Join(goDir, "world"), filepath.Join(readbackDir, "world")
	for _, dir := range []string{vanillaWorld, goWorld, readbackWorld} {
		cpWorld(t, seed, dir)
	}
	if !t.Run("vanilla", func(t *testing.T) {
		addr, stop := startOfficial(t, vanillaDir)
		defer stop()
		run(t, addr, vanillaWorld, goWorld)
	}) {
		return
	}
	if !t.Run("mc-go", func(t *testing.T) {
		s, addr, stop := nativeSavePublicServer(t, goWorld)
		defer stop()
		s.SetOpLevel(flagged, 4)
		s.SetOpLevel(control, 4)
		run(t, addr, goWorld, readbackWorld)
	}) {
		return
	}
	t.Run("vanilla-readback", func(t *testing.T) {
		addr, stop := startOfficial(t, readbackDir)
		defer stop()
		run(t, addr, readbackWorld, "")
	})
}
