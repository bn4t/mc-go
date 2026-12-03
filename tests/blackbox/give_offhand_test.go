package blackbox

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

type giveOffhandCase struct {
	name       string
	offhand    string
	nearlyFull bool
}

type giveOffhandSlot struct {
	id, count int32
}

type giveOffhandReceipt struct {
	offhand, lastMainSlot giveOffhandSlot
	remainder             int32
}

func TestGiveOffhandPlacementParity(t *testing.T) {
	cases := []giveOffhandCase{
		{name: "GiveOffEmpty", offhand: "minecraft:air"},
		{name: "GiveOffNear", offhand: "minecraft:air", nearlyFull: true},
		{name: "GiveOffMerge", offhand: "minecraft:diamond 62"},
	}
	names := make([]string, 0, len(cases))
	for _, tc := range cases {
		names = append(names, tc.name)
	}
	targets := requireBlackboxFiles(t, map[string]string{
		"gamemode": "survival", "view-distance": "2", "simulation-distance": "2",
	}, map[string]string{"ops.json": opsJSONFor(names...)}, func(s *server.Server) {
		s.GameMode = server.GameModeSurvival
		s.ViewDistance = 2
		s.SimulationDistance = 2
	})
	defer targets.cleanup()

	official := map[string]giveOffhandReceipt{}
	for _, target := range []struct{ name, addr string }{{"official", targets.vanilla}, {"Go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
					defer cancel()
					c := compactSaveOpen(t, ctx, target.addr, 776, tc.name)
					got := runGiveOffhandCase(t, c, tc)
					if target.name == "official" {
						official[tc.name] = got
					} else if want, ok := official[tc.name]; ok && got != want {
						t.Errorf("Give receipt %+v, official %+v", got, want)
					}
				})
			}
		})
	}
}

func runGiveOffhandCase(t *testing.T, c *conformance.PlayClient, tc giveOffhandCase) giveOffhandReceipt {
	t.Helper()
	const lastMainSlot = 35 // inventory.26 in the player container
	stone, _ := world.ItemID("stone")
	dirt, _ := world.ItemID("dirt")
	diamond, _ := world.ItemID("diamond")
	itemType, _ := server.EntityTypeID("item")

	command := func(text string) {
		t.Helper()
		if err := c.Command(text); err != nil {
			t.Fatal(err)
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
	var inventory [46]server.ItemStack
	taken := map[int32]bool{}
	observe := func(p conformance.Packet) {
		readGiveInventory(t, p, &inventory)
		if p.ID == server.IDPlayTakeItem {
			id, err := protocol.NewPacketReader(p.Data).VarInt()
			if err != nil {
				t.Fatal(err)
			}
			taken[id] = true
		}
	}
	storageMatches := func(last giveOffhandSlot) bool {
		for slot := 9; slot < 45; slot++ {
			want := giveOffhandSlot{stone, 64}
			if slot == lastMainSlot {
				want = last
			}
			item := inventory[slot]
			if (giveOffhandSlot{item.ID, item.Count}) != want {
				return false
			}
		}
		return true
	}

	// Occupy the offhand during setup and release it only after proving
	// that the 2,304 Stone filled the 36 storage slots.
	command("item replace entity @s weapon.offhand with minecraft:dirt")
	mixedWait(t, c, func(p conformance.Packet) bool {
		observe(p)
		return inventory[45].ID == dirt && inventory[45].Count == 1
	})
	command("give @s minecraft:stone 2304")
	var filled bool
	mixedWait(t, c, func(p conformance.Packet) bool {
		observe(p)
		filled = filled || chat(p)["translate"] == "commands.give.success.single"
		return filled && storageMatches(giveOffhandSlot{stone, 64})
	})
	lastBefore := giveOffhandSlot{stone, 64}
	if tc.nearlyFull {
		command("item replace entity @s inventory.26 with minecraft:air")
		lastBefore = giveOffhandSlot{}
	}
	command("item replace entity @s weapon.offhand with " + tc.offhand)
	var offhandBefore giveOffhandSlot
	if tc.offhand != "minecraft:air" {
		offhandBefore = giveOffhandSlot{diamond, 62}
	}
	mixedWait(t, c, func(p conformance.Packet) bool {
		observe(p)
		return storageMatches(lastBefore) && (giveOffhandSlot{inventory[45].ID, inventory[45].Count}) == offhandBefore
	})
	t.Logf("before Give last main slot %+v and offhand %+v, with Stone x64 in the other storage slots", lastBefore, offhandBefore)

	command("give @s minecraft:diamond 5")
	spawned := map[int32][16]byte{}
	var entity, count int32
	var gave bool
	mixedWait(t, c, func(p conformance.Packet) bool {
		observe(p)
		r := protocol.NewPacketReader(p.Data)
		switch p.ID {
		case server.IDPlaySystemChatCB:
			if chat(p)["translate"] == "commands.give.success.single" {
				gave = true
				t.Logf("Give success %x", p.Data)
			}
		case server.IDPlaySpawnEntity:
			id, idErr := r.VarInt()
			uuid, uuidErr := r.UUID()
			kind, kindErr := r.VarInt()
			if idErr != nil || uuidErr != nil || kindErr != nil {
				t.Fatalf("malformed Add Entity %x", p.Data)
			}
			if kind == itemType {
				spawned[id] = uuid
			}
		case server.IDPlayEntityMetadata:
			id, err := r.VarInt()
			if err != nil {
				t.Fatal(err)
			}
			if _, paired := spawned[id]; !paired {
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
			if stack.ID == diamond {
				end, err := r.Byte()
				if err != nil || end != 0xff || r.Remaining() != 0 {
					t.Fatalf("malformed diamond item metadata %x", p.Data)
				}
				entity, count = id, stack.Count
				t.Logf("Diamond x%d item entity %d UUID %s metadata %x", count, id, server.DashUUID(spawned[id]), p.Data)
			}
		}
		return gave && entity != 0
	})

	// An inventory insertion can still show a visual item. The owner
	// query targets the paired UUID so only a live owned stack counts as
	// a remainder.
	selector := "@e[type=minecraft:item,nbt={UUID:" + giveUUIDArray(spawned[entity]) + "},limit=1]"
	command("data get entity " + selector + " Owner")
	var remainder int32
	mixedWait(t, c, func(p conformance.Packet) bool {
		observe(p)
		m := chat(p)
		if m["translate"] == "commands.data.entity.query" {
			args, _ := m["with"].(nbt.List)
			if len(args.Items) != 2 {
				t.Fatalf("item owner reply %#v", m)
			}
			owner := strings.Join(strings.Fields(mobKBComponentTextBB(args.Items[1])), "")
			if want := giveUUIDArray(server.OfflineUUID(c.Username())); owner != want {
				t.Fatalf("item owner %q, want recipient %q", owner, want)
			}
			remainder = count
			t.Logf("item entity %d owner %s", entity, owner)
			return true
		}
		for _, key := range []string{"argument.entity.notfound.entity", "arguments.nbtpath.nothing_found"} {
			if compactSaveContains(m, key) {
				t.Logf("item entity %d owner query returned %s", entity, key)
				return true
			}
		}
		return false
	})
	slot := func(index int) giveOffhandSlot {
		stack := inventory[index]
		return giveOffhandSlot{stack.ID, stack.Count}
	}
	t.Logf("visible offhand through the owner reply %+v", slot(45))
	// Partial insertion can merge the offhand without sending a slot
	// update with the Give reply. Read the authoritative count as well.
	command("data get entity @s equipment.offhand.count")
	var offhand giveOffhandSlot
	mixedWait(t, c, func(p conformance.Packet) bool {
		observe(p)
		m := chat(p)
		if m["translate"] == "commands.data.entity.query" {
			args, _ := m["with"].(nbt.List)
			if len(args.Items) != 2 {
				t.Fatalf("offhand count reply %#v", m)
			}
			count, err := strconv.ParseInt(mobKBComponentTextBB(args.Items[1]), 10, 32)
			if err != nil || count < 1 || count > 64 {
				t.Fatalf("invalid authoritative offhand count %d: %v", count, err)
			}
			offhand = giveOffhandSlot{diamond, int32(count)}
			return true
		}
		return compactSaveContains(m, "arguments.nbtpath.nothing_found")
	})
	if offhandBefore.count == 0 && slot(45) != offhand {
		t.Errorf("offhand slot after Give %+v, authoritative %+v", slot(45), offhand)
	}
	if taken[entity] {
		t.Fatalf("item entity %d was picked up during Give receipt", entity)
	}
	got := giveOffhandReceipt{offhand, slot(lastMainSlot), remainder}
	if !storageMatches(got.lastMainSlot) {
		t.Fatal("Give changed a storage slot outside the tested final main slot")
	}
	t.Logf("after Give %+v", got)
	return got
}
