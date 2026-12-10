//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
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
	"mc-go/internal/world"
)

func TestDedicatedItemCustomDataParity(t *testing.T) {
	jar := blackboxJar(t)
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			dir := t.TempDir()
			control, stop := startDedicatedWorldRCON(t, jar, dir, target, map[string]string{"pause-when-empty-seconds": "0"}, nil)
			request := int32(81)
			check := func(command, want string) {
				t.Helper()
				checkRCONIPv4ReplyWithin(t, control, request, command, want, 40*time.Second)
				request++
			}
			const get = "data get block 7 -59 7 "
			const modify = "data modify block 7 -59 7 "
			const replace = "item replace block 7 -59 7 "
			const dataReply = "7, -59, 7 has the following block data: "
			const modified = "Modified block data of 7, -59, 7"
			const replaced = "Replaced a slot at 7, -59, 7 with [Stick]"
			const predicate = "execute if items block 7 -59 7 "
			field := func(slot int) string {
				return fmt.Sprintf(`Items[%d].components."minecraft:custom_data"`, slot)
			}

			check("forceload add 0 0", "Marked chunk [0, 0] in minecraft:overworld to be force loaded")
			waitForcedTerrainReply(t, control, 170, "execute if loaded 8 -59 7", "Test passed")
			check(`setblock 7 -59 7 minecraft:chest{Items:[{Slot:0b,id:"minecraft:stick",count:1,components:{"minecraft:custom_data":{mark:7b,nested:{name:"seed"},nums:[I;1,2]}}},{Slot:1b,id:"minecraft:stone",count:1,components:{"minecraft:custom_data":{}}},{Slot:2b,id:"minecraft:stick",count:1}]}`, "Changed the block at 7, -59, 7")
			check(get+field(0), dataReply+`{nested: {name: "seed"}, mark: 7b, nums: [I; 1, 2]}`)
			check(get+field(1), dataReply+"{}")
			check(get+field(2), "Found no elements matching Items[2].components")
			check(modify+field(0)+`.nested.name set value "updated"`, modified)
			check("data remove block 7 -59 7 "+field(0)+".mark", modified)
			check(get+field(0), dataReply+`{nested: {name: "updated"}, nums: [I; 1, 2]}`)
			check(replace+`container.3 with minecraft:stick[custom_data={check:9,letters:["a","b"]}] 2`, replaced)
			check(replace+"container.4 from block 7 -59 7 container.3", replaced)
			check(get+field(4), dataReply+`{check: 9, letters: ["a", "b"]}`)
			check(predicate+`container.3 minecraft:stick[custom_data={letters:["a","b"],check:9}]`, "Test passed. Count: 2")
			check(predicate+"container.3 minecraft:stick[custom_data={check:9}]", "Test failed")
			check(predicate+"container.3 minecraft:stick[custom_data~{check:9}]", "Test passed. Count: 2")
			check(predicate+"container.3 minecraft:stick[custom_data~{check:9b}]", "Test failed")
			check(predicate+"container.1 minecraft:stone[custom_data]", "Test passed. Count: 1")
			check(predicate+"container.2 minecraft:stick[custom_data~{}]", "Test passed. Count: 1")
			check(predicate+"container.* minecraft:stick[!custom_data]", "Test passed. Count: 1")
			check(predicate+"container.0 minecraft:stick[custom_data=7]", "Malformed 'minecraft:custom_data' component: 'Failed to parse either. First: Not a compound tag: 7; Second: Not a string'...tom_data=7]<--[HERE]")
			check(predicate+"container.0 minecraft:stick[custom_data~123456]", "Malformed 'minecraft:custom_data' predicate: 'Failed to parse either. First: Not a string; Second: Not a compound tag: 123456'...ata~123456]<--[HERE]")
			check(replace+`container.5 with minecraft:stick[custom_data="{mark:4}"]`, replaced)
			check(get+field(5), dataReply+"{mark: 4}")
			check(replace+`container.5 with minecraft:stick[custom_data={msg:"[},",next:7}]`, replaced)
			check(get+field(5), dataReply+`{msg: "[},", next: 7}`)
			check(replace+`container.5 with minecraft:stick[custom_data={msg:"a\" b"}] 3`, replaced)
			check(predicate+`container.5 minecraft:stick[custom_data~{msg:"a\" b"}]`, "Test passed. Count: 3")
			check(replace+`container.6 with minecraft:stick[!custom_data]`, replaced)
			check(get+field(6), "Found no elements matching Items[6].components")
			check(replace+"container.6 with minecraft:stick[custom_data=7]", "Malformed 'minecraft:custom_data' component: 'Failed to parse either. First: Not a compound tag: 7; Second: Not a string'...stom_data=7]<--[HERE]")
			stop()

			chest := chunkBlockEntitiesByPos(t, filepath.Join(dir, "world"))[[3]int{7, -59, 7}]
			checkSavedCustomData(t, chest["Items"], 0, map[string]any{
				"nested": map[string]any{"name": "updated"},
				"nums":   []int32{1, 2},
			})
			checkSavedCustomData(t, chest["Items"], 1, map[string]any{})
			checkSavedCustomData(t, chest["Items"], 2, nil)
		})
	}
}

func TestItemCustomDataSlotNativeSaveParity(t *testing.T) {
	const actor = "CustomDataWire"
	jar := blackboxJar(t)
	vanillaDir, goDir, readbackDir := t.TempDir(), t.TempDir(), t.TempDir()
	startOfficial := func(t *testing.T, dir string) (string, func()) {
		t.Helper()
		port, ok := freePort()
		if !ok {
			t.Fatal("loopback unavailable")
		}
		return startVanillaInDir(t, jar, port, map[string]string{"gamemode": "creative", "view-distance": "2", "simulation-distance": "2"},
			map[string]string{"ops.json": opsJSONFor(actor)}, dir)
	}
	checkLive := func(d *movingBorderDriver, name string) {
		d.t.Helper()
		const marker = "custom-data-owner"
		cmd := fmt.Sprintf(`execute if data entity @s Inventory[{Slot:0b}].components."minecraft:custom_data"{creative:%q} run tellraw @s "%s"`, name, marker)
		if !slices.ContainsFunc(d.command(cmd), func(packet conformance.Packet) bool {
			return compactSaveLiteralToken(packet, marker)
		}) {
			d.t.Fatalf("missing live inventory custom data %q", name)
		}
	}
	run := func(t *testing.T, addr, dir, incoming, outgoing string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
		defer cancel()
		peer := compactSaveOpen(t, ctx, addr, 776, actor)
		defer peer.Close()
		d := movingBorderDriver{t: t, ctx: ctx, client: peer}
		if incoming != "" {
			checkLive(&d, incoming)
		}
		for _, fixture := range []struct {
			item string
			want map[string]any
		}{
			{`minecraft:stick[custom_data={flag:1b,label:"x"}]`, map[string]any{"flag": int8(1), "label": "x"}},
			{`minecraft:stick[custom_data={}]`, map[string]any{}},
			{"minecraft:stick", nil},
		} {
			if err := peer.Command("item replace entity @s hotbar.0 with " + fixture.item); err != nil {
				t.Fatal(err)
			}
			packet, err := peer.WaitPacket(ctx, func(packet conformance.Packet) bool {
				return customDataHotbarPayload(packet) != nil
			})
			if err != nil {
				t.Fatalf("waiting for %s: %v", fixture.item, err)
			}
			r := customDataHotbarPayload(packet)
			count, a := r.VarInt()
			id, b := r.VarInt()
			added, c := r.VarInt()
			removed, e := r.VarInt()
			if a != nil || b != nil || c != nil || e != nil || count != 1 || id != world.ItemIDs["stick"] || removed != 0 {
				t.Fatalf("unexpected slot body for %s: %x", fixture.item, packet.Data)
			}
			if fixture.want == nil {
				if added != 0 || r.Remaining() != 0 {
					t.Fatalf("absent custom data emitted a patch: %x", packet.Data)
				}
				continue
			}
			typ, err := r.VarInt()
			if err != nil || typ != 0 || added != 1 {
				t.Fatalf("custom data slot component = %d, added %d, err %v", typ, added, err)
			}
			data, err := r.UnnamedTag()
			if err != nil || r.Remaining() != 0 || !reflect.DeepEqual(data, fixture.want) {
				t.Fatalf("slot custom data = %#v, err %v, trailing %d, want %#v", data, err, r.Remaining(), fixture.want)
			}
		}
		data := map[string]any{"creative": outgoing, "typed": []int32{4, 9}}
		var payload, creative protocol.Buffer
		if err := nbt.WriteUnnamed(&payload, data); err != nil {
			t.Fatal(err)
		}
		creative.Short(36)
		creative.VarInt(1)
		creative.VarInt(world.ItemIDs["stick"])
		creative.VarInt(1)
		creative.VarInt(0)
		creative.VarInt(0)
		creative.VarInt(int32(len(payload.Bytes())))
		creative.Raw(payload.Bytes())
		sendChatWirePacket(t, peer, server.IDPlayCreativeSlotSB, creative.Bytes())
		var stats protocol.Buffer
		stats.VarInt(1)
		sendChatWirePacket(t, peer, server.IDPlayClientStatusSB, stats.Bytes())
		if _, err := peer.WaitPacket(ctx, func(packet conformance.Packet) bool {
			return packet.ID == server.LatestVersion().IDs.PlayAwardStats
		}); err != nil {
			t.Fatalf("waiting for the creative slot owner receipt: %v", err)
		}
		checkLive(&d, outgoing)
		movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
		checkSavedCustomData(t, readPlayerSaveNBT(t, dir, actor)["Inventory"], 0, data)
	}
	copyPlayer := func(t *testing.T, source, dest string) {
		t.Helper()
		path := filepath.Join("players", "data", server.DashUUID(server.OfflineUUID(actor))+".dat")
		data, err := os.ReadFile(filepath.Join(source, path))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dest, filepath.Dir(path)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dest, path), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	vanillaWorld, goWorld := filepath.Join(vanillaDir, "world"), filepath.Join(goDir, "world")
	if !t.Run("vanilla", func(t *testing.T) {
		addr, stop := startOfficial(t, vanillaDir)
		defer stop()
		run(t, addr, vanillaWorld, "", "from-vanilla")
	}) {
		return
	}
	if !t.Run("mc-go", func(t *testing.T) {
		copyPlayer(t, vanillaWorld, goWorld)
		s, addr, stop := nativeSavePublicServer(t, goWorld)
		defer stop()
		s.SetOpLevel(actor, 4)
		run(t, addr, goWorld, "from-vanilla", "from-go")
	}) {
		return
	}
	t.Run("vanilla-readback", func(t *testing.T) {
		copyPlayer(t, goWorld, filepath.Join(readbackDir, "world"))
		addr, stop := startOfficial(t, readbackDir)
		defer stop()
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		peer := compactSaveOpen(t, ctx, addr, 776, actor)
		defer peer.Close()
		checkLive(&movingBorderDriver{t: t, ctx: ctx, client: peer}, "from-go")
	})
}

func customDataHotbarPayload(packet conformance.Packet) *protocol.PacketReader {
	r := protocol.NewPacketReader(packet.Data)
	switch packet.ID {
	case server.IDPlaySetPlayerInventory:
		index, err := r.VarInt()
		if err == nil && index == 0 {
			return r
		}
	case server.IDPlayContainerSlot:
		window, a := r.VarInt()
		_, b := r.VarInt()
		slot, c := r.Short()
		if a == nil && b == nil && c == nil && window == 0 && slot == 36 {
			return r
		}
	}
	return nil
}

func checkSavedCustomData(t *testing.T, inventory any, slot int8, want map[string]any) {
	t.Helper()
	list, _ := inventory.(nbt.List)
	for _, value := range list.Items {
		item, _ := value.(map[string]any)
		if item["Slot"] != slot {
			continue
		}
		components, _ := item["components"].(map[string]any)
		got, _ := components["minecraft:custom_data"].(map[string]any)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("slot %d custom data = %#v, want %#v", slot, got, want)
		}
		return
	}
	t.Fatalf("slot %d missing from saved inventory", slot)
}
