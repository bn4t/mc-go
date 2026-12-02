//go:build blackbox

package blackbox

import (
	"context"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestEffectiveDefaultSpawnColumnLoadParity(t *testing.T) {
	withEffectiveSpawnServers(t, func(t *testing.T, addr, _ string, _ func() error) {
		ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
		defer cancel()
		client := compactSaveOpen(t, ctx, addr, 776, effectiveDriverName)
		spy := compactSaveOpen(t, ctx, addr, 776, effectiveSpyName)
		d := movingBorderDriver{t: t, ctx: ctx, client: client}
		command := func(cmd, key string) {
			t.Helper()
			movingBorderReply(t, d.command(cmd), key)
		}
		predicate := func(condition, token string) bool {
			t.Helper()
			for _, p := range d.command("execute " + condition + ` run tellraw @s "` + token + `"`) {
				if compactSaveLiteralToken(p, token) {
					return true
				}
			}
			return false
		}
		expect := func(condition, token string) {
			t.Helper()
			if !predicate(condition, token) {
				t.Fatalf("missing predicate receipt for %s", condition)
			}
		}
		observeLiveRaw := func(token string, want savedWorldSpawn) {
			t.Helper()
			var spawns []savedWorldSpawn
			if err := compactSaveFence(ctx, spy, token, func(p conformance.Packet) {
				if p.ID == server.IDPlayDefaultSpawn {
					spawns = append(spawns, decodeEffectiveSpawnPacket(t, p))
				}
			}); err != nil {
				t.Fatal(err)
			}
			if len(spawns) != 1 || spawns[0] != want {
				t.Fatalf("%s live Default Spawns = %+v, want exactly raw spawn %+v", token, spawns, want)
			}
		}

		command("tick freeze", "commands.tick.status.frozen")
		age := d.age()
		expect("if entity @s[gamemode=adventure] if block 20 -61 19 minecraft:grass_block if block 20 -60 19 minecraft:air", "raw-floor")
		command("worldborder center -165.0 -168.0", "commands.worldborder.center.success")
		command("worldborder set 24", "commands.worldborder.set.immediate")
		expect("unless loaded -165 -60 -168", "unloaded-before-raw")
		raw := savedWorldSpawn{dimension: "minecraft:overworld", pos: [3]int32{20, -60, 19}, yaw: -37.5, pitch: 12.25}
		command(raw.command(), "commands.setworldspawn.success")
		observeLiveRaw("unloaded-set-raw", raw)
		unloaded := raw
		unloaded.pos = [3]int32{-165, -64, -168}
		effectiveSpawnJoin(t, ctx, addr, "ColdCenterJoin", 24, raw, unloaded)
		expect("unless loaded -165 -60 -168", "unloaded-after-join")
		d.expectAge(age)

		// Track the far center with a separate client while the driver and
		// spy remain at their original positions outside the border.
		command("worldborder damage amount 0", "commands.worldborder.damage.amount.success")
		command("tick unfreeze", "commands.tick.status.running")
		command("forceload add -165 -168", "commands.forceload.added.single")
		const loaderName = "WarmCenterLoader"
		loader := compactSaveOpen(t, ctx, addr, 776, loaderName)
		command("tp "+loaderName+" -164.5 -60 -167.5", "commands.teleport.success.location.single")
		waitFarSpawnCenter(t, ctx, loader)
		readyDeadline := time.Now().Add(10 * time.Second)
		for !predicate("if loaded -165 -60 -168", "tracked-center") {
			if time.Now().After(readyDeadline) {
				t.Fatal("border-center column did not reach loaded command readiness")
			}
			time.Sleep(20 * time.Millisecond)
		}
		command("setblock -165 -49 -168 minecraft:stone", "commands.setblock.success")
		expect("if loaded -165 -60 -168 if block -165 -49 -168 minecraft:stone if block -165 -48 -168 minecraft:air", "raised-loaded-center")
		command("tick freeze", "commands.tick.status.frozen")
		age = d.age()
		d.step(age, 1)
		loaded := raw
		loaded.pos = [3]int32{-165, -48, -168}
		effectiveSpawnJoin(t, ctx, addr, "WarmCenterJoin", 24, raw, loaded)
		d.expectAge(age + 1)

		minEdge := raw
		minEdge.pos = [3]int32{-177, -60, -168}
		command(minEdge.command(), "commands.setworldspawn.success")
		observeLiveRaw("static-min-raw", minEdge)
		effectiveSpawnJoin(t, ctx, addr, "MinEdgeJoin", 24, minEdge, minEdge)
		maxEdge := raw
		maxEdge.pos = [3]int32{-153, -60, -168}
		command(maxEdge.command(), "commands.setworldspawn.success")
		observeLiveRaw("static-max-raw", maxEdge)
		effectiveSpawnJoin(t, ctx, addr, "MaxEdgeJoin", 24, maxEdge, loaded)
		d.expectAge(age + 1)
	})
}

func waitFarSpawnCenter(t *testing.T, ctx context.Context, loader *conformance.PlayClient) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if _, err := loader.WaitPacket(ctx, func(p conformance.Packet) bool {
		if p.ID != server.IDPlaySyncPos {
			return false
		}
		x, y, z, ok := parseSyncPos(p.Data)
		return ok && x == -164.5 && y == -60 && z == -167.5
	}); err != nil {
		t.Fatalf("loader did not receive the border-center teleport: %v", err)
	}
	const chunkX, chunkZ = -165 >> 4, -168 >> 4
	var body []byte
	_, err := loader.WaitPacket(ctx, func(p conformance.Packet) bool {
		switch p.ID {
		case server.IDPlayChunkData:
			r := protocol.NewPacketReader(p.Data)
			x, xErr := r.Int()
			z, zErr := r.Int()
			if xErr == nil && zErr == nil && x == chunkX && z == chunkZ {
				body = p.Data
			}
		case server.IDPlayChunkBatchDone:
			return body != nil
		}
		return false
	})
	if err != nil {
		t.Fatalf("loader did not receive border-center column (%d,%d): %v", chunkX, chunkZ, err)
	}
	if _, err := conformance.DecodeChunk(loader.Protocol(), body, liveWindowShape(t, loader.Protocol())); err != nil {
		t.Fatalf("decode border-center column (%d,%d): %v", chunkX, chunkZ, err)
	}
	t.Logf("loader received border-center column (%d,%d)", chunkX, chunkZ)
}
