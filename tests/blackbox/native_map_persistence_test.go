//go:build blackbox

package blackbox

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const mapIndexObserver = "NativeMapIndex"

func TestNativeMapIndexRoundTripParity(t *testing.T) {
	jar := blackboxJar(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	startOfficial := func(dir string) (string, func()) {
		port, ok := freePort()
		if !ok {
			t.Skip("loopback binds unavailable")
		}
		return startVanillaInDir(t, jar, port,
			map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2"},
			map[string]string{"ops.json": opsJSONFor(mapIndexObserver)}, dir)
	}
	open := func(addr string) *movingBorderDriver {
		actor := compactSaveOpen(t, ctx, addr, 776, mapIndexObserver)
		d := &movingBorderDriver{t: t, ctx: ctx, client: actor}
		movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
		return d
	}

	source := t.TempDir()
	addr, stop := startOfficial(source)
	d := open(addr)
	if first := useNativeIndexMap(t, d, "minecraft:overworld", [3]float64{8.5, 162, 8.5}, 31); first != 0 {
		t.Fatalf("official first map id = %d, want 0", first)
	}
	if second := useNativeIndexMap(t, d, "minecraft:the_nether", [3]float64{9.5, 162, 9.5}, 41); second != 1 {
		t.Fatalf("official cross-dimension map id = %d, want 1", second)
	}
	movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
	_ = d.client.Close()
	stop()
	worldDir := filepath.Join(source, "world")
	imported := readNativeMapTestFiles(t, worldDir, []string{"minecraft:overworld", "minecraft:the_nether"})

	goCopy := filepath.Join(t.TempDir(), "world")
	copyVerifiedNormalColdWorld(t, worldDir, goCopy, "native maps to cold Go")
	s, addr, stop := nativeSavePublicServer(t, goCopy)
	d = open(addr)
	if next := useNativeIndexMap(t, d, "minecraft:overworld", [3]float64{10.5, 162, 10.5}, 61); next != 2 {
		t.Fatalf("Go map after native import = %d, want 2", next)
	}
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	got := readNativeMapTestFiles(t, goCopy, []string{"minecraft:overworld", "minecraft:the_nether", "minecraft:overworld"})
	requireNativeMapBytes(t, imported, got)
	_ = d.client.Close()
	stop()

	returnDir := t.TempDir()
	returnWorld := filepath.Join(returnDir, "world")
	copyVerifiedNormalColdWorld(t, goCopy, returnWorld, "Go map 2 to cold native")
	requireNativeMapBytes(t, got, readNativeMapTestFiles(t, returnWorld, []string{"minecraft:overworld", "minecraft:the_nether", "minecraft:overworld"}))
	addr, stop = startOfficial(returnDir)
	cold := compactSaveOpen(t, ctx, addr, 776, mapIndexObserver)
	requireNativeMapPacket(t, ctx, cold, 2)
	if item, id := readMapIndexHeld(t, queryCakeParityTag(t, ctx, cold, 70, cold.EntityID)); item != "minecraft:filled_map" || id != 2 {
		t.Fatalf("cold native held %s with map ID %d, want Go-written map 2", item, id)
	}
	d = &movingBorderDriver{t: t, ctx: ctx, client: cold}
	movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
	if next := useNativeIndexMap(t, d, "minecraft:the_nether", [3]float64{9.5, 162, 9.5}, 71); next != 3 {
		t.Fatalf("native map after cold Go import = %d, want 3", next)
	}
	movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
	_ = cold.Close()
	stop()
	got = readNativeMapTestFiles(t, returnWorld, []string{"minecraft:overworld", "minecraft:the_nether", "minecraft:overworld", "minecraft:the_nether"})
	requireNativeMapBytes(t, imported, got)
}

func requireNativeMapPacket(t *testing.T, ctx context.Context, c *conformance.PlayClient, want int32) {
	t.Helper()
	match := func(p conformance.Packet) bool {
		if p.ID != server.LatestVersion().IDs.PlayMapItemData {
			return false
		}
		r := protocol.NewPacketReader(p.Data)
		id, a := r.VarInt()
		scale, b := r.Byte()
		locked, e := r.Bool()
		if a != nil || b != nil || e != nil {
			t.Fatalf("invalid Map Item Data header: %v / %v / %v", a, b, e)
		}
		if id != want {
			return false
		}
		if scale != 0 || locked || r.Remaining() < 2 {
			t.Fatalf("read-back map %d header scale=%d locked=%t remaining=%d", id, scale, locked, r.Remaining())
		}
		return true
	}
	for _, p := range c.InitialPackets() {
		if match(p) {
			t.Logf("cold native decoded Go map %d in its initial packet burst", want)
			return
		}
	}
	waitNoteUsePacket(t, ctx, c, "cold native Map Item Data from Go save", match)
	t.Logf("cold native decoded Go map %d", want)
}

func requireNativeMapBytes(t *testing.T, want, got [][32]byte) {
	t.Helper()
	if len(got) < len(want) {
		t.Fatalf("native map hashes: got %d, need at least %d", len(got), len(want))
	}
	for id, hash := range want {
		if got[id] != hash {
			t.Fatalf("persisted source map %d bytes changed: %x -> %x", id, hash, got[id])
		}
	}
}

func moveMapCarrier(t *testing.T, d *movingBorderDriver, dimension string, pos [3]float64) {
	t.Helper()
	client := d.client
	command := fmt.Sprintf("execute in %s run tp @s %g %g %g 180 0", dimension, pos[0], pos[1], pos[2])
	if err := client.Command(command); err != nil {
		t.Fatal(err)
	}
	waitNoteUsePacket(t, d.ctx, client, "map creation position", func(p conformance.Packet) bool {
		if p.ID != server.IDPlaySyncPos {
			return false
		}
		x, y, z, ok := parseSyncPos(p.Data)
		return ok && [3]float64{x, y, z} == pos
	})
	if err := client.Move(pos[0], pos[1], pos[2], 180, 0, true); err != nil {
		t.Fatal(err)
	}
	if err := client.SendPacket(server.IDPlayPlayerLoadedSB, nil); err != nil {
		t.Fatal(err)
	}
	noteUseCondition(t, d, fmt.Sprintf("if dimension %s if entity @s[gamemode=survival,x=%g,y=%g,z=%g,distance=..0.01]", dimension, pos[0], pos[1], pos[2]))
}

func useNativeIndexMap(t *testing.T, d *movingBorderDriver, dimension string, pos [3]float64, seq int32) int32 {
	t.Helper()
	client := d.client
	moveMapCarrier(t, d, dimension, pos)
	movingBorderReply(t, d.command("item replace entity @s hotbar.0 with minecraft:map"), "commands.item.entity.set.success.single")
	if item, _ := readMapIndexHeld(t, queryCakeParityTag(t, d.ctx, client, seq-1, client.EntityID)); item != "minecraft:map" {
		t.Fatalf("entry hand = %q, want empty map", item)
	}
	uses := fmt.Sprintf("NativeMapUse%d", seq)
	movingBorderReply(t, d.command("scoreboard objectives add "+uses+" minecraft.used:minecraft.map"), "commands.scoreboard.objectives.add.success")
	movingBorderReply(t, d.command("scoreboard players set @s "+uses+" 0"), "commands.scoreboard.players.set.success.single")
	var use protocol.Buffer
	use.VarInt(0)
	use.VarInt(seq)
	use.Float(180)
	use.Float(0)
	if err := client.SendPacket(server.IDPlayUseItemSB, use.Bytes()); err != nil {
		t.Fatal(err)
	}
	waitNoteUsePacket(t, d.ctx, client, "map use sequence acknowledgment", func(p conformance.Packet) bool {
		if p.ID != server.IDPlayBlockChangedAck {
			return false
		}
		r := protocol.NewPacketReader(p.Data)
		got, err := r.VarInt()
		return err == nil && got == seq && r.Remaining() == 0
	})
	item, mapID := readMapIndexHeld(t, queryCakeParityTag(t, d.ctx, client, seq+1, client.EntityID))
	if item != "minecraft:filled_map" || mapID < 0 {
		t.Fatalf("map use hand = %q id%d", item, mapID)
	}
	used := readEndReturnInteger(t, d, "scoreboard players get @s "+uses, "commands.scoreboard.players.get.success")
	if used != 1 {
		t.Fatalf("actual empty-map use statistic advanced by %d, want 1", used)
	}
	t.Logf("live %s map id=%d owner position=%v sequence=%d empty maps used=%d", dimension, mapID, pos, seq, used)
	return mapID
}

func readMapIndexHeld(t *testing.T, tag map[string]any) (string, int32) {
	t.Helper()
	list, ok := tag["Inventory"].(nbt.List)
	if !ok || list.Elem != nbt.TagCompound || tag["SelectedItemSlot"] != int32(0) {
		t.Fatalf("expected selected slot zero and typed inventory, got slot=%v inventory=%#v", tag["SelectedItemSlot"], tag["Inventory"])
	}
	for _, value := range list.Items {
		item, _ := value.(map[string]any)
		if item["Slot"] != int8(0) {
			continue
		}
		id, ok := item["id"].(string)
		if !ok || (item["count"] != nil && item["count"] != int32(1)) {
			t.Fatalf("unexpected held stack %#v", item)
		}
		components, _ := item["components"].(map[string]any)
		mapID, ok := components["minecraft:map_id"].(int32)
		if !ok {
			return id, -1
		}
		return id, mapID
	}
	t.Fatal("selected slot missing")
	return "", -1
}

func nativeMapTestPath(worldDir, key string) string {
	return filepath.Join(worldDir, "data", "minecraft", "maps", key+".dat")
}

func readNativeMapTestFiles(t *testing.T, worldDir string, dimensions []string) [][32]byte {
	t.Helper()
	read := func(key string) map[string]any {
		path := nativeMapTestPath(worldDir, key)
		file, err := os.Open(path)
		if err != nil {
			t.Fatalf("map data %s: %v", key, err)
		}
		defer file.Close()
		value, err := readGzipNBTBlackbox(file)
		root, ok := value.(map[string]any)
		data, dataOK := root["data"].(map[string]any)
		version, versionOK := root["DataVersion"].(int32)
		if err != nil || !ok || !dataOK || !versionOK || version <= 0 {
			t.Fatalf("map data %s: invalid root types %T %T %T: %v", key, value, root["data"], root["DataVersion"], err)
		}
		return data
	}
	if data := read("last_id"); data["map"] != int32(len(dimensions)-1) {
		t.Fatalf("native index payload %#v, want latest id %d", data, len(dimensions)-1)
	}
	hashes := make([][32]byte, len(dimensions))
	for id, dimension := range dimensions {
		key := fmt.Sprint(id)
		data := read(key)
		raw, err := os.ReadFile(nativeMapTestPath(worldDir, key))
		if err != nil {
			t.Fatal(err)
		}
		hashes[id] = sha256.Sum256(raw)
		colors, _ := data["colors"].([]byte)
		scale, explicitScale := data["scale"]
		if data["dimension"] != dimension || data["xCenter"] != int32(0) || data["zCenter"] != int32(0) ||
			(explicitScale && scale != int8(0)) || len(colors) != 128*128 {
			t.Fatalf("native map %d: dimension=%v center=(%v,%v) scale=%#v colors=%T[%d]", id,
				data["dimension"], data["xCenter"], data["zCenter"], data["scale"], data["colors"], len(colors))
		}
		t.Logf("native map %d dimension=%s colors=%d raw SHA-256=%x", id, dimension, len(colors), hashes[id])
	}
	return hashes
}
