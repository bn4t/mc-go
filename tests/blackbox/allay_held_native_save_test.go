//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

const coldAllayHeldActor = "AllayHeldSave"

var coldAllayHeldActorPosition = [3]float64{7.5, 162, 9.5}

// TestAllayHeldNativeSaveParity records a real survival handoff in
// each writer, then compares typed files and cold take-back behavior.
func TestAllayHeldNativeSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	actorUUID := coldAllayHeldUUIDWords(server.OfflineUUID(coldAllayHeldActor))
	ignore := func(conformance.Packet) {}
	startJava := func(dir string) (*conformance.PlayClient, func()) {
		t.Helper()
		port, ok := freePort()
		if !ok {
			t.Fatal("loopback port unavailable")
		}
		addr, say, wait := vanillaConsole(t, jar, port, map[string]string{
			"gamemode": "survival", "view-distance": "2", "simulation-distance": "2",
		}, map[string]string{"ops.json": opsJSONFor(coldAllayHeldActor)}, dir)
		c := compactSaveOpen(t, ctx, addr, 776, coldAllayHeldActor)
		return c, func() {
			_ = c.Close()
			say("stop")
			if code := wait(); code != 0 {
				t.Fatalf("Java in %s exited %d:\n%s", dir, code, vanillaLogTailText(dir))
			}
		}
	}
	startGo := func(dir string) (*server.Server, *conformance.PlayClient) {
		t.Helper()
		port, ok := freePort()
		if !ok {
			t.Fatal("loopback port unavailable")
		}
		var runtime *server.Server
		addr := startMcGoCfg(t, port, func(s *server.Server) {
			runtime = s
			s.WorldDir = dir
			s.GameMode = server.GameModeSurvival
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.OpsRequired = true
			s.SetOpLevel(coldAllayHeldActor, 4)
		})
		return runtime, compactSaveOpen(t, ctx, addr, 776, coldAllayHeldActor)
	}
	writeHandoff := func(c *conformance.PlayClient, source string) [4]int32 {
		t.Helper()
		d := movingBorderDriver{t: t, ctx: ctx, client: c}
		movingBorderReply(t, d.command("fill 4 161 5 11 161 12 minecraft:dirt"), "commands.fill.success")
		placeNoteUsePlayer(t, ctx, c, coldAllayHeldActorPosition)
		movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
		id, uuid := summonAllayNoteListener(t, ctx, c, "cold_held_allay")
		stepColdAllayHeld(t, &d, 3, ignore)
		if before := queryColdAllayHeldTag(t, ctx, c, id, uuid, 730, ignore); coldAllayHeldMain(before) != nil || coldAllayHeldLiked(before) != nil {
			t.Fatalf("fresh Allay started with hand or liked owner: %#v", before)
		}
		movingBorderReply(t, d.command("item replace entity @s weapon.mainhand with minecraft:emerald 1"), "commands.item.entity.set.success.single")
		if main, _ := queryHeldNoteHeadHands(t, ctx, c, 731); !heldNoteHeadStackIs(main, "minecraft:emerald", 1) {
			t.Fatalf("handoff source did not hold one emerald: %#v", main)
		}

		var slots []server.ItemStack
		observe := func(p conformance.Packet) {
			if item, found := coldAllayHeldEquipmentPacket(t, p, id); found {
				slots = append(slots, item)
			}
		}
		coldAllayHeldInteract(t, c, id)
		noteUseFence(t, ctx, c, "cold-allay-source-interact", observe)
		stepColdAllayHeld(t, &d, 2, observe)
		live := queryColdAllayHeldTag(t, ctx, c, id, uuid, 732, observe)
		emerald, ok := world.ItemID("emerald")
		if !ok || len(slots) == 0 || slots[len(slots)-1] != (server.ItemStack{ID: emerald, Count: 1}) {
			t.Fatalf("handoff did not publish a single emerald in the Allay's main hand: %+v", slots)
		}
		if main, _ := queryHeldNoteHeadHands(t, ctx, c, 733); main != nil {
			t.Fatalf("handoff did not consume the player's one emerald: %#v", main)
		}
		checkColdAllayHeldState(t, source+" live after Survival handoff", live, actorUUID)
		return uuid
	}

	javaRoot := t.TempDir()
	javaWorld := filepath.Join(javaRoot, "world")
	java, stopJava := startJava(javaRoot)
	javaUUID := writeHandoff(java, "Java")
	javaDriver := movingBorderDriver{t: t, ctx: ctx, client: java}
	movingBorderReply(t, javaDriver.command("save-all flush"), "commands.save.success")
	checkColdAllayHeldState(t, "Java completed file", savedColdAllayHeld(t, javaWorld, javaUUID), actorUUID)
	javaColdRoot := t.TempDir()
	javaColdWorld := filepath.Join(javaColdRoot, "world")
	goReadWorld := filepath.Join(t.TempDir(), "world")
	copyVerifiedNormalColdWorld(t, javaWorld, javaColdWorld, "Java Allay to cold Java control")
	copyVerifiedNormalColdWorld(t, javaWorld, goReadWorld, "Java Allay to cold Go")
	checkColdAllayHeldState(t, "Java file copied to Go", savedColdAllayHeld(t, goReadWorld, javaUUID), actorUUID)
	stopJava()

	javaCold, stopJavaCold := startJava(javaColdRoot)
	readColdAllayHeld(t, ctx, javaCold, javaUUID, actorUUID, "Java cold reference")
	stopJavaCold()

	goReader, goReadClient := startGo(goReadWorld)
	readColdAllayHeld(t, ctx, goReadClient, javaUUID, actorUUID, "Go cold load of Java file")
	_ = goReadClient.Close()
	goReader.Stop()

	goWorld := filepath.Join(t.TempDir(), "world")
	goWriter, goClient := startGo(goWorld)
	goUUID := writeHandoff(goClient, "Go")
	if err := goWriter.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	checkColdAllayHeldState(t, "Go completed file", savedColdAllayHeld(t, goWorld, goUUID), actorUUID)
	goColdWorld := filepath.Join(t.TempDir(), "world")
	javaReadRoot := t.TempDir()
	javaReadWorld := filepath.Join(javaReadRoot, "world")
	copyVerifiedNormalColdWorld(t, goWorld, goColdWorld, "Go Allay to cold Go")
	copyVerifiedNormalColdWorld(t, goWorld, javaReadWorld, "Go Allay to cold Java")
	checkColdAllayHeldState(t, "Go file copied to Go", savedColdAllayHeld(t, goColdWorld, goUUID), actorUUID)
	checkColdAllayHeldState(t, "Go file copied to Java", savedColdAllayHeld(t, javaReadWorld, goUUID), actorUUID)
	_ = goClient.Close()
	goWriter.Stop()

	goColdServer, goCold := startGo(goColdWorld)
	readColdAllayHeld(t, ctx, goCold, goUUID, actorUUID, "Go cold load of Go file")
	_ = goCold.Close()
	goColdServer.Stop()

	javaReader, stopJavaReader := startJava(javaReadRoot)
	readColdAllayHeld(t, ctx, javaReader, goUUID, actorUUID, "Java cold load of Go file")
	stopJavaReader()
}

func readColdAllayHeld(t *testing.T, ctx context.Context, c *conformance.PlayClient, uuid, actorUUID [4]int32, phase string) {
	t.Helper()
	id := prepareColdAllayHeldJoin(t, ctx, c, uuid, phase)
	d := movingBorderDriver{t: t, ctx: ctx, client: c}
	ignore := func(conformance.Packet) {}
	cold := queryColdAllayHeldTag(t, ctx, c, id, uuid, 740, ignore)
	checkColdAllayHeldState(t, phase+" typed cold Allay", cold, actorUUID)
	if main, _ := queryHeldNoteHeadHands(t, ctx, c, 741); main != nil {
		t.Fatalf("%s owner had a stack before empty-hand take-back: %#v", phase, main)
	}
	var slots []server.ItemStack
	observe := func(p conformance.Packet) {
		if item, found := coldAllayHeldEquipmentPacket(t, p, id); found {
			slots = append(slots, item)
		}
	}
	coldAllayHeldInteract(t, c, id)
	noteUseFence(t, ctx, c, "cold-allay-take-back", observe)
	stepColdAllayHeld(t, &d, 2, observe)
	after := queryColdAllayHeldTag(t, ctx, c, id, uuid, 742, observe)
	player, _ := queryHeldNoteHeadHands(t, ctx, c, 743)
	t.Logf("%s after real empty-hand take-back Allay %d UUID=%v typed main=%#v liked=%#v wire=%+v player=%#v",
		phase, id, uuid, coldAllayHeldMain(after), coldAllayHeldLiked(after), slots, player)
	wantPlayer := map[string]any{"Slot": int8(0), "count": int32(1), "id": "minecraft:emerald"}
	if !reflect.DeepEqual(player, wantPlayer) || coldAllayHeldMain(after) != nil || coldAllayHeldLiked(after) != nil ||
		len(slots) == 0 || slots[len(slots)-1] != (server.ItemStack{}) {
		t.Fatalf("%s cold take-back failed: player=%#v want=%#v AllayHand=%#v Brain=%#v wire=%+v",
			phase, player, wantPlayer, coldAllayHeldMain(after), after["Brain"], slots)
	}
}

// prepareColdAllayHeldJoin keeps startup capture active while the receiving
// server admits the saved entity and terrain. The interaction starts frozen.
func prepareColdAllayHeldJoin(t *testing.T, ctx context.Context, c *conformance.PlayClient, uuid [4]int32, phase string) int32 {
	t.Helper()
	initial := c.InitialPackets()
	if err := checkColdJoinPosition(initial, coldAllayHeldActorPosition); err != nil {
		t.Fatalf("%s owner position: %v", phase, err)
	}
	typ, ok := server.EntityTypeID("allay")
	if !ok {
		t.Fatal("missing Allay wire type")
	}
	type spawnReceipt struct {
		id   int32
		uuid [4]int32
		pos  [3]float64
	}
	var spawns []spawnReceipt
	var id int32
	var pendingColumn, resident bool
	observe := func(p conformance.Packet) {
		r := protocol.NewPacketReader(p.Data)
		switch p.ID {
		case server.IDPlayChunkData:
			x, a := r.Int()
			z, b := r.Int()
			if a != nil || b != nil {
				t.Fatalf("%s malformed Chunk Data coordinates: %v/%v", phase, a, b)
			}
			pendingColumn = pendingColumn || (x == 0 && z == 0)
		case server.IDPlayChunkBatchDone:
			resident = resident || pendingColumn
			pendingColumn = false
		case server.IDPlayForgetChunk:
			key, err := r.Long()
			if err != nil || r.Remaining() != 0 {
				t.Fatalf("%s malformed Forget Chunk %x: %v", phase, p.Data, err)
			}
			if key == 0 {
				resident, pendingColumn = false, false
			}
		case server.IDPlaySpawnEntity:
			gotID, a := r.VarInt()
			gotUUID, b := r.UUID()
			gotType, e := r.VarInt()
			if a != nil || b != nil || e != nil {
				t.Fatalf("%s malformed Add Entity %x", phase, p.Data)
			}
			words := coldAllayHeldUUIDWords(gotUUID)
			if gotType != typ && words == uuid {
				t.Fatalf("%s saved Allay UUID %v was spawned with type %d", phase, uuid, gotType)
			}
			if gotType != typ {
				return
			}
			x, a := r.Double()
			y, b := r.Double()
			z, e := r.Double()
			if a != nil || b != nil || e != nil || gotID <= 0 || gotID == c.EntityID {
				t.Fatalf("%s invalid Allay Add Entity %x", phase, p.Data)
			}
			spawns = append(spawns, spawnReceipt{gotID, words, [3]float64{x, y, z}})
			if words == uuid {
				id = gotID
			}
		case server.IDPlayRemoveEntity:
			count, err := r.VarInt()
			if err != nil || count < 0 || int(count) > r.Remaining() {
				t.Fatalf("%s malformed Remove Entities %x: %v", phase, p.Data, err)
			}
			for range count {
				removed, err := r.VarInt()
				if err != nil {
					t.Fatalf("%s malformed removed entity in %x: %v", phase, p.Data, err)
				}
				if removed == id {
					id = 0
				}
			}
		}
	}
	for _, p := range initial {
		observe(p)
	}

	// OpenPlay has confirmed the absolute saved teleport and sent
	// Player Loaded. Echo that position while retaining Add Entity and
	// chunk batches, then query the authoritative owner and target.
	pos := coldAllayHeldActorPosition
	if err := c.Move(pos[0], pos[1], pos[2], 180, 0, true); err != nil {
		t.Fatal(err)
	}
	const ownerToken = "cold-allay-owner-ready"
	if err := c.Command(fmt.Sprintf("execute if entity @s[x=%g,y=%g,z=%g,distance=..0.001] run tellraw @s %q", pos[0], pos[1], pos[2], ownerToken)); err != nil {
		t.Fatal(err)
	}
	var ownerReady bool
	noteUseFence(t, ctx, c, "cold-allay-owner-fence", func(p conformance.Packet) {
		observe(p)
		ownerReady = ownerReady || compactSaveLiteralToken(p, ownerToken)
	})
	if !ownerReady {
		t.Fatalf("%s missing live owner pose %v (actor=%d, column=%t, Allay spawns=%+v)", phase, pos, c.EntityID, resident, spawns)
	}

	start := readNotePlaybackAge(t, ctx, c, observe)
	age := start
	var count int32
	deadline := time.Now().Add(15 * time.Second)
	for serial := 0; time.Now().Before(deadline) && age-start <= 80; serial++ {
		if err := c.Command(fmt.Sprintf("execute if entity @e[type=minecraft:allay,tag=cold_held_allay,x=%g,y=%g,z=%g,distance=..4]", pos[0], pos[1], pos[2])); err != nil {
			t.Fatal(err)
		}
		count = -1
		noteUseFence(t, ctx, c, fmt.Sprintf("cold-allay-count-%d", serial), func(p conformance.Packet) {
			observe(p)
			if p.ID != server.IDPlaySystemChatCB {
				return
			}
			key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
			if !ok {
				return
			}
			switch {
			case key == "commands.execute.conditional.fail" && len(args) == 0:
				count = 0
			case key == "commands.execute.conditional.pass_count" && len(args) == 1:
				value, ok := unwrapComponentArgument(args[0]).(int32)
				if !ok {
					t.Fatalf("%s malformed Allay selector count: %#v", phase, args)
				}
				count = value
			}
		})
		if count < 0 || count > 1 {
			t.Fatalf("%s invalid Allay selector count %d (owner=%v, column=%t, expected UUID=%v, spawns=%+v)", phase, count, pos, resident, uuid, spawns)
		}
		age = readNotePlaybackAge(t, ctx, c, observe)
		if resident && count == 1 && id != 0 && age > start {
			break
		}
	}
	if !resident || count != 1 || id == 0 || age <= start {
		t.Fatalf("%s cold Allay readiness: owner=%v actor=%d column=%t selector=%d expected UUID=%v tracked id=%d spawns=%+v age %d→%d initial packets=%d",
			phase, pos, c.EntityID, resident, count, uuid, id, spawns, start, age, len(initial))
	}
	t.Logf("%s cold Allay ready: owner=%v actor=%d column=(0,0) selector=%d saved UUID=%v id=%d spawns=%+v age %d→%d initial packets=%d",
		phase, pos, c.EntityID, count, uuid, id, spawns, start, age, len(initial))
	previous := id
	notePowerCommand(t, ctx, c, "tick freeze", "commands.tick.status.frozen", "cold-allay-ready-freeze", observe)
	if !resident || id != previous {
		t.Fatalf("%s lost Allay or column during freeze (id=%d, previous=%d, column=%t, spawns=%+v)", phase, id, previous, resident, spawns)
	}
	return id
}

func savedColdAllayHeld(t *testing.T, root string, uuid [4]int32) map[string]any {
	t.Helper()
	chunks, err := world.LoadEntityRegionChunks(world.DimensionDir(root, "minecraft:overworld"))
	if err != nil {
		t.Fatalf("read Allay entity regions in %s: %v", root, err)
	}
	var saved map[string]any
	for chunk, rows := range chunks {
		for _, row := range rows {
			if !reflect.DeepEqual(row["UUID"], uuid[:]) {
				continue
			}
			if row["id"] != "minecraft:allay" || chunk != [2]int32{0, 0} || saved != nil {
				t.Fatalf("wrong or duplicate native Allay UUID %v in chunk %v: %#v", uuid, chunk, row)
			}
			saved = row
		}
	}
	if saved == nil {
		t.Fatalf("no native Allay entity-region record for UUID %v in %s", uuid, root)
	}
	return saved
}

func checkColdAllayHeldState(t *testing.T, phase string, tag map[string]any, liked [4]int32) {
	t.Helper()
	main, owner := coldAllayHeldMain(tag), coldAllayHeldLiked(tag)
	t.Logf("%s pose=%#v UUID=%#v main=%#v liked_player=%#v Inventory=%#v",
		phase, tag["Pos"], tag["UUID"], main, owner, tag["Inventory"])
	if raw, present := tag["Inventory"]; present {
		items, ok := raw.(nbt.List)
		if !ok || len(items.Items) != 0 {
			t.Fatalf("%s Allay pickup inventory should be empty: %#v", phase, raw)
		}
	}
	wantMain := map[string]any{"count": int32(1), "id": "minecraft:emerald"}
	wantOwner := map[string]any{"value": liked[:]}
	if !reflect.DeepEqual(main, wantMain) || !reflect.DeepEqual(owner, wantOwner) {
		t.Fatalf("%s Allay main=%#v liked_player=%#v, want %#v and %#v", phase, main, owner, wantMain, wantOwner)
	}
}

func queryColdAllayHeldTag(t *testing.T, ctx context.Context, c *conformance.PlayClient, id int32, uuid [4]int32, tx int32, observe func(conformance.Packet)) map[string]any {
	t.Helper()
	var request protocol.Buffer
	request.VarInt(tx)
	request.VarInt(id)
	if err := c.SendPacket(server.IDPlayEntityTagQuerySB, request.Bytes()); err != nil {
		t.Fatal(err)
	}
	p := waitNoteUsePacket(t, ctx, c, "cold Allay typed entity", func(p conformance.Packet) bool {
		observe(p)
		return p.ID == server.IDPlayTagQueryCB
	})
	r := bytes.NewReader(p.Data)
	got, a := protocol.ReadVarInt(r)
	value, b := nbt.ReadUnnamed(r)
	tag, ok := value.(map[string]any)
	if a != nil || b != nil || !ok || got != tx || r.Len() != 0 || !reflect.DeepEqual(tag["UUID"], uuid[:]) {
		t.Fatalf("cold Allay %d query %d returned tx=%d uuid=%v root=%#v errors=%v/%v", id, tx, got, uuid, value, a, b)
	}
	pos, ok := tag["Pos"].(nbt.List)
	if !ok || pos.Elem != nbt.TagDouble || len(pos.Items) != 3 {
		t.Fatalf("Allay %d missing a typed position: %#v", id, tag["Pos"])
	}
	var dist2 float64
	for i, value := range pos.Items {
		v, ok := value.(float64)
		if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
			t.Fatalf("Allay %d invalid position coordinate %#v", id, value)
		}
		d := v - coldAllayHeldActorPosition[i]
		dist2 += d * d
	}
	if dist2 > 9 {
		t.Fatalf("Allay %d left interaction range at %v", id, pos)
	}
	return tag
}

func coldAllayHeldInteract(t *testing.T, c *conformance.PlayClient, id int32) {
	t.Helper()
	var p protocol.Buffer
	p.VarInt(id)
	p.VarInt(0)
	p.Raw(lpVec3(0, 0.2, 0))
	p.Bool(false)
	if err := c.SendPacket(server.IDPlayInteractSB, p.Bytes()); err != nil {
		t.Fatal(err)
	}
}

func coldAllayHeldEquipmentPacket(t *testing.T, p conformance.Packet, id int32) (server.ItemStack, bool) {
	t.Helper()
	var main server.ItemStack
	if p.ID != server.IDPlaySetEquipment {
		return main, false
	}
	r := protocol.NewPacketReader(p.Data)
	entity, err := r.VarInt()
	if err != nil {
		t.Fatalf("Allay equipment malformed entity id %x: %v", p.Data, err)
	}
	if entity != id {
		return main, false
	}
	found := false
	for {
		slot, a := r.Byte()
		it, b := readSlotBB(r)
		if a != nil || b != nil {
			t.Fatalf("Allay equipment %x: %v/%v", p.Data, a, b)
		}
		if slot&0x7f == 0 {
			main, found = it, true
		}
		if slot&0x80 == 0 {
			if r.Remaining() != 0 {
				t.Fatalf("trailing Allay equipment bytes %x", p.Data)
			}
			return main, found
		}
	}
}

func stepColdAllayHeld(t *testing.T, d *movingBorderDriver, n int64, observe func(conformance.Packet)) {
	t.Helper()
	start := readNotePlaybackAge(t, d.ctx, d.client, observe)
	notePowerCommand(t, d.ctx, d.client, fmt.Sprintf("tick step %d", n), "commands.tick.step.success", "cold-allay-step", observe)
	if after := waitNotePlaybackAge(t, d.ctx, d.client, start+n, observe); after != start+n {
		t.Fatalf("Allay step advanced %d to %d, expected %d ticks", start, after, n)
	}
}

func coldAllayHeldMain(tag map[string]any) map[string]any {
	equipment, _ := tag["equipment"].(map[string]any)
	main, _ := equipment["mainhand"].(map[string]any)
	return main
}

func coldAllayHeldLiked(tag map[string]any) any {
	brain, _ := tag["Brain"].(map[string]any)
	memories, _ := brain["memories"].(map[string]any)
	return memories["minecraft:liked_player"]
}

func coldAllayHeldUUIDWords(uuid [16]byte) [4]int32 {
	var words [4]int32
	for i := range words {
		words[i] = int32(binary.BigEndian.Uint32(uuid[4*i:]))
	}
	return words
}
