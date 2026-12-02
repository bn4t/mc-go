package blackbox

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestCustomBeaconPaymentParity(t *testing.T) {
	const ironPlayer, stonePlayer = "BcnTagIron", "BcnTagStone"
	const pack = "datapacks/payment_probe/"
	resources := map[string]string{
		pack + "pack.mcmeta": `{"pack":{"description":"custom beacon payment fixture","min_format":107,"max_format":107}}`,
		pack + "data/minecraft/tags/item/beacon_payment_items.json": `{"replace":true,"values":["minecraft:stone"]}`,
	}
	worldDir := t.TempDir()
	vanillaFiles := map[string]string{"ops.json": opsJSONFor(ironPlayer, stonePlayer)}
	for name, body := range resources {
		path := filepath.Join(worldDir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
		vanillaFiles[filepath.Join("world", name)] = body
	}
	servers := requireBlackboxFiles(t, nil, vanillaFiles, func(s *server.Server) {
		s.WorldDir, s.LevelType, s.GameMode = worldDir, server.LevelTypeFlat, server.GameModeCreative
		s.SetOpLevel(ironPlayer, 4)
		s.SetOpLevel(stonePlayer, 4)
	})
	defer servers.cleanup()
	stoneID := world.ItemIDs["stone"]
	for _, target := range []struct{ name, addr string }{{"vanilla", servers.vanilla}, {"mc-go", servers.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			_, tags := readSelectedRegistryStream(t, target.addr, []packStrings{{"minecraft", "core", "26.2"}})
			if members := tags["minecraft:item"]["minecraft:beacon_payment_items"]; !slices.Equal(members, []int32{stoneID}) {
				t.Errorf("beacon payment members = %v, want [%d]", members, stoneID)
			} else {
				t.Logf("beacon payment members = %v", members)
			}
			t.Run("iron-rejection", func(t *testing.T) {
				runBeaconPaymentTagCase(t, target.addr, ironPlayer, false)
			})
			t.Run("stone-payment", func(t *testing.T) {
				runBeaconPaymentTagCase(t, target.addr, stonePlayer, true)
			})
		})
	}
}

func runBeaconPaymentTagCase(t *testing.T, addr, player string, pay bool) {
	t.Helper()
	stoneID := world.ItemIDs["stone"]

	d := newBeaconDriver(t, addr, player)
	wait := func(stage string, predicate func() bool) {
		t.Helper()
		deadline := time.Now().Add(12 * time.Second)
		for time.Now().Before(deadline) {
			d.fold()
			if predicate() {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("%s: window=%d payment=%s inventory.0=%s inventory.1=%s cursor=%s props=%v",
			stage, d.win, d.snap.menu[0], d.snap.menu[1], d.snap.menu[2], d.snap.carried, d.props)
	}
	iron := stackKey(server.ItemStack{ID: world.ItemIDs["iron_ingot"], Count: 3})
	stone := stackKey(server.ItemStack{ID: stoneID, Count: 2})
	stoneOne := stackKey(server.ItemStack{ID: stoneID, Count: 1})
	d.close()
	sendCommand(t, d.pw, "item replace entity @s inventory.1 with minecraft:stone 2")
	d.reopen(8, -60, 0, 12, "initial payment stacks")
	if v := judgeUse(d.opened); !v.open || v.menu != 9 {
		t.Fatalf("expected reopened beacon menu, got %+v", v)
	}
	wait("tier four and selected input stacks", func() bool {
		return d.win != 0 && d.props[0] == 4 && d.snap.menu[0] == "-" &&
			d.snap.menu[1] == iron && d.snap.menu[2] == stone
	})

	assertClick := func(stage string, slot int16, payment, ironSlot, stoneSlot, cursor string) {
		t.Helper()
		snapshot := clickBeaconPaymentSnapshot(t, d, slot)
		t.Logf("%s: payment=%s inventory.0=%s inventory.1=%s cursor=%s", stage,
			snapshot.menu[0], snapshot.menu[1], snapshot.menu[2], snapshot.carried)
		if snapshot.menu[0] != payment || snapshot.menu[1] != ironSlot ||
			snapshot.menu[2] != stoneSlot || snapshot.carried != cursor {
			t.Fatalf("%s: want payment=%s inventory.0=%s inventory.1=%s cursor=%s",
				stage, payment, ironSlot, stoneSlot, cursor)
		}
	}
	if !pay {
		assertClick("pick up iron", 1, "-", "-", stone, iron)
		assertClick("iron rejected", 0, "-", "-", stone, iron)
		return
	}
	assertClick("pick up stone", 2, "-", iron, "-", stone)
	assertClick("stone accepted with one-item payment limit", 0, stoneOne, iron, "-", stoneOne)
	if d.props[1] != 0 || d.props[2] != 0 {
		t.Fatalf("effects already selected: %v", d.props)
	}
	speed, ok := server.MobEffectID("speed")
	if !ok {
		t.Fatal("missing speed effect ID")
	}
	sendSetBeacon(t, d.pw, speed, speed)
	wait("stone consumed and speed effects committed", func() bool {
		return d.snap.menu[0] == "-" && d.props[1] == int16(speed+1) && d.props[2] == int16(speed+1)
	})
	if d.snap.carried != stoneOne || d.snap.menu[1] != iron {
		t.Fatalf("commit changed the unpaid inventory: cursor=%s iron=%s", d.snap.carried, d.snap.menu[1])
	}
	t.Logf("Set Beacon: payment=%s cursor=%s effect properties=%d,%d", d.snap.menu[0], d.snap.carried, d.props[1], d.props[2])
}

// Send the actual action with the current state, then request a full
// resynchronization by quick-moving an empty slot with a stale state.
// This observes an authoritative post-action snapshot even for a rejection.
func clickBeaconPaymentSnapshot(t *testing.T, d *clickDriver, slot int16) clickSnap {
	t.Helper()
	sendClick := func(state int32, target int16, mode int32) {
		var body protocol.Buffer
		body.VarInt(d.win)
		body.VarInt(state)
		body.Short(target)
		body.Byte(0)
		body.VarInt(mode)
		body.VarInt(0)
		body.VarInt(0)
		if err := d.pw.WritePacket(server.IDPlayClickContainerSB, body.Bytes()); err != nil {
			t.Fatal(err)
		}
	}
	const receiptSlot = 36 // hotbar.8, empty throughout the fixture
	if d.snap.menu[receiptSlot] != "-" {
		t.Fatalf("snapshot request requires empty hotbar.8, got %s", d.snap.menu[receiptSlot])
	}
	sendClick(d.state, slot, 0)
	sendClick(d.state+999, receiptSlot, 1)
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		packets := d.sink.take()
		d.foldPkts(packets)
		for _, p := range packets {
			if p.id != server.IDPlayContainerContent {
				continue
			}
			r := protocol.NewPacketReader(p.data)
			window, err := r.VarInt()
			if err != nil || window != d.win {
				continue
			}
			if _, err := r.VarInt(); err != nil {
				t.Fatal(err)
			}
			n, err := r.VarInt()
			if err != nil || n != 37 {
				t.Fatalf("beacon snapshot slots=%d: %v", n, err)
			}
			snapshot := clickSnap{menu: make(map[int32]string, n)}
			for i := range n {
				item, err := readSlotBB(r)
				if err != nil {
					t.Fatalf("beacon snapshot slot %d: %v", i, err)
				}
				snapshot.menu[i] = stackKey(item)
			}
			cursor, err := readSlotBB(r)
			if err != nil || r.Remaining() != 0 {
				t.Fatalf("beacon snapshot cursor: %v, trailing bytes=%d", err, r.Remaining())
			}
			snapshot.carried = stackKey(cursor)
			if snapshot.menu[receiptSlot] != "-" {
				t.Fatalf("snapshot request changed hotbar.8 to %s", snapshot.menu[receiptSlot])
			}
			return snapshot
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("slot %d: no authoritative beacon menu snapshot", slot)
	return clickSnap{}
}
