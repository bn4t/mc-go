//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

const namedLootBoat = "minecraft:oak_chest_boat"

func TestChestBoatNamedLootMenuParity(t *testing.T) {
	const actor, table = "BoatLoot", "minecraft:chests/igloo_chest"
	_, cargo := iglooLoot27SlotFixtures()
	checkStream := func(t *testing.T, dir string, lo, hi int64) {
		t.Helper()
		checkRandomSequenceSave(t, dir, map[string]any{
			table: map[string]any{"source": []int64{lo, hi}},
		})
	}
	checkFilled := func(t *testing.T, dir string, uuid [4]int32) {
		t.Helper()
		boat := readNamedLootBoat(t, dir)
		if id := lootVehicleUUID(t, boat); id != uuid {
			t.Fatalf("saved boat UUID = %v, want tracked boat %v", id, uuid)
		}
		checkUnpackedZeroLoot(t, boat, namedLootBoat, cargo)
		checkStream(t, dir, 710913451339265906, -3607530864580689713)
	}

	goWorld := filepath.Join(t.TempDir(), "world")
	props := map[string]string{"view-distance": "2", "simulation-distance": "2"}
	ops := map[string]string{"ops.json": opsJSONFor(actor)}
	targets := requireBlackboxFiles(t, props, ops, func(s *server.Server) {
		s.WorldDir = goWorld
		s.SetOpLevel(actor, 4)
	})
	defer targets.cleanup()
	toGo, toVanilla := filepath.Join(t.TempDir(), "world"), t.TempDir()

	savedIDs := map[string][4]int32{}
	for _, leg := range []struct{ name, addr, world, copy string }{
		{"vanilla", targets.vanilla, filepath.Join(vanillaDirForDebug, "world"), toGo},
		{"mc-go", targets.mcgo, goWorld, filepath.Join(toVanilla, "world")},
	} {
		t.Run(leg.name, func(t *testing.T) {
			peer := openChatTestPeer(t, leg.addr, actor)
			defer peer.Close()
			checkRandomSequenceCommand(t, peer, "random reset * -17 false false", "commands.random.reset.all.success", int32(0))
			checkRandomDraw(t, peer, table, -39)
			movingBorderReply(t, capturePlayCommand(t, peer, "tp @s 6.5 -60 3.5"),
				"commands.teleport.success.location.single")
			movingBorderReply(t, capturePlayCommand(t, peer, "gamemode spectator @s"), "commands.gamemode.success.self")
			spawn := capturePlayCommand(t, peer,
				`summon minecraft:oak_chest_boat 6.5 -60 5.5 {Tags:["named_loot_boat"],NoGravity:1b,LootTable:"minecraft:chests/igloo_chest"}`,
				server.IDPlaySpawnEntity)
			movingBorderReply(t, spawn, "commands.summon.success")
			id, uuid := trackedNamedLootVehicle(t, peer, "oak_chest_boat", spawn)
			interactNamedLootBoat(t, peer, id)
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
				if p.ID == server.IDPlayOpenScreen {
					return true
				}
				if p.ID != server.IDPlaySystemChatCB {
					return false
				}
				key, _, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
				return ok && key == "container.spectatorCantOpen"
			})
			cancel()
			if err != nil || p.ID != server.IDPlaySystemChatCB {
				t.Fatalf("armed spectator interaction produced packet %#x: %v", p.ID, err)
			}
			movingBorderReply(t, capturePlayCommand(t, peer, "save-all flush"), "commands.save.success")
			boat := readNamedLootBoat(t, leg.world)
			if got := lootVehicleUUID(t, boat); got != uuid {
				t.Fatalf("armed boat UUID = %v, want tracked boat %v", got, uuid)
			}
			checkArmedZeroLoot(t, boat, namedLootBoat, table)
			checkStream(t, leg.world, -7272307812414862617, -4125032291549151173)

			movingBorderReply(t, capturePlayCommand(t, peer, "gamemode creative @s"), "commands.gamemode.success.self")
			openNamedLootBoat(t, peer, id, uuid, cargo)
			movingBorderReply(t, capturePlayCommand(t, peer, "save-all flush"), "commands.save.success")
			checkFilled(t, leg.world, uuid)
			savedIDs[leg.name] = uuid
			cpWorld(t, leg.world, leg.copy)
		})
	}
	if t.Failed() {
		return
	}
	targets.cleanup()

	checkColdSave := func(t *testing.T, peer *conformance.PlayClient, dir, source string) {
		t.Helper()
		movingBorderReply(t, capturePlayCommand(t, peer, "save-all flush"), "commands.save.success")
		checkFilled(t, dir, savedIDs[source])
		checkRandomDraw(t, peer, table, 68)
	}
	t.Run("vanilla-to-go-menu", func(t *testing.T) {
		s, addr, stop := nativeSavePublicServer(t, toGo)
		defer stop()
		s.SetOpLevel(actor, 4)
		peer := openChatTestPeer(t, addr, actor)
		defer peer.Close()
		// A loaded entity is paired after the joined player moves.
		if err := peer.Move(6.75, -60, 3.5, 0, 0, true); err != nil {
			t.Fatal(err)
		}
		id, uuid := trackedNamedLootVehicle(t, peer, "oak_chest_boat", peer.InitialPackets())
		if uuid != savedIDs["vanilla"] {
			t.Fatalf("restarted boat UUID = %v, want %v", uuid, savedIDs["vanilla"])
		}
		openNamedLootBoat(t, peer, id, uuid, cargo)
		checkColdSave(t, peer, toGo, "vanilla")
	})
	t.Run("go-to-vanilla-menu", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Fatal("no loopback port for official readback")
		}
		addr, stop := startVanillaInDir(t, blackboxJar(t), port, props, ops, toVanilla)
		defer stop()
		peer := openChatTestPeer(t, addr, actor)
		defer peer.Close()
		// Advance the rejoined client near the boat and keep reading the
		// pairing stream before any command consumes unrelated packets.
		if err := peer.Move(6.75, -60, 3.5, 0, 0, true); err != nil {
			t.Fatal(err)
		}
		id, uuid := trackedNamedLootVehicle(t, peer, "oak_chest_boat", peer.InitialPackets())
		if uuid != savedIDs["mc-go"] {
			t.Fatalf("restarted boat UUID = %v, want %v", uuid, savedIDs["mc-go"])
		}
		openNamedLootBoat(t, peer, id, uuid, cargo)
		readVehicleLootSlot(t, peer, "hotbar.0", "named_loot_boat", "container.4")
		dir := filepath.Join(toVanilla, "world")
		checkColdSave(t, peer, dir, "mc-go")
		checkNamedLootInventory(t, dir, actor, map[int8]namedLootStack{0: {"golden_apple", 1}})
	})
}

func trackedNamedLootVehicle(t *testing.T, peer *conformance.PlayClient, vehicle string, initial []conformance.Packet) (int32, [4]int32) {
	t.Helper()
	vehicleType, ok := server.EntityTypeID(vehicle)
	if !ok {
		t.Fatalf("missing vehicle registry entry for %s", vehicle)
	}
	var id int32
	var uuid [4]int32
	match := func(p conformance.Packet) bool {
		if p.ID != server.IDPlaySpawnEntity {
			return false
		}
		r := protocol.NewPacketReader(p.Data)
		candidate, idErr := r.VarInt()
		raw, uuidErr := r.UUID()
		kind, kindErr := r.VarInt()
		if idErr != nil || uuidErr != nil || kindErr != nil || kind != vehicleType {
			return false
		}
		id = candidate
		for i := range uuid {
			uuid[i] = int32(binary.BigEndian.Uint32(raw[i*4:]))
		}
		return true
	}
	for _, p := range initial {
		if match(p) {
			return id, uuid
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	if _, err := peer.WaitPacket(ctx, match); err != nil {
		t.Fatalf("named loot vehicle %s was not tracked: %v", vehicle, err)
	}
	return id, uuid
}

func interactNamedLootBoat(t *testing.T, peer *conformance.PlayClient, id int32) {
	t.Helper()
	var packet protocol.Buffer
	packet.VarInt(id)
	packet.VarInt(0)
	packet.Byte(0) // zero interaction vector
	packet.Bool(true)
	sendChatWirePacket(t, peer, server.IDPlayInteractSB, packet.Bytes())
}

func openNamedLootBoat(t *testing.T, peer *conformance.PlayClient, id int32, uuid [4]int32, cargo map[int8]namedLootStack) {
	t.Helper()
	interactNamedLootBoat(t, peer, id)
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	screen, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == server.IDPlayOpenScreen })
	if err != nil {
		t.Fatalf("boat cargo screen did not open: %v", err)
	}
	r := protocol.NewPacketReader(screen.Data)
	window, winErr := r.VarInt()
	menu, menuErr := r.VarInt()
	tag, tagErr := r.Read(r.Remaining())
	title, titleErr := nbt.ReadUnnamed(bytes.NewReader(tag))
	name, _ := title.(map[string]any)
	hover, _ := name["hover_event"].(map[string]any)
	if winErr != nil || menuErr != nil || tagErr != nil || titleErr != nil || window <= 0 || menu != 2 ||
		name["translate"] != "entity.minecraft.oak_chest_boat" || hover["id"] != namedLootBoat ||
		!reflect.DeepEqual(hover["uuid"], uuid[:]) {
		t.Fatalf("unexpected boat screen window=%d menu=%d title=%#v", window, menu, title)
	}

	content, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == server.IDPlayContainerContent })
	if err != nil {
		t.Fatalf("boat cargo contents did not arrive: %v", err)
	}
	r = protocol.NewPacketReader(content.Data)
	gotWindow, winErr := r.VarInt()
	_, stateErr := r.VarInt()
	count, countErr := r.VarInt()
	if winErr != nil || stateErr != nil || countErr != nil || gotWindow != window || count != 63 {
		t.Fatalf("boat contents window=%d slots=%d, want %d and 63", gotWindow, count, window)
	}
	actual := make(map[int8]namedLootStack, len(cargo))
	for i := int32(0); i < count; i++ {
		item, err := readSlotBB(r)
		if err != nil {
			t.Fatalf("boat slot %d: %v", i, err)
		}
		if !item.Empty() {
			if i >= 27 {
				t.Fatalf("unexpected item in player slot %d: %v", i, item)
			}
			name, ok := world.ItemName(item.ID)
			if !ok {
				t.Fatalf("unknown boat item %d at slot %d", item.ID, i)
			}
			actual[int8(i)] = namedLootStack{strings.TrimPrefix(name, "minecraft:"), item.Count}
		}
	}
	cursor, err := readSlotBB(r)
	if err != nil || !cursor.Empty() || r.Remaining() != 0 || !reflect.DeepEqual(actual, cargo) {
		t.Fatalf("boat cargo = %v, want %v, cursor=%v, trailing=%d, err=%v", actual, cargo, cursor, r.Remaining(), err)
	}
	var close protocol.Buffer
	close.VarInt(window)
	sendChatWirePacket(t, peer, server.IDPlayCloseContainerSB, close.Bytes())
}

func readNamedLootBoat(t *testing.T, dir string) map[string]any {
	t.Helper()
	rows, err := world.LoadEntityRegions(world.DimensionDir(dir, "minecraft:overworld"))
	if err != nil {
		t.Fatal(err)
	}
	var boat map[string]any
	for _, row := range rows {
		tags, _ := row["Tags"].(nbt.List)
		for _, tag := range tags.Items {
			if tag != "named_loot_boat" {
				continue
			}
			if boat != nil {
				t.Fatal("duplicate saved named loot boat")
			}
			boat = row
		}
	}
	if boat == nil {
		t.Fatal("saved named loot boat missing")
	}
	return boat
}
