//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestColdSelectedSlotNativeSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	const actor = "ColdHeldSlot"
	props := map[string]string{"gamemode": "adventure", "view-distance": "2", "simulation-distance": "2"}
	startOfficial := func(dir string) (*conformance.PlayClient, func()) {
		t.Helper()
		port, ok := freePort()
		if !ok {
			t.Fatal("loopback port unavailable")
		}
		addr, say, wait := vanillaConsole(t, jar, port, props, map[string]string{"ops.json": opsJSONFor(actor)}, dir)
		c := compactSaveOpen(t, ctx, addr, 776, actor)
		return c, func() {
			_ = c.Close()
			say("stop")
			if code := wait(); code != 0 {
				t.Fatalf("Java in %s exited %d:\n%s", dir, code, vanillaLogTailText(dir))
			}
		}
	}

	sourceDir := t.TempDir()
	seed, stopSeed := startOfficial(sourceDir)
	d := movingBorderDriver{t: t, ctx: ctx, client: seed}
	movingBorderReply(t, d.command("item replace entity @s hotbar.0 with minecraft:emerald 2"), "commands.item.entity.set.success.single")
	movingBorderReply(t, d.command("item replace entity @s hotbar.4 with minecraft:diamond 3"), "commands.item.entity.set.success.single")
	var held protocol.Buffer
	held.Short(4)
	if err := seed.SendPacket(server.IDPlayHeldChangeSB, held.Bytes()); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"SelectedItemSlot", "SelectedItem", "Inventory"} {
		for _, p := range d.command("data get entity @s " + field) {
			if key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data)); ok {
				t.Logf("java-seed %s command receipt %s %v", field, key, args)
			}
		}
	}
	deadline := time.Now().Add(8 * time.Second)
	for {
		matched, err := coldSelectedSlotLiveReceipt(ctx, seed, "java-synchronize-selection", 3, nil)
		if err != nil || time.Now().After(deadline) {
			t.Fatalf("official starting selection never reached slot 4 and both sentinel stacks: %v", err)
		}
		if matched {
			break
		}
	}
	movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
	checkColdSelectedSlotLive(t, ctx, seed, "java-seed", 3, nil)
	movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
	stopSeed()
	seedWorld := filepath.Join(sourceDir, "world")
	checkColdSelectedSlotFile(t, seedWorld, actor, "java-seed", 3)

	javaDir := t.TempDir()
	copyVerifiedNormalColdWorld(t, seedWorld, filepath.Join(javaDir, "world"), "Java seed to Java cold reference")
	javaCold, stopJava := startOfficial(javaDir)
	checkColdSelectedSlotJoin(t, ctx, javaCold, "java-cold-reference", 3)
	stopJava()

	goWorld := filepath.Join(t.TempDir(), "world")
	copyVerifiedNormalColdWorld(t, seedWorld, goWorld, "Java seed to Go cold join")
	runtime, addr, stopGo := nativeSavePublicServer(t, goWorld)
	c := compactSaveOpen(t, ctx, addr, 776, actor)
	checkColdSelectedSlotJoin(t, ctx, c, "go-cold", 3)
	d = movingBorderDriver{t: t, ctx: ctx, client: c}
	movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
	movingBorderReply(t, d.command("item replace entity @s hotbar.4 with minecraft:diamond 5"), "commands.item.entity.set.success.single")
	checkColdSelectedSlotLive(t, ctx, c, "go-marker", 5, nil)
	if err := runtime.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	checkColdSelectedSlotFile(t, goWorld, actor, "go-flush", 5)
	returnDir := t.TempDir()
	copyVerifiedNormalColdWorld(t, goWorld, filepath.Join(returnDir, "world"), "completed Go save to Java readback")
	_ = c.Close()
	stopGo()

	returned, stopReturned := startOfficial(returnDir)
	checkColdSelectedSlotJoin(t, ctx, returned, "java-go-readback", 5)
	stopReturned()
	checkColdSelectedSlotFile(t, filepath.Join(returnDir, "world"), actor, "java-return-save", 5)
}

func checkColdSelectedSlotJoin(t *testing.T, ctx context.Context, c *conformance.PlayClient, phase string, diamonds int32) {
	t.Helper()
	var slots []int32
	var bodies [][]byte
	observe := func(p conformance.Packet) {
		if p.ID != server.IDPlaySetHeldItemCB {
			return
		}
		r := protocol.NewPacketReader(p.Data)
		slot, err := r.VarInt()
		if err != nil || r.Remaining() != 0 || slot < 0 || slot > 8 {
			t.Fatalf("%s malformed Set Held Slot %x: %v", phase, p.Data, err)
		}
		slots = append(slots, slot)
		bodies = append(bodies, p.Data)
	}
	for _, p := range c.InitialPackets() {
		observe(p)
	}
	checkColdSelectedSlotLive(t, ctx, c, phase, diamonds, observe)
	t.Logf("%s Set Held Slot values=%v bodies=%x", phase, slots, bodies)
	if !slices.Equal(slots, []int32{4}) {
		t.Errorf("%s Set Held Slot = %v, want [4]", phase, slots)
	}
}

func checkColdSelectedSlotLive(t *testing.T, ctx context.Context, c *conformance.PlayClient, phase string, diamonds int32, observe func(conformance.Packet)) {
	t.Helper()
	matched, err := coldSelectedSlotLiveReceipt(ctx, c, phase, diamonds, observe)
	if err != nil || !matched {
		t.Fatalf("%s live slot 4, slot-0 emerald count 2 and slot-4 diamond count %d: matched=%t err=%v", phase, diamonds, matched, err)
	}
	t.Logf("%s live SelectedItemSlot=4 Slot[0]=emerald×2 Slot[4]=diamond×%d", phase, diamonds)
}

func coldSelectedSlotLiveReceipt(ctx context.Context, c *conformance.PlayClient, phase string, diamonds int32, observe func(conformance.Packet)) (bool, error) {
	token := "held-live-" + phase
	command := fmt.Sprintf(`execute if data entity @s {SelectedItemSlot:4,SelectedItem:{id:"minecraft:diamond",count:%d},Inventory:[{Slot:0b,id:"minecraft:emerald",count:2},{Slot:4b,id:"minecraft:diamond",count:%d}]} run tellraw @s %q`, diamonds, diamonds, token)
	if err := c.Command(command); err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var matched bool
	err := compactSaveFence(ctx, c, "held-fence-"+phase, func(p conformance.Packet) {
		matched = matched || compactSaveLiteralToken(p, token)
		if observe != nil {
			observe(p)
		}
	})
	return matched, err
}

func checkColdSelectedSlotFile(t *testing.T, root, name, phase string, diamonds int32) {
	t.Helper()
	uuid := server.DashUUID(server.OfflineUUID(name))
	path := filepath.Join(root, "players", "data", uuid+".dat")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	value, err := readGzipNBTBlackbox(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	file, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("%s player root type %T", phase, value)
	}
	if file["SelectedItemSlot"] != int32(4) {
		t.Fatalf("%s native SelectedItemSlot=%#v (%T), want TAG_Int 4", phase, file["SelectedItemSlot"], file["SelectedItemSlot"])
	}
	inventory, ok := file["Inventory"].(nbt.List)
	if !ok || inventory.Elem != nbt.TagCompound || len(inventory.Items) != 2 {
		t.Fatalf("%s native Inventory=%#v, want two compound items", phase, file["Inventory"])
	}
	type stack struct {
		id    string
		count int32
	}
	want := map[int8]stack{0: {"minecraft:emerald", 2}, 4: {"minecraft:diamond", diamonds}}
	for _, item := range inventory.Items {
		row, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("%s native item type %T", phase, item)
		}
		slot, slotOK := row["Slot"].(int8)
		value, found := want[slot]
		if !slotOK || !found || row["id"] != value.id || row["count"] != value.count {
			t.Fatalf("%s unexpected typed inventory item %#v", phase, row)
		}
		delete(want, slot)
	}
	if dir := os.Getenv("MCGO_COLD_HELD_SAVE_RECEIPTS"); dir != "" {
		if err := os.WriteFile(filepath.Join(dir, phase+".dat"), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("%s native %s SelectedItemSlot=(TAG_Int)4 Inventory=(TAG_List TAG_Compound) Slot[(TAG_Byte)0]=emerald×2 Slot[(TAG_Byte)4]=diamond×%d bytes=%d SHA-256=%x",
		phase, uuid, diamonds, len(raw), sha256.Sum256(raw))
}
