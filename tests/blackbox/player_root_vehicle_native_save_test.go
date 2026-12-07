//go:build blackbox

package blackbox

import (
	"context"
	"encoding/binary"
	"path/filepath"
	"slices"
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

func TestNativeBoatRiderLogoutParity(t *testing.T) {
	const name = "BoatLogoutRider"
	const boat = "@e[type=minecraft:oak_boat,tag=TeleportBoat,limit=1]"
	jar := blackboxJar(t)
	props := map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2", "generate-structures": "false"}
	ops := map[string]string{"ops.json": opsJSONFor(name, nativeBoatRiderObserver)}
	for _, endpoint := range []struct {
		name string
		boot func(*testing.T, string) (string, func())
	}{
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
	} {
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
		checkColdBoatRider(t, ctx, addr, rejoined, uuid, boatUUID)
		if got := boatCommandUUID(t, rejoined, boat); got != boatUUID {
			t.Fatalf("rejoined boat UUID %s, want %s", got, boatUUID)
		}
	})
	t.Run("mc-go", func(t *testing.T) {
		runtime, addr, stop := nativeSavePublicServer(t, candidate)
		defer stop()
		rejoined := compactSaveOpen(t, ctx, addr, 776, name)
		defer rejoined.Close()
		checkColdBoatRider(t, ctx, addr, rejoined, uuid, boatUUID)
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
		checkColdBoatRider(t, ctx, addr, rejoined, uuid, boatUUID)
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

func checkColdBoatRider(t *testing.T, ctx context.Context, addr string, rider *conformance.PlayClient, uuid [16]byte, uuidText string) {
	t.Helper()
	checkColdBoatRiderState(t, rider, uuidText)
	viewer := compactSaveOpen(t, ctx, addr, 776, nativeBoatRiderObserver)
	defer viewer.Close()
	checkColdBoatPair(t, ctx, viewer, rider.EntityID, uuid)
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

func checkColdBoatPair(t *testing.T, ctx context.Context, viewer *conformance.PlayClient, riderID int32, uuid [16]byte) {
	t.Helper()
	boatID := int32(-1)
	want := []int32{riderID}
	observe := func(p conformance.Packet) bool {
		if p.ID == server.IDPlaySpawnEntity {
			r := protocol.NewPacketReader(p.Data)
			id, idErr := r.VarInt()
			gotUUID, uuidErr := r.UUID()
			kind, kindErr := r.VarInt()
			if idErr != nil || uuidErr != nil || kindErr != nil {
				t.Fatal("malformed entity spawn")
			}
			if gotUUID == uuid && kind == mustEType(t, "oak_boat") {
				boatID = id
			}
		}
		if boatID >= 0 {
			if passengers, ok := teleportPassengerList(t, p, boatID); ok && slices.Equal(passengers, want) {
				t.Logf("rejoined boat %d UUID %x passengers %v", boatID, uuid, passengers)
				return true
			}
		}
		return false
	}
	paired := slices.ContainsFunc(viewer.InitialPackets(), observe)
	if !paired {
		probes := capturePlayCommand(t, viewer, "tp @s 6.5 -54 4.5 0 0",
			server.IDPlaySpawnEntity, server.LatestVersion().IDs.PlaySetPassengers)
		movingBorderReply(t, probes, "commands.teleport.success.location.single")
		paired = slices.ContainsFunc(probes, observe)
	}
	if !paired {
		waitCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		if _, err := viewer.WaitPacket(waitCtx, observe); err != nil {
			t.Fatalf("saved boat %x paired ID %d has no occupied passenger packet: %v", uuid, boatID, err)
		}
	}
}
