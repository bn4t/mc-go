//go:build blackbox

package blackbox

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestUnregisteredRespawnDimensionParity(t *testing.T) {
	const actor, missingDimension = "UnknownRespawn", "mcgo_probe:removed_dimension"
	const commandTimeout = 2 * time.Minute
	raw := savedWorldSpawn{dimension: "minecraft:overworld", pos: [3]int32{20, -60, 19}, yaw: -37.5, pitch: 12.25}
	effective := raw
	effective.pos = [3]int32{-5, -48, -8}
	start := [3]float64{0.5, -60, 0.5}
	arrival := [3]float64{-4.5, -48, -7.5}
	valid := map[string]any{
		"dimension": "minecraft:overworld", "pos": []int32{11, -60, 6},
		"yaw": float32(41.25), "pitch": float32(-16.5), "forced": int8(1),
	}
	missing := maps.Clone(valid)
	missing["dimension"] = missingDimension

	source := filepath.Join(t.TempDir(), "world")
	s, addr, stop := nativeSavePublicServer(t, source)
	sourceCtx, sourceCancel := context.WithTimeout(context.Background(), commandTimeout)
	defer sourceCancel()
	c := compactSaveOpen(t, sourceCtx, addr, 776, actor)
	driver := movingBorderDriver{t: t, ctx: sourceCtx, client: c}
	for _, command := range [][2]string{
		{"tick freeze", "commands.tick.status.frozen"},
		{"defaultgamemode adventure", "commands.defaultgamemode.success"},
		{"gamemode adventure @s", "commands.gamemode.success.self"},
		{"setblock -5 -49 -8 minecraft:stone", "commands.setblock.success"},
		{"worldborder center -4.25 -7.75", "commands.worldborder.center.success"},
		{"worldborder set 24", "commands.worldborder.set.immediate"},
		{raw.command(), "commands.setworldspawn.success"},
		{"spawnpoint @s 11 -60 6 41.25 -16.5", "commands.spawnpoint.success.single"},
		{"tp @s 0.5 -60 0.5", "commands.teleport.success.location.single"},
	} {
		movingBorderReply(t, driver.command(command[0]), command[1])
	}
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
	stop()
	checkSavedWorldSpawn(t, source, raw)
	checkSavedZeroHeightPosition(t, source, actor, start)
	sourcePlayer := readPlayerSaveNBT(t, source, actor)
	if got := sourcePlayer["respawn"]; !reflect.DeepEqual(got, valid) {
		t.Fatalf("valid source respawn = %#v, want %#v", got, valid)
	}

	copyTrial := func(t *testing.T, world string) {
		t.Helper()
		cpWorld(t, source, world)
		rewriteUnregisteredRespawnDimension(t, world, actor, missingDimension)
		want := maps.Clone(sourcePlayer)
		want["respawn"] = missing
		got := readPlayerSaveNBT(t, world, actor)
		if !reflect.DeepEqual(got, want) {
			t.Fatal("copied typed player data changed beyond respawn.dimension")
		}
		checkSavedWorldSpawn(t, world, raw)
	}
	observe := func(t *testing.T, addr, world string, save func() error) {
		ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
		defer cancel()
		c := compactSaveOpen(t, ctx, addr, 776, actor)
		defer c.Close()
		checkAbsentRespawnDimensionJoin(t, c, missingDimension)
		var joinSpawns []savedWorldSpawn
		for _, p := range c.InitialPackets() {
			if p.ID == server.IDPlayDefaultSpawn {
				joinSpawns = append(joinSpawns, decodeEffectiveSpawnPacket(t, p))
			}
		}
		if len(joinSpawns) != 1 || joinSpawns[0] != effective {
			t.Errorf("Default Spawn on join %+v, want one %+v", joinSpawns, effective)
		}
		driver := movingBorderDriver{t: t, ctx: ctx, client: c}
		movingBorderReply(t, driver.command("tick freeze"), "commands.tick.status.frozen")
		// The runtime default controls the fallback spawn search as well as
		// the individual player's saved Adventure mode.
		if save != nil {
			movingBorderReply(t, driver.command("defaultgamemode adventure"), "commands.defaultgamemode.success")
		}
		age := driver.age()
		movingBorderReply(t, driver.command(fmt.Sprintf("time of overworld set %d", effectiveDeathDay)), "commands.time.set.absolute")
		movingBorderReply(t, driver.command(fmt.Sprintf("time of the_end set %d", effectiveDeathEnd)), "commands.time.set.absolute")
		checkPredicate := func(stage, test string) {
			t.Helper()
			token := "unknown-respawn-" + stage
			packets := driver.command("execute " + test + ` run tellraw @s "` + token + `"`)
			got := slices.ContainsFunc(packets, func(p conformance.Packet) bool { return compactSaveLiteralToken(p, token) })
			if !got {
				query := driver.command("data get entity @s respawn")
				for _, packet := range query {
					if packet.ID == server.IDPlaySystemChatCB {
						key, args, _ := componentArgs(fmt.Sprintf("%#x:%s", packet.ID, packet.Data))
						t.Logf("%s live record query: %s %v", stage, key, args)
					}
				}
				t.Errorf("%s did not satisfy live predicate %s", stage, test)
			}
		}
		checkPredicate("terrain", "if entity @s[gamemode=adventure,x=0.5,y=-60,z=0.5,distance=..0.01] if block -5 -49 -8 minecraft:stone if block -5 -48 -8 minecraft:air if block -5 -47 -8 minecraft:air")
		respawnNBT := fmt.Sprintf(`if data entity @s {respawn:{dimension:"%s",pos:[I;11,-60,6],yaw:41.25f,pitch:-16.5f,forced:1b}}`, missingDimension)
		checkPredicate("before-death", respawnNBT)
		// This existing arrival collector rejects every Game Event other than
		// chunks-start event 13, so it also proves no missing-spawn event.
		checkEffectiveDeathArrival(t, ctx, c, effective, arrival, age)
		checkPredicate("after-death", respawnNBT)
		if save == nil {
			movingBorderReply(t, driver.command("save-all flush"), "commands.save.success")
		} else if err := save(); err != nil {
			t.Fatal(err)
		}
		got := readPlayerSaveNBT(t, world, actor)["respawn"]
		if !reflect.DeepEqual(got, missing) {
			t.Errorf("flushed respawn = %#v, want %#v", got, missing)
		}
		checkSavedZeroHeightPosition(t, world, actor, arrival)
		checkSavedWorldSpawn(t, world, raw)
		driver.expectAge(age)
		t.Logf("frozen age %d, flushed typed respawn = %#v, raw Data.spawn = %+v", age, got, raw)
	}

	t.Run("vanilla", func(t *testing.T) {
		jar := blackboxJar(t)
		port, ok := freePort()
		if !ok {
			t.Skip("loopback unavailable")
		}
		dir := t.TempDir()
		world := filepath.Join(dir, "world")
		copyTrial(t, world)
		addr, stop := startVanillaInDir(t, jar, port, map[string]string{
			"gamemode": "adventure", "view-distance": "2", "simulation-distance": "2",
		}, map[string]string{"ops.json": opsJSONFor(actor)}, dir)
		defer stop()
		observe(t, addr, world, nil)
	})
	t.Run("mc-go", func(t *testing.T) {
		world := filepath.Join(t.TempDir(), "world")
		copyTrial(t, world)
		s, addr, stop := nativeSavePublicServer(t, world)
		defer stop()
		observe(t, addr, world, s.SaveWorld)
	})
}

func rewriteUnregisteredRespawnDimension(t *testing.T, world, actor, dimension string) {
	t.Helper()
	root := readPlayerSaveNBT(t, world, actor)
	record, ok := root["respawn"].(map[string]any)
	if !ok {
		t.Fatalf("held respawn has type %T", root["respawn"])
	}
	record["dimension"] = dimension
	var raw bytes.Buffer
	w := gzip.NewWriter(&raw)
	if err := nbt.WriteNamed(w, "", root); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	id := server.DashUUID(server.OfflineUUID(actor))
	if err := os.WriteFile(filepath.Join(world, "players", "data", id+".dat"), raw.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func checkAbsentRespawnDimensionJoin(t *testing.T, c *conformance.PlayClient, missing string) {
	t.Helper()
	for _, p := range c.InitialPackets() {
		if p.ID != server.IDPlayJoinGame {
			continue
		}
		r := protocol.NewPacketReader(p.Data)
		if _, err := r.Read(5); err != nil {
			t.Fatal(err)
		}
		count, err := r.VarInt()
		if err != nil || count < 1 || count > 64 {
			t.Fatalf("Join Game dimension count = %d, err=%v", count, err)
		}
		var names []string
		for range count {
			name, err := r.String()
			if err != nil {
				t.Fatal(err)
			}
			names = append(names, name)
		}
		if slices.Contains(names, missing) || !slices.Contains(names, "minecraft:overworld") {
			t.Fatalf("Join Game dimensions %v, want overworld and no %s", names, missing)
		}
		t.Logf("Join Game dimensions = %v; missing record dimension = %s", names, missing)
		return
	}
	t.Fatal("Join Game packet missing")
}
