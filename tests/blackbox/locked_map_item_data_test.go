//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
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

func TestLockedMapItemDataParity(t *testing.T) {
	const maker, holder, peer = "MapWireMakerc", "MapWireHolder", "MapWireWatch"
	jar := blackboxJar(t)
	port, ok := freePort()
	if !ok {
		t.Skip("loopback binds unavailable")
	}
	dir := t.TempDir()
	nativeAddr, stop := startVanillaInDir(t, jar, port,
		map[string]string{"gamemode": "creative", "view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(maker, holder, peer)}, dir)
	defer stop()

	t.Run("vanilla", func(t *testing.T) {
		strictLockedMapAudience(t, nativeAddr, filepath.Join(dir, "world"), maker, holder, peer)
	})
	t.Run("mc-go", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Fatal("loopback binds unavailable")
		}
		addr := startMcGoCfg(t, port, func(s *server.Server) {
			s.GameMode = server.GameModeCreative
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.OpsRequired = true
			for _, name := range []string{maker, holder, peer} {
				s.SetOpLevel(name, 4)
			}
		})
		strictLockedMapAudience(t, addr, "", maker, holder, peer)
	})
}

func strictLockedMapAudience(t *testing.T, addr, nativeWorld, maker, holder, peer string) {
	t.Helper()
	id := makeLockedMapWireWitness(t, addr, maker)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	selected := compactSaveOpen(t, ctx, addr, 776, holder)
	defer selected.Close()
	unselected := compactSaveOpen(t, ctx, addr, 776, peer)
	defer unselected.Close()
	d := movingBorderDriver{t: t, ctx: ctx, client: selected}
	other := movingBorderDriver{t: t, ctx: ctx, client: unselected}
	movingBorderReply(t, d.command("fill 4 161 5 11 161 12 minecraft:dirt"), "commands.fill.success")
	holderPos, peerPos := [3]float64{7.5, 162, 8.5}, [3]float64{5.5, 162, 10.5}
	placeNoteUsePlayer(t, ctx, selected, holderPos)
	placeNoteUsePlayer(t, ctx, unselected, peerPos)
	movingBorderReply(t, d.command("gamemode survival @s"), "commands.gamemode.success.self")
	movingBorderReply(t, other.command("gamemode survival @s"), "commands.gamemode.success.self")
	// The Creative maker kept the empty map selected and stored the
	// actual locked result in hotbar.2. Its position identifies its dot.
	noteUseCondition(t, &d, fmt.Sprintf(`if entity @a[name=%s,x=6.5,y=-60,z=2.5,distance=..0.01] if data entity %s {Rotation:[0.0f,0.0f],SelectedItemSlot:0,Inventory:[{Slot:2b,id:"minecraft:filled_map",components:{"minecraft:map_id":%d}}]} if items entity %s weapon.mainhand minecraft:map`,
		maker, maker, id, maker))
	// The in-memory Go world created a new, unsurveyed color plane. The
	// native comparator also checks the exact plane recorded by its save.
	colors := make([]byte, 128*128)
	if nativeWorld != "" {
		movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
		colors = readLockedMapWireColors(t, nativeWorld, id)
	}

	var selectedPackets, peerPackets []lockedMapWirePacket
	var watchedEquipment bool
	capture := func(label string, packet conformance.Packet, out *[]lockedMapWirePacket) {
		if packet.ID != server.LatestVersion().IDs.PlayMapItemData {
			return
		}
		value := readLockedMapWirePacket(t, packet.Data)
		if value.id != id {
			return
		}
		if value.scale != 0 || !value.locked {
			t.Fatalf("%s map=%d scale=%d locked=%t, want the scale-zero locked record", label, value.id, value.scale, value.locked)
		}
		t.Logf("%s map frame %d id=%d scale=%d locked=%t present=%t dots=%+v patch=%dx%d at (%d,%d) colors=%d sha256=%x",
			label, len(*out), value.id, value.scale, value.locked, value.decorationsPresent, value.decorations,
			value.width, value.height, value.x, value.y, len(value.colors), sha256.Sum256(value.colors))
		*out = append(*out, value)
	}
	selectedWire := func(p conformance.Packet) { capture("holder", p, &selectedPackets) }
	peerWire := func(p conformance.Packet) {
		capture("peer", p, &peerPackets)
		if stack, ok := readAllayPickupMainHandPacket(t, p, selected.EntityID); ok {
			watchedEquipment = watchedEquipment || stack.ID == world.ItemIDs["filled_map"] && stack.Count == 1 && stack.MapID == id+1
		}
	}
	peerUUID := coldAllayHeldUUIDWords(server.OfflineUUID(peer))
	emptyPeer := queryAllayPickupEntity(t, ctx, unselected, unselected.EntityID, peerUUID, 9010, peerWire)
	requireLockedMapInBag(t, emptyPeer, id, false)
	requireLockedMapCarrierPose(t, peer, emptyPeer, peerPos)
	noteUseFence(t, ctx, selected, "audience-selected-ready", selectedWire)
	noteUseFence(t, ctx, unselected, "audience-peer-ready", peerWire)
	item := fmt.Sprintf("minecraft:filled_map[minecraft:map_id=%d]", id)
	notePowerCommand(t, ctx, selected, "item replace entity @s hotbar.0 with "+item, "commands.item.entity.set.success.single",
		"audience-selected-install", selectedWire)
	holderUUID := coldAllayHeldUUIDWords(server.OfflineUUID(holder))
	heldMap := queryAllayPickupEntity(t, ctx, selected, selected.EntityID, holderUUID, 9011, selectedWire)
	requireLockedMapWireHeld(t, heldMap, id)
	requireLockedMapCarrierPose(t, holder, heldMap, holderPos)
	fresh, holderFull := awaitLockedMapAudience(t, ctx, selected, selectedWire, &selectedPackets, 0, "selected carrier color plane", lockedMapWirePacket.complete)
	if !bytes.Equal(fresh.colors, colors) {
		t.Fatal("selected carrier patch differs from the locked map color plane")
	}
	original := [][3]int8{{13, 5, 0}, {15, 17, 8}}
	awaitLockedMapAudience(t, ctx, selected, selectedWire, &selectedPackets, holderFull, "selected carrier and maker markers", func(p lockedMapWirePacket) bool {
		return lockedMapPlayerDots(p, original)
	})
	waitNotePlaybackTicks(t, ctx, selected, 4, selectedWire)
	noteUseFence(t, ctx, unselected, "audience-empty-peer", peerWire)
	if !watchedEquipment {
		waitNoteUsePacket(t, ctx, unselected, "selected carrier's map equipment on empty peer", func(p conformance.Packet) bool {
			peerWire(p)
			return watchedEquipment
		})
		noteUseFence(t, ctx, unselected, "audience-empty-peer-after-equipment", peerWire)
	}
	if len(peerPackets) != 0 {
		t.Fatalf("empty peer tracked the holder's map equipment and received %d map-data packets", len(peerPackets))
	}

	beforeInstall := len(selectedPackets)
	notePowerCommand(t, ctx, unselected, "item replace entity @s inventory.0 with "+item, "commands.item.entity.set.success.single",
		"audience-unselected-install", peerWire)
	bagMap := queryAllayPickupEntity(t, ctx, unselected, unselected.EntityID, peerUUID, 9012, peerWire)
	requireLockedMapInBag(t, bagMap, id, true)
	requireLockedMapCarrierPose(t, peer, bagMap, peerPos)
	withPeer := append(slices.Clone(original), [3]int8{11, 21, 8})
	peerFresh, peerFull := awaitLockedMapAudience(t, ctx, unselected, peerWire, &peerPackets, 0, "unselected carrier color plane", lockedMapWirePacket.complete)
	if !bytes.Equal(peerFresh.colors, colors) {
		t.Fatal("unselected carrier patch differs from the locked map color plane")
	}
	awaitLockedMapAudience(t, ctx, unselected, peerWire, &peerPackets, peerFull, "unselected carrier sees all three player markers", func(p lockedMapWirePacket) bool {
		return lockedMapPlayerDots(p, withPeer)
	})
	gained, _ := awaitLockedMapAudience(t, ctx, selected, selectedWire, &selectedPackets, beforeInstall, "selected carrier sees newly added peer dot", func(p lockedMapWirePacket) bool {
		return lockedMapPlayerDots(p, withPeer)
	})
	// The other inventory slot may already have an older map update
	// buffered when its exact removal is sent. Take the peer count
	// from its own typed query before checking subsequent silence.
	beforeRemoval := len(selectedPackets)
	notePowerCommand(t, ctx, unselected, "item replace entity @s inventory.0 with minecraft:air", "commands.item.entity.set.success.single",
		"audience-unselected-remove", peerWire)
	requireLockedMapInBag(t, queryAllayPickupEntity(t, ctx, unselected, unselected.EntityID, peerUUID, 9013, peerWire), id, false)
	countAtRemoval := len(peerPackets)
	removed, _ := awaitLockedMapAudience(t, ctx, selected, selectedWire, &selectedPackets, beforeRemoval, "selected carrier sees the removed peer dot", func(p lockedMapWirePacket) bool {
		return lockedMapPlayerDots(p, original)
	})
	if gained.width != 0 || removed.width != 0 {
		t.Fatalf("adding and removing a carrier must send decoration-only updates: add width=%d, remove width=%d", gained.width, removed.width)
	}
	noteUseFence(t, ctx, unselected, "audience-unselected-empty-after-remove", peerWire)
	if len(peerPackets) != countAtRemoval {
		t.Fatalf("empty peer received %d new map packets after its removal receipt", len(peerPackets)-countAtRemoval)
	}
	for _, packets := range [][]lockedMapWirePacket{selectedPackets, peerPackets} {
		full := 0
		for _, p := range packets {
			if p.complete() {
				full++
			}
		}
		if full != 1 {
			t.Fatalf("map %d recipient received %d complete patches, want one", id, full)
		}
	}
	t.Logf("locked map %d holder frames=%d peer frames=%d, color plane once per carrier and marker gain/removal without pixels",
		id, len(selectedPackets), countAtRemoval)
}

func awaitLockedMapAudience(t *testing.T, ctx context.Context, c *conformance.PlayClient, observe func(conformance.Packet), packets *[]lockedMapWirePacket, start int, label string, match func(lockedMapWirePacket) bool) (lockedMapWirePacket, int) {
	t.Helper()
	for i := start; i < len(*packets); i++ {
		if p := (*packets)[i]; match(p) {
			return p, i
		}
	}
	var got lockedMapWirePacket
	index := len(*packets)
	waitNoteUsePacket(t, ctx, c, label, func(p conformance.Packet) bool {
		index = len(*packets)
		observe(p)
		if len(*packets) == index || !match((*packets)[index]) {
			return false
		}
		got = (*packets)[index]
		return true
	})
	return got, index
}

func requireLockedMapCarrierPose(t *testing.T, name string, tag map[string]any, want [3]float64) {
	t.Helper()
	pos := allayPickupPos(t, tag)
	rotation, _ := tag["Rotation"].(nbt.List)
	if pos != want || rotation.Elem != nbt.TagFloat || len(rotation.Items) != 2 {
		t.Fatalf("%s map carrier pose=%v rotation=%v, want position %v and typed rotation", name, pos, rotation, want)
	}
	yaw, yawOK := rotation.Items[0].(float32)
	pitch, pitchOK := rotation.Items[1].(float32)
	if !yawOK || !pitchOK || (yaw != 180 && yaw != -180) || pitch != 0 {
		t.Fatalf("%s map carrier rotation=%v, want south with horizontal pitch", name, rotation.Items)
	}
	t.Logf("%s admitted map carrier pose=%v yaw=%g pitch=%g", name, pos, yaw, pitch)
}

func lockedMapPlayerDots(p lockedMapWirePacket, want [][3]int8) bool {
	if !p.decorationsPresent || len(p.decorations) != len(want) {
		return false
	}
	for _, pair := range want {
		if !slices.ContainsFunc(p.decorations, func(d lockedMapWireDecoration) bool {
			return d.kind == 0 && d.x == pair[0] && d.z == pair[1] && d.rotation == pair[2] && d.name == nil
		}) {
			return false
		}
	}
	return true
}

func requireLockedMapInBag(t *testing.T, tag map[string]any, id int32, want bool) {
	t.Helper()
	if tag["SelectedItemSlot"] != int32(0) || tag["playerGameType"] != int32(server.GameModeSurvival) {
		t.Fatalf("inventory actor must be in Survival with slot 0 selected: mode=%v slot=%v",
			tag["playerGameType"], tag["SelectedItemSlot"])
	}
	items, _ := tag["Inventory"].(nbt.List)
	var found bool
	for _, raw := range items.Items {
		stack, _ := raw.(map[string]any)
		components, _ := stack["components"].(map[string]any)
		if heldNoteHeadStackIs(stack, "minecraft:filled_map", 1) && components["minecraft:map_id"] == id {
			if stack["Slot"] != int8(9) || found {
				t.Fatalf("map %d must exist only in the unselected main inventory slot: %#v", id, stack)
			}
			found = true
		}
	}
	if found != want {
		t.Fatalf("map %d in unselected main inventory=%t, want %t", id, found, want)
	}
}

func makeLockedMapWireWitness(t *testing.T, addr, maker string) int32 {
	t.Helper()
	d := newClickDriverOn(t, addr, maker, "minecraft:cartography_table", 23, [][2]string{
		{"hotbar.0", "minecraft:map"},
		{"inventory.0", "minecraft:glass_pane"},
	}, nil)
	sendUseItem(t, d.pw, 0, 430)
	awaitMapMenuAction(d, "locked-map-source", false)

	filledID := world.ItemIDs["filled_map"]
	fresh := stackKey(server.ItemStack{ID: filledID, Count: 1, MapID: 1})
	var inputSlot int16 = -1
	for i := int16(3); i < 39; i++ {
		if d.snap.menu[int32(i)] == fresh {
			inputSlot = i
			break
		}
	}
	if inputSlot < 0 {
		t.Fatalf("Creative empty-map action did not produce actual map 0: %v", d.snap.menu)
	}
	clickMapMenu(d, "take-source-map", inputSlot, 0, 0)
	clickMapMenu(d, "place-source-map", 0, 0, 0)
	clickMapMenu(d, "take-glass-pane", 3, 0, 0)
	clickMapMenu(d, "place-glass-pane", 1, 0, 0)
	preview := stackKey(server.ItemStack{ID: filledID, Count: 1, MapID: 1, MapPost: 1})
	if item := d.snap.menu[2]; item != preview {
		t.Fatalf("real cartography lock preview=%s, want %s", item, preview)
	}
	clickMapMenu(d, "take-locked-map", 2, 0, 0)
	locked := stackKey(server.ItemStack{ID: filledID, Count: 1, MapID: 2})
	if d.snap.carried != locked || d.snap.menu[0] != "-" || d.snap.menu[1] != "-" {
		t.Fatalf("real lock take did not create map 1 and consume inputs: cursor=%s slots=%v", d.snap.carried, d.snap.menu)
	}
	clickMapMenu(d, "store-locked-map", 32, 0, 0)
	if d.snap.menu[32] != locked {
		t.Fatalf("new locked map was not placed in inventory: %v", d.snap.menu)
	}
	d.close()
	return 1
}

type lockedMapWireDecoration struct {
	kind           int32
	x, z, rotation int8
	name           any
}

type lockedMapWirePacket struct {
	id                         int32
	scale                      byte
	locked, decorationsPresent bool
	decorations                []lockedMapWireDecoration
	width, height, x, y        byte
	colors                     []byte
}

func (p lockedMapWirePacket) complete() bool {
	return p.width == 128 && p.height == 128 && p.x == 0 && p.y == 0
}

func readLockedMapWirePacket(t *testing.T, raw []byte) lockedMapWirePacket {
	t.Helper()
	r := bytes.NewReader(raw)
	id, a := protocol.ReadVarInt(r)
	scale, b := protocol.ReadByte(r)
	locked, c := protocol.ReadBool(r)
	present, d := protocol.ReadBool(r)
	if a != nil || b != nil || c != nil || d != nil {
		t.Fatal("malformed Map Item Data header")
	}
	p := lockedMapWirePacket{id: id, scale: scale, locked: locked, decorationsPresent: present}
	if present {
		n, err := protocol.ReadVarInt(r)
		if err != nil || n < 0 || int(n) > r.Len()/5 {
			t.Fatalf("malformed Map Item Data decoration count %d: %v", n, err)
		}
		for range n {
			kind, a := protocol.ReadVarInt(r)
			x, b := protocol.ReadByte(r)
			z, c := protocol.ReadByte(r)
			rotation, d := protocol.ReadByte(r)
			named, e := protocol.ReadBool(r)
			if a != nil || b != nil || c != nil || d != nil || e != nil {
				t.Fatal("malformed Map Item Data decoration")
			}
			decoration := lockedMapWireDecoration{kind: kind, x: int8(x), z: int8(z), rotation: int8(rotation)}
			if named {
				var err error
				decoration.name, err = nbt.ReadUnnamed(r)
				if err != nil {
					t.Fatalf("malformed map decoration name: %v", err)
				}
			}
			p.decorations = append(p.decorations, decoration)
		}
	}
	width, err := protocol.ReadByte(r)
	if err != nil {
		t.Fatal("missing Map Item Data patch width")
	}
	p.width = width
	if width != 0 {
		height, a := protocol.ReadByte(r)
		x, b := protocol.ReadByte(r)
		y, c := protocol.ReadByte(r)
		length, d := protocol.ReadVarInt(r)
		if a != nil || b != nil || c != nil || d != nil || height == 0 || int(x)+int(width) > 128 || int(y)+int(height) > 128 ||
			length != int32(width)*int32(height) || int(length) != r.Len() {
			t.Fatalf("malformed map patch %dx%d at (%d,%d), colors=%d remaining=%d", width, height, x, y, length, r.Len())
		}
		p.height, p.x, p.y = height, x, y
		p.colors = make([]byte, length)
		if _, err := io.ReadFull(r, p.colors); err != nil {
			t.Fatal(err)
		}
	}
	if r.Len() != 0 {
		t.Fatalf("trailing Map Item Data bytes: %d", r.Len())
	}
	return p
}

func readLockedMapWireColors(t *testing.T, root string, id int32) []byte {
	t.Helper()
	file, err := os.Open(filepath.Join(root, "data", "minecraft", "maps", fmt.Sprint(id)+".dat"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	raw, err := readGzipNBTBlackbox(file)
	nbtRoot, _ := raw.(map[string]any)
	data, _ := nbtRoot["data"].(map[string]any)
	colors, _ := data["colors"].([]byte)
	if err != nil || data["locked"] != int8(1) || len(colors) != 128*128 || data["dimension"] != "minecraft:overworld" ||
		(data["scale"] != nil && data["scale"] != int8(0)) {
		t.Fatalf("actual cartography save map %d dimension=%v scale=%v locked=%v colors=%d: %v",
			id, data["dimension"], data["scale"], data["locked"], len(colors), err)
	}
	return colors
}

func requireLockedMapWireHeld(t *testing.T, tag map[string]any, id int32) {
	t.Helper()
	items, ok := tag["Inventory"].(nbt.List)
	if !ok || items.Elem != nbt.TagCompound || tag["SelectedItemSlot"] != int32(0) ||
		tag["playerGameType"] != int32(server.GameModeSurvival) {
		t.Fatalf("holder needs a selected inventory in Survival: %#v", tag)
	}
	for _, raw := range items.Items {
		stack, _ := raw.(map[string]any)
		if stack["Slot"] == int8(0) {
			components, _ := stack["components"].(map[string]any)
			if heldNoteHeadStackIs(stack, "minecraft:filled_map", 1) && components["minecraft:map_id"] == id {
				return
			}
			t.Fatalf("selected holder stack=%#v, want existing map %d", stack, id)
		}
	}
	t.Fatal("selected holder stack missing")
}
