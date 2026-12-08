//go:build blackbox

package blackbox

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

const nativeBoatRiderObserver = "BoatSaveWatcher"

type nativeBoatEndpoint struct {
	name string
	boot func(*testing.T, string) (string, func())
}

func nativeBoatSaveEndpoints(t *testing.T, name string) []nativeBoatEndpoint {
	t.Helper()
	jar := blackboxJar(t)
	props := map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2", "generate-structures": "false"}
	ops := map[string]string{"ops.json": opsJSONFor(name, nativeBoatRiderObserver)}
	return []nativeBoatEndpoint{
		{"vanilla", func(t *testing.T, dir string) (string, func()) {
			port, ok := freePort()
			if !ok {
				t.Skip("loopback unavailable")
			}
			addr, say, wait := vanillaConsole(t, jar, port, props, ops, dir)
			var once sync.Once
			return addr, func() {
				once.Do(func() {
					say("stop")
					if code := wait(); code != 0 {
						t.Fatalf("official server exited %d:\n%s", code, vanillaLogTailText(dir))
					}
				})
			}
		}},
		{"mc-go", func(t *testing.T, dir string) (string, func()) {
			_, addr, stop := nativeSavePublicServer(t, filepath.Join(dir, "world"))
			return addr, stop
		}},
	}
}

func TestNativeBoatRiderLogoutParity(t *testing.T) {
	const name = "BoatLogoutRider"
	const boat = "@e[type=minecraft:oak_boat,tag=TeleportBoat,limit=1]"
	for _, endpoint := range nativeBoatSaveEndpoints(t, name) {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 105*time.Second)
			defer cancel()
			dir := t.TempDir()
			worldDir := filepath.Join(dir, "world")
			addr, stop := endpoint.boot(t, dir)
			defer stop()
			watcher := compactSaveOpen(t, ctx, addr, 776, nativeBoatRiderObserver)
			defer watcher.Close()
			rider := compactSaveOpen(t, ctx, addr, 776, name)
			defer rider.Close()
			movingBorderReply(t, capturePlayCommand(t, watcher, "tick freeze"), "commands.tick.status.frozen")
			movingBorderReply(t, capturePlayCommand(t, watcher, "tp @s 4.5 -54 4.5 0 0"), "commands.teleport.success.location.single")
			movingBorderReply(t, capturePlayCommand(t, rider, "tp @s 6.5 -54 4.5 0 0"), "commands.teleport.success.location.single")
			boatPos := [3]float64{6.5, -54, 7.5}
			boatID := summonTeleportBoat(t, ctx, watcher, boatPos)
			boatUUID := boatCommandUUID(t, watcher, boat)
			movingBorderReply(t, capturePlayCommand(t, watcher, "save-all flush"), "commands.save.success")
			movingBorderReply(t, capturePlayCommand(t, rider, "ride @s mount "+boat), "commands.ride.mount.success")
			waitTeleportPassengers(t, ctx, watcher, boatID, []int32{rider.EntityID}, nil)
			if err := rider.Close(); err != nil {
				t.Fatal(err)
			}
			leftCtx, leftCancel := context.WithTimeout(ctx, 8*time.Second)
			defer leftCancel()
			var removals []conformance.Packet
			if _, err := watcher.WaitPacket(leftCtx, func(p conformance.Packet) bool {
				if p.ID == server.IDPlayRemoveEntity {
					removals = append(removals, p)
				}
				return p.ID == server.IDPlaySystemChatCB && chatKey(p.Data) == "multiplayer.player.left"
			}); err != nil {
				t.Fatalf("rider departure: %v", err)
			}
			barrier := capturePlayCommand(t, watcher, "execute if dimension minecraft:overworld", server.IDPlayRemoveEntity)
			movingBorderReply(t, barrier, "commands.execute.conditional.pass")
			removals = append(removals, barrier...)
			if _, ok := readPlayerSaveNBT(t, worldDir, name)["RootVehicle"].(map[string]any); !ok {
				t.Fatal("disconnect did not write a RootVehicle compound")
			}
			packets := capturePlayCommand(t, watcher, "save-all flush", server.IDPlayRemoveEntity)
			movingBorderReply(t, packets, "commands.save.success")
			uuid := assertBoatRootVehicleSave(t, worldDir, name, "mounted logout", boatPos)
			waitSourceBoatRemoval(t, ctx, watcher, boatID, append(removals, packets...))
			movingBorderReply(t, capturePlayCommand(t, watcher, "execute unless entity "+boat),
				"commands.execute.conditional.pass")
			_ = watcher.Close()
			stop()

			addr, stopRestart := endpoint.boot(t, dir)
			defer stopRestart()
			rejoined := compactSaveOpen(t, ctx, addr, 776, name)
			defer rejoined.Close()
			checkColdBoatRiderState(t, rejoined, boatUUID)
			if got := boatCommandUUID(t, rejoined, boat); got != boatUUID {
				t.Fatalf("rejoined boat UUID %s, want %s", got, boatUUID)
			}
			stopRestart()
			if got := assertBoatRootVehicleSave(t, worldDir, name, "mounted shutdown", boatPos); got != uuid {
				t.Fatalf("shutdown changed boat UUID from %x to %x", uuid, got)
			}
		})
	}
}

func TestNativeBoatRiderShutdownStaleRegionParity(t *testing.T) {
	const name = "BoatStopRider"
	const boat = "@e[type=minecraft:oak_boat,tag=TeleportBoat,limit=1]"
	const neighbor = "@e[type=minecraft:oak_boat,tag=RetainedBoat,limit=1]"
	for _, endpoint := range nativeBoatSaveEndpoints(t, name) {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 105*time.Second)
			defer cancel()
			dir := t.TempDir()
			worldDir := filepath.Join(dir, "world")
			addr, stop := endpoint.boot(t, dir)
			defer stop()
			watcher := compactSaveOpen(t, ctx, addr, 776, nativeBoatRiderObserver)
			defer watcher.Close()
			rider := compactSaveOpen(t, ctx, addr, 776, name)
			defer rider.Close()
			movingBorderReply(t, capturePlayCommand(t, watcher, "tick freeze"), "commands.tick.status.frozen")
			movingBorderReply(t, capturePlayCommand(t, watcher, "tp @s 14.5 -54 4.5 0 0"), "commands.teleport.success.location.single")
			movingBorderReply(t, capturePlayCommand(t, rider, "tp @s 6.5 -54 4.5 0 0"), "commands.teleport.success.location.single")
			boatID := summonTeleportBoat(t, ctx, watcher, [3]float64{22.5, -54, 7.5})
			boatUUID := boatCommandUUID(t, watcher, boat)
			movingBorderReply(t, capturePlayCommand(t, watcher, `summon minecraft:oak_boat 23.5 -54 7.5 {Tags:["RetainedBoat"],NoGravity:1b}`),
				"commands.summon.success")
			neighborUUID := boatCommandUUID(t, watcher, neighbor)
			movingBorderReply(t, capturePlayCommand(t, watcher, "save-all flush"), "commands.save.success")
			assertBoatRegionRoots(t, worldDir, [2]int32{1, 0}, boatUUID, neighborUUID)

			movingBorderReply(t, capturePlayCommand(t, watcher, "tp "+boat+" 6.5 -54 7.5 0 0"),
				"commands.teleport.success.location.single")
			movingBorderReply(t, capturePlayCommand(t, rider, "ride @s mount "+boat), "commands.ride.mount.success")
			waitTeleportPassengers(t, ctx, watcher, boatID, []int32{rider.EntityID}, nil)
			stop()
			assertBoatRootVehicleSave(t, worldDir, name, "mounted shutdown after unmounted save", [3]float64{6.5, -54, 7.5})
			assertBoatRegionRoots(t, worldDir, [2]int32{1, 0}, neighborUUID)

			addr, stopRestart := endpoint.boot(t, dir)
			defer stopRestart()
			rejoined := compactSaveOpen(t, ctx, addr, 776, name)
			defer rejoined.Close()
			checkColdBoatRiderState(t, rejoined, boatUUID)
			if got := boatCommandUUID(t, rejoined, boat); got != boatUUID {
				t.Fatalf("rejoined boat UUID %s, want %s", got, boatUUID)
			}
		})
	}
}

func assertBoatRegionRoots(t *testing.T, worldDir string, chunk [2]int32, want ...string) {
	t.Helper()
	chunks, err := world.LoadEntityRegionChunks(world.DimensionDir(worldDir, "minecraft:overworld"))
	if err != nil {
		t.Fatal(err)
	}
	var roots []string
	for _, row := range chunks[chunk] {
		if row["id"] != "minecraft:oak_boat" {
			continue
		}
		uuid, ok := row["UUID"].([]int32)
		if !ok || len(uuid) != 4 {
			t.Fatalf("invalid boat UUID in old entity region: %+v", row["UUID"])
		}
		roots = append(roots, fmt.Sprintf("[I; %d, %d, %d, %d]", uuid[0], uuid[1], uuid[2], uuid[3]))
	}
	slices.Sort(roots)
	slices.Sort(want)
	if !slices.Equal(roots, want) {
		t.Fatalf("old entity column boat UUIDs %v, want %v", roots, want)
	}
	t.Logf("old entity column boat UUIDs %v", roots)
}

func TestLegacyNativeBoatInlineRiderParity(t *testing.T) {
	const name = "LegacyBoatRider"
	boatUUID := []int32{1492129071, -1558905223, -1792541933, 50312170}
	uuidText := fmt.Sprintf("[I; %d, %d, %d, %d]", boatUUID[0], boatUUID[1], boatUUID[2], boatUUID[3])
	boatPos := [3]float64{6.5, -54, 7.5}
	for _, endpoint := range nativeBoatSaveEndpoints(t, name) {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
			defer cancel()
			dir := t.TempDir()
			worldDir := filepath.Join(dir, "world")
			writeNativeBoatRiderFixture(t, worldDir, name, boatUUID, 6.5, true)
			addr, stop := endpoint.boot(t, dir)
			defer stop()
			rider := compactSaveOpen(t, ctx, addr, 776, name)
			defer rider.Close()
			checkColdBoatRider(t, ctx, addr, rider, uuidText)
			health := movingBorderReply(t, capturePlayCommand(t, rider, "data get entity @s Health"), "commands.data.entity.query")
			if len(health) != 2 || playerRotationTextBB(health[1]) != "20.0f" {
				t.Fatalf("cold rider health %+v, want 20.0f from the player file", health)
			}
			t.Logf("cold rider health %s", playerRotationTextBB(health[1]))
			stop()
			assertBoatRootVehicleSave(t, worldDir, name, "normalized mounted save", boatPos)
		})
	}
}

func writeNativeBoatRiderFixture(t *testing.T, worldDir, name string, boatUUID []int32, x float64, inline bool) {
	t.Helper()
	playerUUID := server.OfflineUUID(name)
	player := coldMotionUUIDNBT(playerUUID)
	rotation := nbt.List{Elem: nbt.TagFloat, Items: []any{float32(0), float32(0)}}
	boat := map[string]any{
		"id": "minecraft:oak_boat", "UUID": boatUUID, "NoGravity": int8(1),
		"Pos":      nbt.List{Elem: nbt.TagDouble, Items: []any{x, -54.0, 7.5}},
		"Rotation": rotation,
		"Tags":     nbt.List{Elem: nbt.TagString, Items: []any{"TeleportBoat"}},
	}
	if inline {
		// The old writer included the player as a regular entity here.
		boat["Passengers"] = nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{
			"id": "minecraft:player", "UUID": player, "Health": float32(3),
			"Pos":      nbt.List{Elem: nbt.TagDouble, Items: []any{3.0, -55.0, 9.0}},
			"Rotation": rotation,
		}}}
	}
	root := map[string]any{
		"DataVersion":    int32(world.DataVersion26_2),
		"Dimension":      "minecraft:overworld",
		"UUID":           player,
		"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{x, -54.4125, 7.5}},
		"Rotation":       rotation,
		"Health":         float32(20),
		"playerGameType": int32(server.GameModeSurvival),
		"RootVehicle": map[string]any{
			"Attach": boatUUID,
			"Entity": boat,
		},
	}
	var data bytes.Buffer
	compressed := gzip.NewWriter(&data)
	if err := nbt.WriteNamed(compressed, "", root); err != nil {
		t.Fatal(err)
	}
	if err := compressed.Close(); err != nil {
		t.Fatal(err)
	}
	playerDir := filepath.Join(worldDir, "players", "data")
	if err := os.MkdirAll(playerDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(playerDir, server.DashUUID(playerUUID)+".dat"), data.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func nativeBoatRegionFixture(id []int32, x float64, tag string) map[string]any {
	return map[string]any{
		"id": "minecraft:oak_boat", "UUID": id, "NoGravity": int8(1),
		"Pos":  nbt.List{Elem: nbt.TagDouble, Items: []any{x, -54.0, 7.5}},
		"Tags": nbt.List{Elem: nbt.TagString, Items: []any{tag}},
	}
}

func TestNativeBoatDuplicateRegionColdJoinParity(t *testing.T) {
	const name = "BoatRegionRider"
	const boat = "@e[type=minecraft:oak_boat,tag=TeleportBoat,limit=1]"
	const stale = "@e[type=minecraft:oak_boat,tag=StaleBoat,limit=1]"
	const neighbor = "@e[type=minecraft:oak_boat,tag=RetainedBoat,limit=1]"
	boatUUID := []int32{1492129071, -1558905223, -1792541933, 50312170}
	neighborUUID := []int32{731653592, -146097016, -1894509874, 394297887}
	boatText := "[I; 1492129071, -1558905223, -1792541933, 50312170]"
	neighborText := "[I; 731653592, -146097016, -1894509874, 394297887]"
	cases := []struct {
		name                    string
		column                  [2]int32
		riderX, oldX, neighborX float64
		forceFirst, keepOld     bool
	}{
		{"cold-distant", [2]int32{6, 0}, 6.5, 96.5, 100.5, false, false},
		{"resident-distant", [2]int32{6, 0}, 6.5, 96.5, 100.5, true, true},
		{"cold-opening", [2]int32{0, 0}, 6.5, 12.5, 2.5, false, true},
		{"remote-opening", [2]int32{64, 0}, 1030.5, 1036.5, 1026.5, false, true},
	}
	for _, endpoint := range nativeBoatSaveEndpoints(t, name) {
		for _, tc := range cases {
			t.Run(endpoint.name+"/"+tc.name, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 65*time.Second)
				defer cancel()
				dir := t.TempDir()
				worldDir := filepath.Join(dir, "world")
				writeNativeBoatRiderFixture(t, worldDir, name, boatUUID, tc.riderX, false)
				if err := world.MergeEntityRegions(world.DimensionDir(worldDir, "minecraft:overworld"), world.RegionDeflate,
					map[[2]int32][]map[string]any{tc.column: {nativeBoatRegionFixture(boatUUID, tc.oldX, "StaleBoat"), nativeBoatRegionFixture(neighborUUID, tc.neighborX, "RetainedBoat")}},
				); err != nil {
					t.Fatal(err)
				}
				assertBoatRegionRoots(t, worldDir, tc.column, boatText, neighborText)
				addr, stop := endpoint.boot(t, dir)
				defer stop()
				if tc.forceFirst {
					watcher := compactSaveOpen(t, ctx, addr, 776, nativeBoatRiderObserver)
					defer watcher.Close()
					movingBorderReply(t, capturePlayCommand(t, watcher, "forceload add 96 7"), "commands.forceload.added.single")
					movingBorderReply(t, capturePlayCommand(t, watcher, "tp @s 95.5 -54 4.5 0 0"), "commands.teleport.success.location.single")
					pollWireFeedback(t, ctx, watcher, "data get entity "+stale+" UUID", "commands.data.entity.query",
						func(reply string) bool { return strings.Contains(reply, "1492129071") })
				}
				rider := compactSaveOpen(t, ctx, addr, 776, name)
				defer rider.Close()
				if tc.keepOld {
					movingBorderReply(t, capturePlayCommand(t, rider, "data get entity @s RootVehicle.Attach"),
						"arguments.nbtpath.nothing_found")
					if got := boatCommandUUID(t, rider, stale); got != boatText {
						t.Fatalf("resident boat UUID %s, want %s", got, boatText)
					}
					args := movingBorderReply(t, capturePlayCommand(t, rider, "data get entity "+stale+" Pos"), "commands.data.entity.query")
					wantPos := fmt.Sprintf("[%.1fd, -54.0d, 7.5d]", tc.oldX)
					if len(args) != 2 || playerRotationTextBB(args[1]) != wantPos {
						t.Fatalf("original boat position receipt %#v, want %s", args, wantPos)
					}
					movingBorderReply(t, capturePlayCommand(t, rider, "execute unless entity "+boat), "commands.execute.conditional.pass")
					stop()
					if root, ok := readPlayerSaveNBT(t, worldDir, name)["RootVehicle"]; ok {
						t.Fatalf("unmounted player saved a RootVehicle: %v", root)
					}
					assertBoatRegionRoots(t, worldDir, tc.column, boatText, neighborText)
					return
				}
				checkColdBoatRiderState(t, rider, boatText)
				if got := boatCommandUUID(t, rider, boat); got != boatText {
					t.Fatalf("restored boat UUID %s, want %s", got, boatText)
				}
				movingBorderReply(t, capturePlayCommand(t, rider, fmt.Sprintf("forceload add %d 7", int(tc.oldX))), "commands.forceload.added.single")
				pollWireFeedback(t, ctx, rider, "data get entity "+neighbor+" UUID", "commands.data.entity.query",
					func(reply string) bool { return strings.Contains(reply, "731653592") })
				movingBorderReply(t, capturePlayCommand(t, rider, "execute unless entity "+stale), "commands.execute.conditional.pass")
				stop()
				assertBoatRootVehicleSave(t, worldDir, name, "resolved duplicate", [3]float64{6.5, -54, 7.5})
				assertBoatRegionRoots(t, worldDir, tc.column, neighborText)
			})
		}
	}
}

func TestNativeBoatMultipleRegionDuplicatesColdJoinParity(t *testing.T) {
	const name = "BoatMultipleCold"
	const stale = "@e[type=minecraft:oak_boat,tag=MultiStale]"
	const recovered = "@e[type=minecraft:oak_boat,tag=TeleportBoat,limit=1]"
	boatID := []int32{1492129071, -1558905223, -1792541933, 50312170}
	boatText := "[I; 1492129071, -1558905223, -1792541933, 50312170]"
	type column struct {
		chunk        [2]int32
		neighborTag  string
		neighborID   []int32
		neighborText string
	}
	columns := []column{
		{[2]int32{6, 0}, "FirstNeighbor", []int32{731653592, -146097016, -1894509874, 394297887}, "[I; 731653592, -146097016, -1894509874, 394297887]"},
		{[2]int32{33, 0}, "SecondNeighbor", []int32{122754743, 151674411, -113815776, -264071561}, "[I; 122754743, 151674411, -113815776, -264071561]"},
	}
	for _, endpoint := range nativeBoatSaveEndpoints(t, name) {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 80*time.Second)
			defer cancel()
			dir := t.TempDir()
			worldDir := filepath.Join(dir, "world")
			writeNativeBoatRiderFixture(t, worldDir, name, boatID, 6.5, false)
			rows := make(map[[2]int32][]map[string]any, len(columns))
			for _, col := range columns {
				x := float64(col.chunk[0] * 16)
				rows[col.chunk] = []map[string]any{nativeBoatRegionFixture(boatID, x+.5, "MultiStale"),
					nativeBoatRegionFixture(col.neighborID, x+4.5, col.neighborTag)}
			}
			if err := world.MergeEntityRegions(world.DimensionDir(worldDir, "minecraft:overworld"), world.RegionDeflate, rows); err != nil {
				t.Fatal(err)
			}
			for _, col := range columns {
				assertBoatRegionRoots(t, worldDir, col.chunk, boatText, col.neighborText)
			}
			addr, stop := endpoint.boot(t, dir)
			defer stop()
			rider := compactSaveOpen(t, ctx, addr, 776, name)
			defer rider.Close()
			checkColdBoatRiderState(t, rider, boatText)
			if uuid := boatCommandUUID(t, rider, recovered); uuid != boatText {
				t.Fatalf("restored boat UUID %s, want %s", uuid, boatText)
			}
			for _, col := range columns {
				movingBorderReply(t, capturePlayCommand(t, rider, fmt.Sprintf("forceload add %d 7", col.chunk[0]*16)), "commands.forceload.added.single")
				neighbor := "@e[type=minecraft:oak_boat,tag=" + col.neighborTag + ",limit=1]"
				pollWireFeedback(t, ctx, rider, "data get entity "+neighbor+" UUID", "commands.data.entity.query",
					func(reply string) bool { return strings.Contains(reply, fmt.Sprint(col.neighborID[0])) })
				if got := boatCommandUUID(t, rider, neighbor); got != col.neighborText {
					t.Fatalf("neighbor in column %v has UUID %s, want %s", col.chunk, got, col.neighborText)
				}
			}
			movingBorderReply(t, capturePlayCommand(t, rider, "execute unless entity "+stale), "commands.execute.conditional.pass")
			stop()
			assertBoatRootVehicleSave(t, worldDir, name, "resolved duplicates", [3]float64{6.5, -54, 7.5})
			for _, col := range columns {
				assertBoatRegionRoots(t, worldDir, col.chunk, col.neighborText)
			}
		})
	}
}

func TestNativeBoatSameColumnDuplicateRootsColdJoinParity(t *testing.T) {
	const name = "BoatSameColumn"
	const recovered = "@e[type=minecraft:oak_boat,tag=TeleportBoat,limit=1]"
	const stale = "@e[type=minecraft:oak_boat,tag=SameColumnStale]"
	const neighbor = "@e[type=minecraft:oak_boat,tag=SameColumnNeighbor,limit=1]"
	const boatText = "[I; 1492129071, -1558905223, -1792541933, 50312170]"
	const neighborText = "[I; 731653592, -146097016, -1894509874, 394297887]"
	boatID := []int32{1492129071, -1558905223, -1792541933, 50312170}
	neighborID := []int32{731653592, -146097016, -1894509874, 394297887}
	column := [2]int32{6, 0}
	for _, endpoint := range nativeBoatSaveEndpoints(t, name) {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 65*time.Second)
			defer cancel()
			dir := t.TempDir()
			worldDir := filepath.Join(dir, "world")
			writeNativeBoatRiderFixture(t, worldDir, name, boatID, 6.5, false)
			rows := map[[2]int32][]map[string]any{column: {
				nativeBoatRegionFixture(boatID, 96.5, "SameColumnStale"),
				nativeBoatRegionFixture(boatID, 100.5, "SameColumnStale"),
				nativeBoatRegionFixture(neighborID, 104.5, "SameColumnNeighbor"),
			}}
			if err := world.MergeEntityRegions(world.DimensionDir(worldDir, "minecraft:overworld"), world.RegionDeflate, rows); err != nil {
				t.Fatal(err)
			}
			assertBoatRegionRoots(t, worldDir, column, boatText, boatText, neighborText)
			addr, stop := endpoint.boot(t, dir)
			defer stop()
			rider := compactSaveOpen(t, ctx, addr, 776, name)
			defer rider.Close()
			checkColdBoatRiderState(t, rider, boatText)
			if got := boatCommandUUID(t, rider, recovered); got != boatText {
				t.Fatalf("restored boat UUID %s, want %s", got, boatText)
			}
			movingBorderReply(t, capturePlayCommand(t, rider, "forceload add 96 7"), "commands.forceload.added.single")
			pollWireFeedback(t, ctx, rider, "data get entity "+neighbor+" UUID", "commands.data.entity.query",
				func(reply string) bool { return strings.Contains(reply, "731653592") })
			if got := boatCommandUUID(t, rider, neighbor); got != neighborText {
				t.Fatalf("neighbor UUID %s, want %s", got, neighborText)
			}
			movingBorderReply(t, capturePlayCommand(t, rider, "execute unless entity "+stale), "commands.execute.conditional.pass")
			stop()
			assertBoatRootVehicleSave(t, worldDir, name, "resolved same-column duplicates", [3]float64{6.5, -54, 7.5})
			assertBoatRegionRoots(t, worldDir, column, neighborText)
		})
	}
}

func TestNativeBoatSameColumnActivationOrderParity(t *testing.T) {
	const name = "BoatSlotOrder"
	const uuidToken = "58f0152f-a314-fe79-9527-fb1302ffb3ea"
	const boatText = "[I; 1492129071, -1558905223, -1792541933, 50312170]"
	const neighborText = "[I; 731653592, -146097016, -1894509874, 394297887]"
	const neighbor = "@e[type=minecraft:oak_boat,tag=SlotNeighbor,limit=1]"
	boatID := []int32{1492129071, -1558905223, -1792541933, 50312170}
	neighborID := []int32{731653592, -146097016, -1894509874, 394297887}
	column := [2]int32{6, 0}
	for _, endpoint := range nativeBoatSaveEndpoints(t, name) {
		for _, reverse := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/reversed=%t", endpoint.name, reverse), func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 75*time.Second)
				defer cancel()
				dir := t.TempDir()
				worldDir := filepath.Join(dir, "world")
				dimDir := world.DimensionDir(worldDir, "minecraft:overworld")
				writeNativeBoatRiderFixture(t, worldDir, name, boatID, 6.5, false)
				first := nativeBoatRegionFixture(boatID, 96.5, "SlotBoatA")
				second := nativeBoatRegionFixture(boatID, 100.5, "SlotBoatB")
				firstX, secondX, secondTag := 96.5, 100.5, "SlotBoatB"
				if reverse {
					first, second = second, first
					firstX, secondX, secondTag = secondX, firstX, "SlotBoatA"
				}
				rows := map[[2]int32][]map[string]any{column: {first, second,
					nativeBoatRegionFixture(neighborID, 104.5, "SlotNeighbor")}}
				if err := world.MergeEntityRegions(dimDir, world.RegionDeflate, rows); err != nil {
					t.Fatal(err)
				}
				assertBoatRegionRoots(t, worldDir, column, boatText, boatText, neighborText)
				addr, stop := endpoint.boot(t, dir)
				defer stop()
				watcher := compactSaveOpen(t, ctx, addr, 776, nativeBoatRiderObserver)
				defer watcher.Close()
				expectNativeBoatLookup(t, watcher, "data get entity "+uuidToken+" Pos", "argument.entity.notfound.entity", "")
				movingBorderReply(t, capturePlayCommand(t, watcher, "save-all flush"), "commands.save.success")
				checkNativeBoatSlotPositions(t, dimDir, column, boatID, firstX, secondX)
				movingBorderReply(t, capturePlayCommand(t, watcher, "forceload add 96 7"), "commands.forceload.added.single")
				pollWireFeedback(t, ctx, watcher, "data get entity "+neighbor+" UUID", "commands.data.entity.query",
					func(reply string) bool { return strings.Contains(reply, "731653592") })
				expectNativeBoatLookup(t, watcher, "data get entity "+uuidToken+" Pos", "commands.data.entity.query",
					fmt.Sprintf("[%.1fd, -54.0d, 7.5d]", firstX))
				expectNativeBoatLookup(t, watcher, "execute unless entity @e[tag="+secondTag+"]", "commands.execute.conditional.pass", "")
				rider := compactSaveOpen(t, ctx, addr, 776, name)
				defer rider.Close()
				movingBorderReply(t, capturePlayCommand(t, rider, "data get entity @s RootVehicle.Attach"), "arguments.nbtpath.nothing_found")
				movingBorderReply(t, capturePlayCommand(t, rider, "save-all flush"), "commands.save.success")
				stop()
				if root, ok := readPlayerSaveNBT(t, worldDir, name)["RootVehicle"]; ok {
					t.Fatalf("unmounted player saved a RootVehicle: %v", root)
				}
				assertBoatRegionRoots(t, worldDir, column, boatText, neighborText)
				checkNativeBoatSlotPositions(t, dimDir, column, boatID, firstX)
			})
		}
	}
}

func checkNativeBoatSlotPositions(t *testing.T, dimDir string, column [2]int32, boatID []int32, want ...float64) {
	t.Helper()
	rows, err := world.LoadEntityRegionChunk(dimDir, column)
	if err != nil {
		t.Fatal(err)
	}
	var xs []float64
	for _, row := range rows {
		if uuid, _ := row["UUID"].([]int32); !slices.Equal(uuid, boatID) {
			continue
		}
		pos, _ := row["Pos"].(nbt.List)
		if pos.Elem != nbt.TagDouble || len(pos.Items) != 3 || pos.Items[1] != -54.0 || pos.Items[2] != 7.5 {
			t.Fatalf("unexpected saved boat position %#v", pos)
		}
		xs = append(xs, pos.Items[0].(float64))
	}
	if !slices.Equal(xs, want) {
		t.Fatalf("saved duplicate boat X positions %v, want %v", xs, want)
	}
	t.Logf("saved duplicate boat X positions %v", xs)
}

func TestNativeBoatResidentAndColdRegionDuplicatesParity(t *testing.T) {
	const name = "BoatMixedRegion"
	const uuidToken = "58f0152f-a314-fe79-9527-fb1302ffb3ea"
	const resident = "@e[type=minecraft:oak_boat,tag=ResidentDuplicate,limit=1]"
	const cold = "@e[type=minecraft:oak_boat,tag=ColdDuplicate,limit=1]"
	const farNeighbor = "@e[type=minecraft:oak_boat,tag=FarNeighbor,limit=1]"
	const boatText = "[I; 1492129071, -1558905223, -1792541933, 50312170]"
	const firstText = "[I; 731653592, -146097016, -1894509874, 394297887]"
	const secondText = "[I; 122754743, 151674411, -113815776, -264071561]"
	boatID := []int32{1492129071, -1558905223, -1792541933, 50312170}
	near, far := [2]int32{6, 0}, [2]int32{33, 0}
	for _, endpoint := range nativeBoatSaveEndpoints(t, name) {
		for _, activation := range []string{"forced", "movement"} {
			for _, retireResident := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/removed=%t", endpoint.name, activation, retireResident), func(t *testing.T) {
					ctx, cancel := context.WithTimeout(t.Context(), 80*time.Second)
					defer cancel()
					dir := t.TempDir()
					worldDir := filepath.Join(dir, "world")
					writeNativeBoatRiderFixture(t, worldDir, name, boatID, 6.5, false)
					rows := map[[2]int32][]map[string]any{
						near: {nativeBoatRegionFixture(boatID, 96.5, "ResidentDuplicate"),
							nativeBoatRegionFixture([]int32{731653592, -146097016, -1894509874, 394297887}, 100.5, "NearNeighbor")},
						far: {nativeBoatRegionFixture(boatID, 528.5, "ColdDuplicate"),
							nativeBoatRegionFixture([]int32{122754743, 151674411, -113815776, -264071561}, 532.5, "FarNeighbor")},
					}
					if err := world.MergeEntityRegions(world.DimensionDir(worldDir, "minecraft:overworld"), world.RegionDeflate, rows); err != nil {
						t.Fatal(err)
					}
					assertBoatRegionRoots(t, worldDir, near, boatText, firstText)
					assertBoatRegionRoots(t, worldDir, far, boatText, secondText)
					addr, stop := endpoint.boot(t, dir)
					defer stop()
					watcher := compactSaveOpen(t, ctx, addr, 776, nativeBoatRiderObserver)
					defer watcher.Close()
					expectNativeBoatLookup(t, watcher, "execute unless entity "+resident, "commands.execute.conditional.pass", "")
					expectNativeBoatLookup(t, watcher, "data get entity "+uuidToken+" Pos", "argument.entity.notfound.entity", "")
					movingBorderReply(t, capturePlayCommand(t, watcher, "forceload add 96 7"), "commands.forceload.added.single")
					pollWireFeedback(t, ctx, watcher, "data get entity "+resident+" UUID", "commands.data.entity.query",
						func(reply string) bool { return strings.Contains(reply, "1492129071") })
					if got := boatCommandUUID(t, watcher, resident); got != boatText {
						t.Fatalf("resident boat has UUID %s, want %s", got, boatText)
					}
					expectNativeBoatLookup(t, watcher, "execute unless entity "+cold, "commands.execute.conditional.pass", "")
					expectNativeBoatLookup(t, watcher, "data get entity "+uuidToken+" Pos", "commands.data.entity.query", "[96.5d, -54.0d, 7.5d]")
					expectNativeBoatLookup(t, watcher, "rotate "+uuidToken+" 0 0", "commands.rotate.success", "")
					rider := compactSaveOpen(t, ctx, addr, 776, name)
					defer rider.Close()
					playerID := server.OfflineUUID(name)
					words := coldMotionUUIDNBT(playerID)
					expectNativeBoatLookup(t, watcher, "data get entity "+server.DashUUID(playerID)+" UUID",
						"commands.data.entity.query", fmt.Sprintf("[I; %d, %d, %d, %d]", words[0], words[1], words[2], words[3]))
					movingBorderReply(t, capturePlayCommand(t, rider, "data get entity @s RootVehicle.Attach"), "arguments.nbtpath.nothing_found")
					if retireResident {
						movingBorderReply(t, capturePlayCommand(t, watcher, "kill "+resident), "commands.kill.success.single")
						expectNativeBoatLookup(t, rider, "execute unless entity "+cold, "commands.execute.conditional.pass", "")
						expectNativeBoatLookup(t, rider, "data get entity "+uuidToken+" Pos", "argument.entity.notfound.entity", "")
					}
					if activation == "movement" {
						activateNativeBoatMovementColumn(t, ctx, rider, cold)
					} else {
						movingBorderReply(t, capturePlayCommand(t, rider, "forceload add 528 7"), "commands.forceload.added.single")
					}
					pollWireFeedback(t, ctx, rider, "data get entity "+farNeighbor+" UUID", "commands.data.entity.query",
						func(reply string) bool { return strings.Contains(reply, "122754743") })
					if got := boatCommandUUID(t, rider, farNeighbor); got != secondText {
						t.Fatalf("far neighbor has UUID %s, want %s", got, secondText)
					}
					if retireResident {
						if got := boatCommandUUID(t, rider, cold); got != boatText {
							t.Fatalf("activated cold copy has UUID %s, want %s", got, boatText)
						}
						movingBorderReply(t, capturePlayCommand(t, rider, "execute unless entity "+resident), "commands.execute.conditional.pass")
						expectNativeBoatLookup(t, rider, "data get entity "+uuidToken+" Pos", "commands.data.entity.query", "[528.5d, -54.0d, 7.5d]")
					} else {
						movingBorderReply(t, capturePlayCommand(t, rider, "execute unless entity "+cold), "commands.execute.conditional.pass")
						if got := boatCommandUUID(t, rider, resident); got != boatText {
							t.Fatalf("resident UUID after loading the far column is %s, want %s", got, boatText)
						}
					}
					if activation == "movement" {
						checkNativeBoatMovementPairing(t, ctx, rider, boatID,
							[]int32{122754743, 151674411, -113815776, -264071561}, retireResident)
					}
					movingBorderReply(t, capturePlayCommand(t, rider, "save-all flush"), "commands.save.success")
					stop()
					if root, ok := readPlayerSaveNBT(t, worldDir, name)["RootVehicle"]; ok {
						t.Fatalf("unmounted player saved a RootVehicle: %v", root)
					}
					if retireResident {
						assertBoatRegionRoots(t, worldDir, near, firstText)
						assertBoatRegionRoots(t, worldDir, far, boatText, secondText)
					} else {
						assertBoatRegionRoots(t, worldDir, near, boatText, firstText)
						assertBoatRegionRoots(t, worldDir, far, secondText)
					}
				})
			}
		}
	}
}

func activateNativeBoatMovementColumn(t *testing.T, ctx context.Context, rider *conformance.PlayClient, cold string) {
	t.Helper()
	movingBorderReply(t, capturePlayCommand(t, rider, "tp @s 479.5 -60 7.5 0 0"), "commands.teleport.success.location.single")
	expectNativeBoatLookup(t, rider, "execute unless entity "+cold, "commands.execute.conditional.pass", "")
	if err := rider.Move(480.5, -60, 7.5, 0, 0, true); err != nil {
		t.Fatal(err)
	}
	var column bool
	if _, err := rider.WaitPacket(ctx, func(packet conformance.Packet) bool {
		if packet.ID == server.IDPlayChunkData && len(packet.Data) >= 8 &&
			binary.BigEndian.Uint32(packet.Data[:4]) == 33 && binary.BigEndian.Uint32(packet.Data[4:8]) == 0 {
			column = true
		}
		return column && packet.ID == server.IDPlayChunkBatchDone
	}); err != nil {
		t.Fatalf("movement did not deliver entity column (33, 0): %v", err)
	}
}

func checkNativeBoatMovementPairing(t *testing.T, ctx context.Context, rider *conformance.PlayClient, boat, neighbor []int32, wantBoat bool) {
	t.Helper()
	var boatSeen, neighborSeen bool
	observe := func(packet conformance.Packet) bool {
		if packet.ID != server.IDPlaySpawnEntity {
			return false
		}
		r := protocol.NewPacketReader(packet.Data)
		_, idErr := r.VarInt()
		uuid, uuidErr := r.UUID()
		if idErr != nil || uuidErr != nil {
			t.Fatal("malformed entity spawn while entering duplicate boat column")
		}
		words := coldMotionUUIDNBT(uuid)
		boatSeen = boatSeen || slices.Equal(words, boat)
		neighborSeen = neighborSeen || slices.Equal(words, neighbor)
		return neighborSeen && (!wantBoat || boatSeen)
	}
	for _, packet := range capturePlayCommand(t, rider, "tp @s 527.5 -60 4.5 0 0", server.IDPlaySpawnEntity) {
		observe(packet)
	}
	if !neighborSeen || wantBoat && !boatSeen {
		if _, err := rider.WaitPacket(ctx, observe); err != nil {
			t.Fatalf("arrival entity pairing: boat=%t neighbor=%t: %v", boatSeen, neighborSeen, err)
		}
	}
	for _, packet := range capturePlayCommand(t, rider, "time query gametime", server.IDPlaySpawnEntity) {
		observe(packet)
	}
	if boatSeen != wantBoat {
		t.Fatalf("arrival boat pairing = %t, want %t", boatSeen, wantBoat)
	}
}

func expectNativeBoatLookup(t *testing.T, client *conformance.PlayClient, command, wantKey, wantText string) {
	t.Helper()
	var keys []string
	for _, packet := range capturePlayCommand(t, client, command) {
		if packet.ID != server.IDPlaySystemChatCB {
			continue
		}
		key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", packet.ID, packet.Data))
		if !ok {
			continue
		}
		keys = append(keys, key)
		if key != wantKey {
			continue
		}
		if wantText != "" && (len(args) != 2 || playerRotationTextBB(args[1]) != wantText) {
			t.Errorf("%q received %#v, want %s", command, args, wantText)
		}
		return
	}
	t.Errorf("%q received %v, want %s", command, keys, wantKey)
}

func TestNativeBoatRiderColdJoinParity(t *testing.T) {
	const name = "NativeBoatRider"
	const boat = "@e[type=minecraft:oak_boat,tag=TeleportBoat,limit=1]"
	jar := blackboxJar(t)
	port, ok := freePort()
	if !ok {
		t.Skip("loopback unavailable")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	props := map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2", "generate-structures": "false"}
	ops := map[string]string{"ops.json": opsJSONFor(name, nativeBoatRiderObserver)}
	source := t.TempDir()
	addr, say, wait := vanillaConsole(t, jar, port, props, ops, source)
	rider := compactSaveOpen(t, ctx, addr, 776, name)
	defer rider.Close()
	movingBorderReply(t, capturePlayCommand(t, rider, "tick freeze"), "commands.tick.status.frozen")
	movingBorderReply(t, capturePlayCommand(t, rider, "tp @s 6.5 -54 4.5 0 0"), "commands.teleport.success.location.single")
	boatPos := [3]float64{6.5, -54, 7.5}
	boatID := summonTeleportBoat(t, ctx, rider, boatPos)
	boatUUID := boatCommandUUID(t, rider, boat)
	passengerID := server.LatestVersion().IDs.PlaySetPassengers
	packets := capturePlayCommand(t, rider, "ride @s mount "+boat, passengerID)
	movingBorderReply(t, packets, "commands.ride.mount.success")
	mounted := []int32{rider.EntityID}
	if !slices.ContainsFunc(packets, func(p conformance.Packet) bool {
		passengers, ok := teleportPassengerList(t, p, boatID)
		return ok && slices.Equal(passengers, mounted)
	}) {
		waitTeleportPassengers(t, ctx, rider, boatID, mounted, nil)
	}
	movingBorderReply(t, capturePlayCommand(t, rider, "save-all flush"), "commands.save.success")
	worldDir := filepath.Join(source, "world")
	uuid := assertBoatRootVehicleSave(t, worldDir, name, "official save", boatPos)
	control := t.TempDir()
	candidate := filepath.Join(t.TempDir(), "world")
	cpWorld(t, worldDir, filepath.Join(control, "world"))
	cpWorld(t, worldDir, candidate)
	_ = rider.Close()
	say("stop")
	if code := wait(); code != 0 {
		t.Fatalf("official source exited %d:\n%s", code, vanillaLogTailText(source))
	}

	t.Run("vanilla", func(t *testing.T) {
		defer func() {
			if t.Failed() {
				t.Logf("official restart log:\n%s", vanillaLogTailText(control))
			}
		}()
		port, ok := freePort()
		if !ok {
			t.Fatal("no loopback port for official readback")
		}
		addr, stop := startVanillaInDir(t, jar, port, props, ops, control)
		defer stop()
		rejoined := compactSaveOpen(t, ctx, addr, 776, name)
		defer rejoined.Close()
		checkColdBoatRider(t, ctx, addr, rejoined, boatUUID)
		if got := boatCommandUUID(t, rejoined, boat); got != boatUUID {
			t.Fatalf("rejoined boat UUID %s, want %s", got, boatUUID)
		}
	})
	t.Run("mc-go", func(t *testing.T) {
		runtime, addr, stop := nativeSavePublicServer(t, candidate)
		defer stop()
		rejoined := compactSaveOpen(t, ctx, addr, 776, name)
		defer rejoined.Close()
		checkColdBoatRider(t, ctx, addr, rejoined, boatUUID)
		if got := boatCommandUUID(t, rejoined, boat); got != boatUUID {
			t.Fatalf("rejoined boat UUID %s, want %s", got, boatUUID)
		}
		if err := runtime.SaveWorld(); err != nil {
			t.Fatal(err)
		}
		if got := assertBoatRootVehicleSave(t, candidate, name, "Go SaveWorld", boatPos); got != uuid {
			t.Fatalf("Go SaveWorld changed boat UUID from %x to %x", uuid, got)
		}
		readback := t.TempDir()
		cpWorld(t, candidate, filepath.Join(readback, "world"))
		_ = rejoined.Close()
		stop()
		port, ok := freePort()
		if !ok {
			t.Fatal("no loopback port for Go-written readback")
		}
		addr, stopReadback := startVanillaInDir(t, jar, port, props, ops, readback)
		defer stopReadback()
		rejoined = compactSaveOpen(t, ctx, addr, 776, name)
		defer rejoined.Close()
		checkColdBoatRider(t, ctx, addr, rejoined, boatUUID)
	})
}

func assertBoatRootVehicleSave(t *testing.T, dir, name, label string, pos [3]float64) [16]byte {
	t.Helper()
	data := readPlayerSaveNBT(t, dir, name)
	root, ok := data["RootVehicle"].(map[string]any)
	if !ok {
		t.Fatalf("%s has no RootVehicle compound", label)
	}
	entity, _ := root["Entity"].(map[string]any)
	attach, _ := root["Attach"].([]int32)
	uuid, _ := entity["UUID"].([]int32)
	position, _ := entity["Pos"].(nbt.List)
	if entity["id"] != "minecraft:oak_boat" || len(uuid) != 4 || !slices.Equal(uuid, attach) ||
		position.Elem != nbt.TagDouble || !slices.Equal(position.Items, []any{pos[0], pos[1], pos[2]}) {
		t.Fatalf("%s RootVehicle %+v", label, root)
	}
	if _, ok := entity["Passengers"]; ok {
		t.Fatalf("%s wrote a passenger list inside the attached boat: %+v", label, entity["Passengers"])
	}
	riderPosition, _ := data["Pos"].(nbt.List)
	if riderPosition.Elem != nbt.TagDouble || !slices.Equal(riderPosition.Items, []any{pos[0], pos[1] - 0.4125, pos[2]}) {
		t.Fatalf("%s rider is not saved at the boat seat: %+v", label, riderPosition)
	}
	chunks, err := world.LoadEntityRegionChunks(world.DimensionDir(dir, "minecraft:overworld"))
	if err != nil {
		t.Fatal(err)
	}
	for _, rows := range chunks {
		for _, row := range rows {
			if id, _ := row["UUID"].([]int32); slices.Equal(id, uuid) {
				t.Fatalf("mounted boat UUID %v also exists in an entity region", uuid)
			}
		}
	}
	t.Logf("%s RootVehicle.Attach=%v id=%v Pos=%v", label, uuid, entity["id"], position.Items)
	var bytes [16]byte
	for i, part := range uuid {
		binary.BigEndian.PutUint32(bytes[i*4:], uint32(part))
	}
	return bytes
}

func checkColdBoatRider(t *testing.T, ctx context.Context, addr string, rider *conformance.PlayClient, uuidText string) {
	t.Helper()
	checkColdBoatRiderState(t, rider, uuidText)
	viewer := compactSaveOpen(t, ctx, addr, 776, nativeBoatRiderObserver)
	defer viewer.Close()
	packets := capturePlayCommand(t, viewer, "data get entity "+rider.Username()+" RootVehicle.Attach")
	args := movingBorderReply(t, packets, "commands.data.entity.query")
	if len(args) != 2 || playerRotationTextBB(args[1]) != uuidText {
		t.Fatalf("observer's rider attachment %+v, want %s", args, uuidText)
	}
	if got := boatCommandUUID(t, viewer, "@e[type=minecraft:oak_boat,tag=TeleportBoat,limit=1]"); got != uuidText {
		t.Fatalf("observer's boat UUID %s, want %s", got, uuidText)
	}
	t.Logf("observer read the rider's attachment and boat UUID %s", uuidText)
}

func checkColdBoatRiderState(t *testing.T, rider *conformance.PlayClient, uuidText string) {
	t.Helper()
	var syncs []endCreditsPose
	observe := func(p conformance.Packet) {
		if p.ID == server.IDPlaySyncPos {
			syncs = append(syncs, decodeEndCreditsPose(t, p.Data))
		}
	}
	for _, p := range rider.InitialPackets() {
		observe(p)
	}
	packets := capturePlayCommand(t, rider, "data get entity @s RootVehicle.Attach", server.IDPlaySyncPos)
	args := movingBorderReply(t, packets, "commands.data.entity.query")
	if len(args) != 2 || playerRotationTextBB(args[1]) != uuidText {
		t.Fatalf("cold rider RootVehicle.Attach %v, want %s", args, uuidText)
	}
	for _, p := range packets {
		observe(p)
	}
	pos := [3]float64{6.5, -54.4125, 7.5}
	if want := []endCreditsPose{{pos: pos}, {pos: pos, flags: 24}}; !slices.Equal(syncs, want) {
		t.Fatalf("cold rider syncs %+v, want %+v", syncs, want)
	}
	t.Logf("cold rider syncs %+v attached to %s", syncs, uuidText)
	movingBorderReply(t, capturePlayCommand(t, rider,
		"execute if dimension minecraft:overworld if entity @s[x=6.5,y=-54.4125,z=7.5,distance=..0.000001]"),
		"commands.execute.conditional.pass_count")
}
