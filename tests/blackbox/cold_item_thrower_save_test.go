//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"math"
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

const (
	coldThrowerPlayer   = "ColdThrower"
	coldThrowerPicker   = "ColdThrowPicker"
	coldThrowerItemName = "Cold provenance emerald"
	coldThrowerReward   = "cold-thrower-received"
)

var (
	coldThrowerSource     = [3]float64{7.5, 162, 9.5}
	coldThrowerPark       = [3]float64{3.5, 162, 11.5}
	coldThrowerPickerPark = [3]float64{12.5, 162, 11.5}
)

func TestColdItemThrowerNativeSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	props := map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2"}
	ops := opsJSONFor(coldThrowerPlayer, coldThrowerPicker)
	startNative := func(t *testing.T, dir string, files map[string]string) (string, func()) {
		t.Helper()
		port, ok := freePort()
		if !ok {
			t.Fatal("loopback port unavailable")
		}
		addr, say, wait := vanillaConsole(t, jar, port, props, files, dir)
		return addr, func() {
			say("stop")
			if code := wait(); code != 0 {
				t.Fatalf("native writer or reader exited %d: %s", code, vanillaLogTailText(dir))
			}
		}
	}

	sourceDir := t.TempDir()
	sourceWorld := filepath.Join(sourceDir, "world")
	sourceAddr, stopSource := startNative(t, sourceDir, map[string]string{
		"ops.json":                              ops,
		"world/datapacks/coldthrow/pack.mcmeta": `{"pack":{"description":"Cold saved pickup witness","min_format":107,"max_format":107}}`,
		"world/datapacks/coldthrow/data/coldthrow/advancement/received.json":    `{"criteria":{"caught":{"trigger":"minecraft:thrown_item_picked_up_by_player","conditions":{"entity":[{"condition":"minecraft:entity_properties","entity":"this","predicate":{"minecraft:entity_type":"minecraft:player"}}],"item":{"items":"minecraft:emerald"}}}},"rewards":{"function":"coldthrow:received"}}`,
		"world/datapacks/coldthrow/data/coldthrow/function/received.mcfunction": "tellraw @s \"" + coldThrowerReward + "\"\n",
	})

	throwerUUID := coldAllayHeldUUIDWords(server.OfflineUUID(coldThrowerPlayer))
	pickerUUID := coldAllayHeldUUIDWords(server.OfflineUUID(coldThrowerPicker))
	itemUUID := writeColdThrowerSource(t, ctx, sourceAddr, throwerUUID, pickerUUID, func(d *movingBorderDriver) {
		movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
	})
	stopSource()
	checkColdThrowerSourceSave(t, sourceWorld, itemUUID, throwerUUID, pickerUUID)

	javaDir := t.TempDir()
	javaWorld := filepath.Join(javaDir, "world")
	goWorld := filepath.Join(t.TempDir(), "world")
	copyColdThrowerWorld(t, sourceWorld, javaWorld, "actual native item to cold native", itemUUID, throwerUUID)
	copyColdThrowerWorld(t, sourceWorld, goWorld, "actual native item to cold Go", itemUUID, throwerUUID)

	t.Run("vanilla_to_vanilla", func(t *testing.T) {
		addr, stop := startNative(t, javaDir, map[string]string{"ops.json": ops})
		defer stop()
		readColdThrowerPickup(t, ctx, addr, itemUUID, throwerUUID, pickerUUID)
	})
	t.Run("vanilla_to_mcgo", func(t *testing.T) {
		runtime, addr := startColdThrowerGo(t, goWorld)
		defer runtime.Stop()
		readColdThrowerPickup(t, ctx, addr, itemUUID, throwerUUID, pickerUUID)
	})
	t.Run("mcgo_to_vanilla", func(t *testing.T) {
		goSource := filepath.Join(t.TempDir(), "world")
		copyTree(t, filepath.Join(sourceWorld, "datapacks"), filepath.Join(goSource, "datapacks"))
		runtime, goAddr := startColdThrowerGo(t, goSource)
		goItemUUID := writeColdThrowerSource(t, ctx, goAddr, throwerUUID, pickerUUID, func(*movingBorderDriver) {
			if err := runtime.SaveWorld(); err != nil {
				t.Fatal(err)
			}
		})
		runtime.Stop()
		checkColdThrowerSourceSave(t, goSource, goItemUUID, throwerUUID, pickerUUID)
		returnDir := t.TempDir()
		copyColdThrowerWorld(t, goSource, filepath.Join(returnDir, "world"), "actual Go item to cold native", goItemUUID, throwerUUID)
		javaAddr, stop := startNative(t, returnDir, map[string]string{"ops.json": ops})
		defer stop()
		readColdThrowerPickup(t, ctx, javaAddr, goItemUUID, throwerUUID, pickerUUID)
	})
}

func startColdThrowerGo(t *testing.T, root string) (*server.Server, string) {
	t.Helper()
	port, ok := freePort()
	if !ok {
		t.Fatal("loopback port unavailable")
	}
	var runtime *server.Server
	addr := startMcGoCfg(t, port, func(s *server.Server) {
		runtime = s
		s.WorldDir = root
		s.GameMode = server.GameModeSurvival
		s.ViewDistance, s.SimulationDistance = 2, 2
		s.OpsRequired = true
		s.SetOpLevel(coldThrowerPlayer, 4)
		s.SetOpLevel(coldThrowerPicker, 4)
	})
	return runtime, addr
}

func writeColdThrowerSource(t *testing.T, ctx context.Context, addr string, throwerUUID, pickerUUID [4]int32, save func(*movingBorderDriver)) [4]int32 {
	t.Helper()
	thrower := compactSaveOpen(t, ctx, addr, 776, coldThrowerPlayer)
	defer thrower.Close()
	picker := compactSaveOpen(t, ctx, addr, 776, coldThrowerPicker)
	defer picker.Close()
	d := movingBorderDriver{t: t, ctx: ctx, client: thrower}
	movingBorderReply(t, d.command("fill 2 161 1 13 161 14 minecraft:dirt"), "commands.fill.success")
	placeNoteUsePlayer(t, ctx, thrower, coldThrowerSource)
	placeNoteUsePlayer(t, ctx, picker, coldThrowerPickerPark)
	noteUseCondition(t, &d, "if entity @s[gamemode=survival] unless entity @e[type=minecraft:item,x=7.5,y=162,z=9.5,distance=..8]")
	movingBorderReply(t, d.command(fmt.Sprintf("item replace entity @s weapon.mainhand with minecraft:emerald[minecraft:custom_name=%q] 3", coldThrowerItemName)),
		"commands.item.entity.set.success.single")
	held, _ := queryHeldNoteHeadHands(t, ctx, thrower, 8800)
	requireColdThrowerStack(t, held)
	checkColdThrowerPlayer(t, queryCakeParityTag(t, ctx, thrower, 8801, thrower.EntityID), throwerUUID)
	checkColdThrowerPlayer(t, queryCakeParityTag(t, ctx, picker, 8802, picker.EntityID), pickerUUID)

	movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
	var drop protocol.Buffer
	drop.VarInt(3) // Drop the selected stack.
	drop.Position(0, 0, 0)
	drop.Byte(0)
	drop.VarInt(0)
	if err := thrower.SendPacket(server.IDPlayPlayerActionSB, drop.Bytes()); err != nil {
		t.Fatal(err)
	}
	sourceWire := newAllayPickupWire(t)
	waitNoteUsePacket(t, ctx, thrower, "actual Survival drop of the selected stack", func(p conformance.Packet) bool {
		sourceWire.observe(p)
		return len(sourceWire.spawns) == 1
	})
	item := sourceWire.spawns[0]
	initial := queryAllayPickupEntity(t, ctx, thrower, item.id, item.uuid, 8803, sourceWire.observe)
	requireColdThrowerStack(t, allayPickupGroundStack(initial))
	if !coldThrowerIs(initial["Thrower"], throwerUUID) {
		t.Fatalf("dropped item %v Thrower=%#v, want %v", item.uuid, initial["Thrower"], throwerUUID)
	}
	if main, _ := queryHeldNoteHeadHands(t, ctx, thrower, 8804); main != nil {
		t.Fatalf("Survival drop did not spend the selected stack: %#v", main)
	}
	placeNoteUsePlayer(t, ctx, thrower, coldThrowerPark)
	stepColdAllayHeld(t, &d, 50, sourceWire.observe)
	settled := queryAllayPickupEntity(t, ctx, thrower, item.id, item.uuid, 8805, sourceWire.observe)
	checkColdThrowerReadyItem(t, settled)
	if !coldThrowerIs(settled["Thrower"], throwerUUID) {
		t.Fatalf("dropped item did not settle with its original Thrower: %#v", settled)
	}
	save(&d)
	return item.uuid
}

func checkColdThrowerSourceSave(t *testing.T, root string, itemUUID, throwerUUID, pickerUUID [4]int32) {
	t.Helper()
	record := readColdThrowerSavedItem(t, root, itemUUID, throwerUUID)
	for _, profile := range []struct {
		name string
		uuid [4]int32
	}{
		{coldThrowerPlayer, throwerUUID}, {coldThrowerPicker, pickerUUID},
	} {
		checkColdThrowerPlayer(t, readPlayerSaveNBT(t, root, profile.name), profile.uuid)
	}
	t.Logf("completed source item %v at %#v and Thrower=%#v", itemUUID, record["Pos"], record["Thrower"])
}

func copyColdThrowerWorld(t *testing.T, source, dest, label string, itemUUID, throwerUUID [4]int32) {
	t.Helper()
	copyVerifiedNormalColdWorld(t, source, dest, label)
	row := readColdThrowerSavedItem(t, dest, itemUUID, throwerUUID)
	t.Logf("%s item=%v position=%#v Thrower=%#v", label, itemUUID, row["Pos"], row["Thrower"])
}

func readColdThrowerPickup(t *testing.T, ctx context.Context, addr string, uuid, throwerUUID, pickerUUID [4]int32) {
	t.Helper()
	thrower := compactSaveOpen(t, ctx, addr, 776, coldThrowerPlayer)
	defer thrower.Close()
	picker := compactSaveOpen(t, ctx, addr, 776, coldThrowerPicker)
	defer picker.Close()
	for _, join := range []struct {
		c   *conformance.PlayClient
		pos [3]float64
	}{{thrower, coldThrowerPark}, {picker, coldThrowerPickerPark}} {
		if err := checkColdJoinPosition(join.c.InitialPackets(), join.pos); err != nil {
			t.Fatalf("%s cold join: %v", join.c.Username(), err)
		}
	}
	d := movingBorderDriver{t: t, ctx: ctx, client: thrower}
	receiver := movingBorderDriver{t: t, ctx: ctx, client: picker}
	ownerWire, recipientWire := newAllayPickupWire(t), newAllayPickupWire(t)
	ownerReady := [3]float64{coldThrowerPark[0] + 1, coldThrowerPark[1], coldThrowerPark[2]}
	pickerReady := [3]float64{coldThrowerPickerPark[0] - 1, coldThrowerPickerPark[1], coldThrowerPickerPark[2]}
	ownerItem := prepareColdThrowerItem(t, ctx, thrower, uuid, ownerReady, ownerWire, true)
	item := prepareColdThrowerItem(t, ctx, picker, uuid, pickerReady, recipientWire, false)
	if ownerItem != item || item == thrower.EntityID || item == picker.EntityID {
		t.Fatalf("saved item %v did not pair identically: thrower id=%d recipient id=%d", uuid, ownerItem, item)
	}
	notePowerCommand(t, ctx, thrower, "tick freeze", "commands.tick.status.frozen", "cold-thrower-freeze", ownerWire.observe)
	age := d.age()
	checkColdThrowerPlayer(t, queryAllayPickupEntity(t, ctx, picker, thrower.EntityID, throwerUUID, 8810, recipientWire.observe), throwerUUID)
	checkColdThrowerPlayer(t, queryAllayPickupEntity(t, ctx, picker, picker.EntityID, pickerUUID, 8811, recipientWire.observe), pickerUUID)
	noteUseCondition(t, &receiver, "if entity @s[gamemode=survival,advancements={coldthrow:received={caught=false}}]")
	if main, off := queryHeldNoteHeadHands(t, ctx, picker, 8812); main != nil || off != nil {
		t.Fatalf("recipient was already holding an item: %#v / %#v", main, off)
	}

	loaded := queryAllayPickupEntity(t, ctx, picker, item, uuid, 8813, recipientWire.observe)
	itemPos := checkColdThrowerReadyItem(t, loaded)
	if !coldThrowerIs(loaded["Thrower"], throwerUUID) {
		t.Fatalf("cold item Thrower=%#v, want typed actor %v", loaded["Thrower"], throwerUUID)
	}
	x, z := int(math.Floor(itemPos[0])), int(math.Floor(itemPos[2]))
	noteUseCondition(t, &receiver, fmt.Sprintf("if block %d 161 %d minecraft:dirt", x, z))
	pickupPos := [3]float64{itemPos[0], 162, itemPos[2]}
	rewards := 0
	observe := func(p conformance.Packet) {
		recipientWire.observe(p)
		if compactSaveLiteralToken(p, coldThrowerReward) {
			rewards++
		}
	}
	if err := picker.Command(fmt.Sprintf("tp @s %g %g %g 180 0", pickupPos[0], pickupPos[1], pickupPos[2])); err != nil {
		t.Fatal(err)
	}
	waitNoteUsePacket(t, ctx, picker, "recipient arrived at actual saved item", func(p conformance.Packet) bool {
		observe(p)
		if p.ID != server.IDPlaySyncPos {
			return false
		}
		x, y, z, ok := parseSyncPos(p.Data)
		return ok && [3]float64{x, y, z} == pickupPos
	})
	if err := picker.Move(pickupPos[0], pickupPos[1], pickupPos[2], 180, 0, true); err != nil {
		t.Fatal(err)
	}
	complete := func(wire *allayPickupWire) bool { return len(coldThrowerPickup(wire, item)) >= 2 }
	if !complete(recipientWire) {
		waitNoteUsePacket(t, ctx, picker, "recipient Take Item and item retirement", func(p conformance.Packet) bool {
			observe(p)
			return complete(recipientWire)
		})
	}
	if !complete(ownerWire) {
		waitNoteUsePacket(t, ctx, thrower, "thrower observes actual third-party pickup", func(p conformance.Packet) bool {
			ownerWire.observe(p)
			return complete(ownerWire)
		})
	}

	for _, query := range []struct{ clause, marker string }{
		{"if", "cold-thrower-criterion-earned"}, {"unless", "cold-thrower-criterion-incomplete"},
	} {
		if err := picker.Command(fmt.Sprintf("execute %s entity @s[advancements={coldthrow:received={caught=true}}] run tellraw @s %q", query.clause, query.marker)); err != nil {
			t.Fatal(err)
		}
	}
	var earned, incomplete bool
	noteUseFence(t, ctx, picker, "cold-thrower-pickup-fence", func(p conformance.Packet) {
		observe(p)
		earned = earned || compactSaveLiteralToken(p, "cold-thrower-criterion-earned")
		incomplete = incomplete || compactSaveLiteralToken(p, "cold-thrower-criterion-incomplete")
	})
	noteUseFence(t, ctx, thrower, "cold-thrower-observer-fence", ownerWire.observe)
	want := []allayPickupReceipt{
		{packet: server.IDPlayTakeItem, item: item, collector: picker.EntityID, count: 3},
		{packet: server.IDPlayRemoveEntity, item: item},
	}
	for _, wire := range []*allayPickupWire{ownerWire, recipientWire} {
		if got := coldThrowerPickup(wire, item); !slices.Equal(got, want) {
			t.Fatalf("pickup receipts=%+v, want %+v", got, want)
		}
	}
	main, _ := queryHeldNoteHeadHands(t, ctx, picker, 8814)
	requireColdThrowerStack(t, main)
	d.expectAge(age)
	if !earned || incomplete || rewards != 1 {
		t.Fatalf("physical pickup of %v had Thrower=%#v earned=%v incomplete=%v reward receipts=%d",
			uuid, loaded["Thrower"], earned, incomplete, rewards)
	}
	t.Logf("cold item=%v live Thrower=%#v actual collector=%d item receipts=%+v earned=%v reward receipts=%d",
		uuid, loaded["Thrower"], picker.EntityID, want, earned, rewards)
}

func checkColdThrowerPlayer(t *testing.T, tag map[string]any, uuid [4]int32) {
	t.Helper()
	health, ok := tag["Health"].(float32)
	if !ok || health <= 0 || !coldThrowerIs(tag["UUID"], uuid) {
		t.Fatalf("expected living player %v, got UUID=%#v Health=%#v", uuid, tag["UUID"], tag["Health"])
	}
}

func coldThrowerIs(value any, uuid [4]int32) bool {
	words, ok := value.([]int32)
	return ok && slices.Equal(words, uuid[:])
}

func requireColdThrowerStack(t *testing.T, stack map[string]any) {
	t.Helper()
	components, _ := stack["components"].(map[string]any)
	name, _ := components["minecraft:custom_name"].(string)
	if component, ok := components["minecraft:custom_name"].(map[string]any); ok {
		name, _ = component["text"].(string)
	}
	if !heldNoteHeadStackIs(stack, "minecraft:emerald", 3) || name != coldThrowerItemName {
		t.Fatalf("item=%#v, want three emeralds named %q", stack, coldThrowerItemName)
	}
}

func checkColdThrowerReadyItem(t *testing.T, tag map[string]any) [3]float64 {
	t.Helper()
	requireColdThrowerStack(t, allayPickupGroundStack(tag))
	if delay, present := tag["PickupDelay"]; (present && delay != int16(0)) || tag["Owner"] != nil {
		t.Fatalf("item did not remain freely pickable: PickupDelay=%#v Owner=%#v", delay, tag["Owner"])
	}
	vec, ok := tag["Pos"].(nbt.List)
	if !ok || vec.Elem != nbt.TagDouble || len(vec.Items) != 3 {
		t.Fatalf("item position is not a typed three-vector: %#v", tag["Pos"])
	}
	var pos [3]float64
	for i, value := range vec.Items {
		var valid bool
		pos[i], valid = value.(float64)
		if !valid || math.IsNaN(pos[i]) || math.IsInf(pos[i], 0) {
			t.Fatalf("nonfinite item position: %#v", tag["Pos"])
		}
	}
	if pos[0] < 2 || pos[0] >= 14 || pos[1] < 161.99 || pos[1] > 162.5 || pos[2] < 1 || pos[2] >= 15 {
		t.Fatalf("item left the supported pickup arena: %v", pos)
	}
	return pos
}

func readColdThrowerSavedItem(t *testing.T, root string, itemUUID, actorUUID [4]int32) map[string]any {
	t.Helper()
	chunks, err := world.LoadEntityRegionChunks(world.DimensionDir(root, "minecraft:overworld"))
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]any
	for chunk, rows := range chunks {
		for _, row := range rows {
			if !coldThrowerIs(row["UUID"], itemUUID) {
				continue
			}
			if saved != nil || chunk != [2]int32{0, 0} || row["id"] != "minecraft:item" || !coldThrowerIs(row["Thrower"], actorUUID) {
				t.Fatalf("wrong or duplicate saved source %v in chunk %v: %#v", itemUUID, chunk, row)
			}
			saved = row
		}
	}
	if saved == nil {
		t.Fatalf("source item UUID %v absent from %s", itemUUID, root)
	}
	checkColdThrowerReadyItem(t, saved)
	return saved
}

func prepareColdThrowerItem(t *testing.T, ctx context.Context, c *conformance.PlayClient, uuid [4]int32, pos [3]float64, wire *allayPickupWire, forceColumn bool) int32 {
	t.Helper()
	var sawColumn, pending, resident bool
	var item int32
	observe := func(p conformance.Packet) {
		spawns, receipts := len(wire.spawns), len(wire.receipts)
		wire.observe(p)
		r := protocol.NewPacketReader(p.Data)
		switch p.ID {
		case server.IDPlayChunkData:
			x, a := r.Int()
			z, b := r.Int()
			if a != nil || b != nil {
				t.Fatalf("malformed cold item chunk data: %v/%v", a, b)
			}
			if x == 0 && z == 0 {
				sawColumn, pending = true, true
			}
		case server.IDPlayChunkBatchDone:
			resident = resident || pending
			pending = false
		case server.IDPlayForgetChunk:
			key, err := r.Long()
			if err != nil || r.Remaining() != 0 {
				t.Fatalf("malformed cold item forgotten chunk: %x", p.Data)
			}
			if key == 0 {
				resident, pending = false, false
			}
		case server.IDPlaySpawnEntity:
			for _, spawn := range wire.spawns[spawns:] {
				if spawn.uuid == uuid {
					item = spawn.id
				}
			}
		case server.IDPlayRemoveEntity:
			for _, receipt := range wire.receipts[receipts:] {
				if receipt.item == item {
					item = 0
				}
			}
		}
	}
	for _, p := range c.InitialPackets() {
		observe(p)
	}
	if forceColumn {
		notePowerCommand(t, ctx, c, "forceload add 7 6", "commands.forceload.added.single", "cold-thrower-force-column", observe)
	}
	// Keep the cold join receipt, then actively admit both views while
	// remaining outside the marked item's pickup range.
	if err := c.Command(fmt.Sprintf("tp @s %g %.1f %g 180 0", pos[0], pos[1], pos[2])); err != nil {
		t.Fatal(err)
	}
	waitNoteUsePacket(t, ctx, c, "cold observer teleported within source column", func(p conformance.Packet) bool {
		observe(p)
		if p.ID != server.IDPlaySyncPos {
			return false
		}
		x, y, z, ok := parseSyncPos(p.Data)
		return ok && [3]float64{x, y, z} == pos
	})
	if err := c.Move(pos[0], pos[1], pos[2], 180, 0, true); err != nil {
		t.Fatal(err)
	}
	if err := c.SendPacket(server.IDPlayClientTickEndSB, nil); err != nil {
		t.Fatal(err)
	}

	const witness = "cold-thrower-selector-ready"
	selector := fmt.Sprintf(`@e[type=minecraft:item,x=7.5,y=162,z=6,distance=..8,nbt={UUID:[I;%d,%d,%d,%d],Item:{id:"minecraft:emerald",count:3}}]`,
		uuid[0], uuid[1], uuid[2], uuid[3])
	condition := fmt.Sprintf("execute if entity @s[x=%g,y=%g,z=%g,distance=..0.001] if loaded 7 162 6 if entity %s run tellraw @s %q",
		pos[0], pos[1], pos[2], selector, witness)
	start := readNotePlaybackAge(t, ctx, c, observe)
	end := start
	var live bool
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); {
		if err := c.Command(condition); err != nil {
			t.Fatal(err)
		}
		live = false
		noteUseFence(t, ctx, c, "cold-thrower-admission-fence", func(p conformance.Packet) {
			observe(p)
			live = live || compactSaveLiteralToken(p, witness)
		})
		end = readNotePlaybackAge(t, ctx, c, observe)
		if resident && item != 0 && live && end > start {
			t.Logf("%s admitted column and saved UUID %v item=%d at world ages %d→%d", c.Username(), uuid, item, start, end)
			return item
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%s cold readiness: column_data=%t resident=%t source/pose_selector=%t tracked_id=%d expected_UUID=%v world=%d→%d item_spawns=%+v",
		c.Username(), sawColumn, resident, live, item, uuid, start, end, wire.spawns)
	return 0
}

func coldThrowerPickup(wire *allayPickupWire, item int32) []allayPickupReceipt {
	var receipts []allayPickupReceipt
	for _, receipt := range wire.receipts {
		if receipt.item == item && (receipt.packet == server.IDPlayTakeItem || receipt.packet == server.IDPlayRemoveEntity) {
			receipts = append(receipts, receipt)
		}
	}
	return receipts
}
