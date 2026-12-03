package blackbox

import (
	"context"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// TestGiveOverflowDropsParity fills all storage slots, then ties the remainder
// of the next Give to its item entity and first statistics response.
func TestGiveOverflowDropsParity(t *testing.T) {
	const name = "GiveOverflow"
	targets := requireBlackboxFiles(t, map[string]string{
		"gamemode": "survival", "view-distance": "2", "simulation-distance": "2",
	}, map[string]string{"ops.json": opsJSONFor(name)}, func(s *server.Server) {
		s.GameMode = server.GameModeSurvival
		s.ViewDistance = 2
		s.SimulationDistance = 2
	})
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"official", targets.vanilla}, {"Go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
			defer cancel()
			c := compactSaveOpen(t, ctx, target.addr, 776, name)
			runGiveOverflowStats(t, c)
		})
	}
}

func runGiveOverflowStats(t *testing.T, c *conformance.PlayClient) {
	t.Helper()
	stone, _ := world.ItemID("stone")
	dirt, _ := world.ItemID("dirt")
	diamond, _ := world.ItemID("diamond")
	itemType, _ := server.EntityTypeID("item")
	drop, _ := server.CustomStatID("drop")

	command := func(text string) {
		t.Helper()
		if err := c.Command(text); err != nil {
			t.Fatal(err)
		}
	}
	var inventory [46]server.ItemStack
	taken := map[int32]bool{}
	observe := func(p conformance.Packet) {
		readGiveInventory(t, p, &inventory)
		if p.ID == server.IDPlayTakeItem {
			r := protocol.NewPacketReader(p.Data)
			item, itemErr := r.VarInt()
			collector, collectorErr := r.VarInt()
			count, countErr := r.VarInt()
			if itemErr != nil || collectorErr != nil || countErr != nil || r.Remaining() != 0 {
				t.Fatalf("malformed Take Item Entity %x", p.Data)
			}
			taken[item] = true
			t.Logf("Take Item Entity item=%d collector=%d count=%d raw=%x", item, collector, count, p.Data)
		}
	}
	chat := func(p conformance.Packet) map[string]any {
		t.Helper()
		m, err := compactSaveComponent(p)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	full := func() bool {
		for _, stack := range inventory[9:45] {
			if stack.ID != stone || stack.Count != 64 {
				return false
			}
		}
		return inventory[45].ID == dirt && inventory[45].Count == 1
	}

	// Occupy the offhand independently of the 36 storage slots.
	command("item replace entity @s weapon.offhand with minecraft:dirt")
	mixedWait(t, c, func(p conformance.Packet) bool {
		observe(p)
		return inventory[45].ID == dirt && inventory[45].Count == 1
	})
	command("give @s minecraft:stone 2304")
	filled := false
	mixedWait(t, c, func(p conformance.Packet) bool {
		observe(p)
		filled = filled || chat(p)["translate"] == "commands.give.success.single"
		return filled && full()
	})
	t.Logf("player entity %d: 36 storage slots each have stone x64 and offhand has dirt x1", c.EntityID)
	giveAwardStats(t, c, "after filling inventory", observe)

	command("give @s minecraft:diamond 5")
	type spawn struct {
		uuid [16]byte
		raw  []byte
	}
	items := map[int32]spawn{}
	var remainder int32
	gave := false
	mixedWait(t, c, func(p conformance.Packet) bool {
		observe(p)
		r := protocol.NewPacketReader(p.Data)
		switch p.ID {
		case server.IDPlaySystemChatCB:
			if chat(p)["translate"] == "commands.give.success.single" {
				gave = true
				t.Logf("overflow Give receipt %x", p.Data)
			}
		case server.IDPlaySpawnEntity:
			id, idErr := r.VarInt()
			uuid, uuidErr := r.UUID()
			kind, kindErr := r.VarInt()
			if idErr != nil || uuidErr != nil || kindErr != nil {
				t.Fatalf("malformed Add Entity %x", p.Data)
			}
			if kind == itemType {
				items[id] = spawn{uuid, p.Data}
			}
		case server.IDPlayEntityMetadata:
			id, err := r.VarInt()
			if err != nil {
				t.Fatal(err)
			}
			item, paired := items[id]
			if !paired {
				break
			}
			index, indexErr := r.Byte()
			kind, kindErr := r.VarInt()
			if indexErr != nil || kindErr != nil || index != 8 || kind != 7 {
				break
			}
			stack, err := readSlotBB(r)
			if err != nil {
				t.Fatal(err)
			}
			if stack.ID == diamond && stack.Count == 5 {
				end, err := r.Byte()
				if err != nil || end != 0xff || r.Remaining() != 0 {
					t.Fatalf("malformed diamond item metadata %x", p.Data)
				}
				remainder = id
				t.Logf("overflow item entity %d UUID %s, Add Entity %x, diamond x5 metadata %x", id, server.DashUUID(item.uuid), item.raw, p.Data)
			}
		}
		return gave && remainder != 0
	})

	// Query the specific entity after its spawn. A live remainder with
	// the recipient as owner separates it from the earlier visual tosses.
	selector := "@e[type=minecraft:item,nbt={UUID:" + giveUUIDArray(items[remainder].uuid) + "},limit=1]"
	command("data get entity " + selector + " Owner")
	var ownerReply map[string]any
	mixedWait(t, c, func(p conformance.Packet) bool {
		observe(p)
		ownerReply = chat(p)
		return ownerReply["translate"] == "commands.data.entity.query"
	})
	args, _ := ownerReply["with"].(nbt.List)
	if len(args.Items) != 2 {
		t.Fatalf("overflow owner reply %#v", ownerReply)
	}
	uid := strings.Join(strings.Fields(mobKBComponentTextBB(args.Items[1])), "")
	if want := giveUUIDArray(server.OfflineUUID(c.Username())); uid != want {
		t.Fatalf("overflow owner %q, want recipient %q", uid, want)
	}
	t.Logf("overflow item entity %d persisted with recipient owner %s", remainder, uid)

	for _, row := range giveAwardStats(t, c, "after overflow and before any voluntary drop", observe) {
		if (row.cat == 4 || row.cat == 5) && row.id == diamond || row.cat == 8 && row.id == drop {
			t.Errorf("overflow awarded unexpected statistic %+v", row)
		}
	}
	if taken[remainder] || !full() {
		t.Fatalf("overflow receipt lost an inventory precondition: picked up=%t full storage=%t", taken[remainder], full())
	}
}

func giveUUIDArray(uuid [16]byte) string {
	return fmt.Sprintf("[I;%d,%d,%d,%d]",
		int32(binary.BigEndian.Uint32(uuid[0:4])), int32(binary.BigEndian.Uint32(uuid[4:8])),
		int32(binary.BigEndian.Uint32(uuid[8:12])), int32(binary.BigEndian.Uint32(uuid[12:16])))
}

func giveAwardStats(t *testing.T, c *conformance.PlayClient, phase string, observe func(conformance.Packet)) []statEntry {
	t.Helper()
	mixedSend(t, c, server.IDPlayClientStatusSB, []byte{1})
	p := mixedWait(t, c, func(p conformance.Packet) bool {
		observe(p)
		return p.ID == server.LatestVersion().IDs.PlayAwardStats
	})
	r := protocol.NewPacketReader(p.Data)
	count, err := r.VarInt()
	if err != nil || count < 0 || int(count) > r.Remaining()/3 {
		t.Fatalf("invalid Award Statistics count %d: %v", count, err)
	}
	rows := make([]statEntry, 0, count)
	for i := int32(0); i < count; i++ {
		cat, catErr := r.VarInt()
		id, idErr := r.VarInt()
		val, valErr := r.VarInt()
		if catErr != nil || idErr != nil || valErr != nil {
			t.Fatalf("malformed Award Statistics row %d in %x", i, p.Data)
		}
		rows = append(rows, statEntry{cat, id, val})
	}
	if r.Remaining() != 0 {
		t.Fatalf("trailing bytes in Award Statistics %x", p.Data)
	}
	t.Logf("%s Award Statistics %x rows %+v", phase, p.Data, rows)
	return rows
}

func readGiveInventory(t *testing.T, p conformance.Packet, inventory *[46]server.ItemStack) {
	t.Helper()
	r := protocol.NewPacketReader(p.Data)
	read := func(index int32) {
		t.Helper()
		stack, err := readSlotBB(r)
		if err != nil {
			t.Fatalf("inventory slot %d: %v", index, err)
		}
		if index >= 0 && int(index) < len(inventory) {
			inventory[index] = stack
		}
	}
	switch p.ID {
	case server.IDPlaySetPlayerInventory:
		slot, err := r.VarInt()
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case slot >= 0 && slot < 9:
			slot += 36
		case slot == 40:
			slot = 45
		case slot < 9 || slot >= 36:
			return
		}
		read(slot)
	case server.IDPlayContainerSlot:
		window, windowErr := r.VarInt()
		_, stateErr := r.VarInt()
		slot, slotErr := r.Short()
		if windowErr != nil || stateErr != nil || slotErr != nil {
			t.Fatalf("malformed Container Set Slot %x", p.Data)
		}
		if window == 0 {
			read(int32(slot))
		}
	case server.IDPlayContainerContent:
		window, windowErr := r.VarInt()
		_, stateErr := r.VarInt()
		count, countErr := r.VarInt()
		if windowErr != nil || stateErr != nil || countErr != nil || count < 0 || int(count) > r.Remaining() {
			t.Fatalf("malformed Container Set Content %x", p.Data)
		}
		if window == 0 {
			for slot := int32(0); slot < count; slot++ {
				read(slot)
			}
		}
	}
}
