package blackbox

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// Oracle: 26.2 SHA-1 823e2250d24b3ddac457a60c92a6a941943fcd6a,
// wire plus Temurin25 measurements of BundleItem click overrides,
// BundleContents.Mutable and AbstractContainerMenu.setSelectedBundleItemIndex.
func TestBundleInventoryParity(t *testing.T) {
	tg := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor("BundleV", "BundleM")}, nil)
	defer tg.cleanup()
	run := func(addr, name string) []string {
		d := newClickDriverOn(t, addr, name, "minecraft:chest", 2, [][2]string{{"hotbar.0", "minecraft:bundle"}, {"hotbar.1", "minecraft:stone 20"}, {"hotbar.2", "minecraft:dirt 11"}, {"hotbar.3", "minecraft:stone 60"}, {"hotbar.4", "minecraft:egg 2"}, {"hotbar.5", "minecraft:bundle"}}, nil)
		// Wait for an ordered gameplay reply after each input. A quiet
		// interval alone can leave the previous cursor in the snapshot.
		d.clickQuery = 1
		var out []string
		check := func(tag string, slots ...int32) {
			line := tag + " cursor=" + d.snap.carried
			for _, slot := range slots {
				line += fmt.Sprintf(" %d=%s", slot, d.snap.menu[slot])
			}
			out = append(out, line)
		}
		d.click("lift-bundle", 54, 0, 0, false, false)
		d.click("insert-stone", 55, 0, 0, false, false)
		d.click("insert-dirt", 56, 0, 0, false, false)
		check("two-types", 55, 56)
		d.click("extract-newest", 0, 1, 0, false, false)
		check("newest", 0)
		if want := stackKey(server.ItemStack{ID: world.ItemIDs["dirt"], Count: 11}); d.snap.menu[0] != want {
			t.Fatalf("%s newest item %s, want %s", name, d.snap.menu[0], want)
		}
		d.click("reinsert-dirt", 0, 0, 0, false, false)
		d.click("store-bundle", 2, 0, 0, false, false)
		selectIndex := func(index int32) {
			var b protocol.Buffer
			b.VarInt(2)
			b.VarInt(index)
			if err := d.pw.WritePacket(server.IDPlayBundleItemSelectedSB, b.Bytes()); err != nil {
				t.Fatal(err)
			}
			d.awaitClickQuery("bundle selection", func(pkts []usePkt) { d.foldPkts(pkts) })
		}
		selectIndex(1)
		d.click("extract-selected", 2, 1, 0, false, false)
		check("selected", 2)
		if !strings.Contains(d.snap.carried, "#20") {
			t.Fatalf("%s selected extraction=%s", name, d.snap.carried)
		}
		d.click("put-back", 2, 0, 0, false, false)
		selectIndex(1)
		selectIndex(1)
		d.click("toggle-clears", 2, 1, 0, false, false)
		check("toggle", 2)
		d.click("stash-extracted", 3, 0, 0, false, false)
		selectIndex(99)
		d.click("invalid-clears", 2, 1, 0, false, false)
		check("invalid", 2, 3)
		d.click("stash-last", 4, 0, 0, false, false)
		d.click("lift-empty", 2, 0, 0, false, false)
		d.click("insert-sixty", 57, 0, 0, false, false)
		d.click("insert-egg-cap", 58, 0, 0, false, false)
		check("capacity", 57, 58)
		d.click("extract-egg", 5, 1, 0, false, false)
		d.click("insert-empty-bundle", 59, 0, 0, false, false)
		check("nested-overhead", 5, 58, 59)

		return out
	}
	want := run(tg.vanilla, "BundleV")
	got := run(tg.mcgo, "BundleM")
	for i := range want {
		t.Logf("vanilla %s; mcgo %s", want[i], got[i])
		if want[i] != got[i] {
			t.Errorf("bundle step%d differs", i)
		}
	}
}

func TestBundleUseParity(t *testing.T) {
	tg := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor("BundleUseV", "BundleUseM")}, nil)
	defer tg.cleanup()
	run := func(addr, name string) string {
		d := newClickDriverOn(t, addr, name, "minecraft:chest", 2, [][2]string{{"hotbar.0", `minecraft:bundle[bundle_contents=[{id:"minecraft:stone",count:4},{id:"minecraft:dirt",count:3},{id:"minecraft:sand",count:2}]]`}}, nil)
		d.close()
		d.click("sync-player", 9, 0, 0, true, true)
		if held := d.snap.p0[36]; !strings.Contains(held, "bundle:") {
			t.Fatalf("%s did not receive the filled bundle: %s", name, held)
		}
		waitBundleUsePairing(t, d)
		d.sink.take()
		d.soundIDs = map[int32]int{}
		removeID, _ := server.SoundEventID("item.bundle.remove_one")
		dropID, _ := server.SoundEventID("item.bundle.drop_contents")
		empty := stackKey(server.ItemStack{ID: world.ItemIDs["bundle"], Count: 1})
		seen := make(map[int32]bool)
		collect := func(batch []usePkt) {
			d.foldPkts(batch)
			for _, packet := range batch {
				if id, _, ok := bundleUseItemSpawn(t, packet); ok {
					seen[id] = true
				}
			}
		}
		sendUseItem(t, d.pw, 0, 100)
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			collect(d.sink.take())
			if d.snap.p0[36] == empty && len(seen) >= 3 && d.soundIDs[dropID+1] >= 3 {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		var release protocol.Buffer
		release.VarInt(5)
		release.Position(0, 0, 0)
		release.Byte(0)
		release.VarInt(101)
		if err := d.pw.WritePacket(server.IDPlayPlayerActionSB, release.Bytes()); err != nil {
			t.Fatal(err)
		}
		settleUse(t, d.sink, collect, "bundle-release")
		result := fmt.Sprintf("held=%s spawns=%d remove=%d drop=%d", d.snap.p0[36], len(seen), d.soundIDs[removeID+1], d.soundIDs[dropID+1])
		if d.snap.p0[36] != empty || len(seen) != 3 || d.soundIDs[removeID+1] != 0 || d.soundIDs[dropID+1] != 3 {
			t.Errorf("%s incomplete ejection: %s", name, result)
		}
		return result
	}
	want := run(tg.vanilla, "BundleUseV")
	got := run(tg.mcgo, "BundleUseM")
	t.Logf("vanilla %s; mcgo %s", want, got)
	if want != got {
		t.Fatal("bundle use differs")
	}
}

// An open menu proves interaction reach but does not require the owner's
// chunk to be ready for entity pairing. Witness a real item in that same
// column before sending the single bundle use.
func waitBundleUsePairing(t *testing.T, d *clickDriver) {
	t.Helper()
	x := d.stationX - 2
	// The integer teleport can center the horizontal coordinates. Both
	// possible positions lie in this same owner column.
	condition := fmt.Sprintf("execute if entity @s[x=%g,y=-60,z=2.25,distance=..0.5] if loaded %d -60 2", float64(x)+.25, x)
	loaded := false
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline) && !loaded; {
		sendCommand(t, d.pw, condition)
		awaitBundleUsePacket(t, d, "owner position and loaded column", func(p usePkt) bool {
			if p.id != server.IDPlaySystemChatCB {
				return false
			}
			key, _, ok := componentArgs(fmt.Sprintf("%#x:%s", p.id, p.data))
			loaded = ok && key == "commands.execute.conditional.pass"
			return loaded || (ok && key == "commands.execute.conditional.fail")
		})
		if !loaded {
			time.Sleep(200 * time.Millisecond)
		}
	}
	if !loaded {
		t.Fatalf("%s owner position or column (%d,0) remained unready", d.name, x>>4)
	}

	const marker = "bundle_pairing_witness"
	pos := [3]float64{float64(x) + .5, -58.5, 2.5}
	sendCommand(t, d.pw, fmt.Sprintf(`summon minecraft:item %g %g %g {Tags:["%s"],Item:{id:"minecraft:gold_ingot",count:1},PickupDelay:32767s,NoGravity:1b,Motion:[0.0d,0.0d,0.0d]}`,
		pos[0], pos[1], pos[2], marker))
	var witness int32
	awaitBundleUsePacket(t, d, "same-column tracking item", func(p usePkt) bool {
		id, joined, ok := bundleUseItemSpawn(t, p)
		if ok && joined == pos {
			witness = id
			return true
		}
		return false
	})
	sendCommand(t, d.pw, "kill @e[type=minecraft:item,tag="+marker+"]")
	awaitBundleUsePacket(t, d, "tracking item retirement", func(p usePkt) bool {
		if p.id != server.IDPlayRemoveEntity {
			return false
		}
		r := protocol.NewPacketReader(p.data)
		n, err := r.VarInt()
		if err != nil || n < 0 || int(n) > r.Remaining() {
			t.Fatalf("malformed Remove Entities: %x", p.data)
		}
		found := false
		for range n {
			id, err := r.VarInt()
			if err != nil {
				t.Fatalf("malformed Remove Entities ID: %x", p.data)
			}
			found = found || id == witness
		}
		if r.Remaining() != 0 {
			t.Fatalf("trailing Remove Entities bytes: %x", p.data)
		}
		return found
	})
	t.Logf("%s owner column=(%d,0) paired and retired tracking item %d", d.name, x>>4, witness)
}

func awaitBundleUsePacket(t *testing.T, d *clickDriver, label string, match func(usePkt) bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		batch := d.sink.take()
		d.foldPkts(batch)
		for _, p := range batch {
			if match(p) {
				return
			}
		}
		d.sink.mu.Lock()
		err := d.sink.err
		d.sink.mu.Unlock()
		if err != nil {
			t.Fatalf("%s waiting for %s: %v", d.name, label, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s missing %s receipt", d.name, label)
}

func bundleUseItemSpawn(t *testing.T, p usePkt) (int32, [3]float64, bool) {
	t.Helper()
	if p.id != server.IDPlaySpawnEntity {
		return 0, [3]float64{}, false
	}
	r := protocol.NewPacketReader(p.data)
	id, a := r.VarInt()
	_, b := r.UUID()
	typ, c := r.VarInt()
	if a != nil || b != nil || c != nil {
		t.Fatalf("malformed Add Entity: %x", p.data)
	}
	if name, ok := server.EntityTypeName(typ); !ok || name != "item" {
		return 0, [3]float64{}, false
	}
	x, a := r.Double()
	y, b := r.Double()
	z, c := r.Double()
	if a != nil || b != nil || c != nil || id <= 0 {
		t.Fatalf("malformed item Add Entity: %x", p.data)
	}
	return id, [3]float64{x, y, z}, true
}
