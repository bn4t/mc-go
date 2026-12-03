package blackbox

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestGiveVisualStackCountParity(t *testing.T) {
	const name = "GiveVisualCount"
	targets := requireBlackboxFiles(t, map[string]string{
		"gamemode": "survival", "view-distance": "2", "simulation-distance": "2",
	}, map[string]string{"ops.json": opsJSONFor(name)}, func(s *server.Server) {
		s.GameMode = server.GameModeSurvival
		s.ViewDistance = 2
		s.SimulationDistance = 2
	})
	defer targets.cleanup()

	cases := []struct {
		item  string
		count int32
	}{{"diamond", 5}, {"stone", 130}}
	official := map[string][]int32{}
	for _, target := range []struct{ name, addr string }{{"official", targets.vanilla}, {"Go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			c := compactSaveOpen(t, ctx, target.addr, 776, name)
			var inventory [46]server.ItemStack
			for _, p := range c.InitialPackets() {
				readGiveInventory(t, p, &inventory)
			}
			for _, tc := range cases {
				counts := observeGiveVisualStacks(t, ctx, c, &inventory, tc.item, tc.count)
				if target.name == "official" {
					official[tc.item] = counts
				} else if want, ok := official[tc.item]; ok && !slices.Equal(counts, want) {
					t.Errorf("fully granted %s x%d displayed item stacks %v, official %v", tc.item, tc.count, counts, want)
				}
			}
		})
	}
}

func observeGiveVisualStacks(t *testing.T, ctx context.Context, c *conformance.PlayClient, inventory *[46]server.ItemStack, item string, grant int32) []int32 {
	t.Helper()
	itemID, _ := world.ItemID(item)
	itemType, _ := server.EntityTypeID("item")
	total := func() int32 {
		var n int32
		for _, slot := range inventory[9:45] {
			if slot.ID == itemID {
				n += slot.Count
			}
		}
		return n
	}
	if held := total(); held != 0 {
		t.Fatalf("visual Give fixture already has %s x%d", item, held)
	}

	spawned := map[int32]bool{}
	paired := map[int32]bool{}
	taken := map[int32]bool{}
	var counts []int32
	var gave bool
	observe := func(p conformance.Packet) {
		readGiveInventory(t, p, inventory)
		r := protocol.NewPacketReader(p.Data)
		switch p.ID {
		case server.IDPlaySystemChatCB:
			component, err := compactSaveComponent(p)
			if err != nil {
				t.Fatal(err)
			}
			gave = gave || component["translate"] == "commands.give.success.single"
		case server.IDPlaySpawnEntity:
			id, idErr := r.VarInt()
			_, uuidErr := r.UUID()
			kind, kindErr := r.VarInt()
			if idErr != nil || uuidErr != nil || kindErr != nil {
				t.Fatalf("malformed Add Entity %x", p.Data)
			}
			if kind == itemType {
				spawned[id] = true
			}
		case server.IDPlayEntityMetadata:
			id, err := r.VarInt()
			if err != nil {
				t.Fatal(err)
			}
			if !spawned[id] || paired[id] {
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
			if stack.ID == itemID {
				end, err := r.Byte()
				if err != nil || end != 0xff || r.Remaining() != 0 {
					t.Fatalf("malformed Give item metadata %x", p.Data)
				}
				paired[id] = true
				counts = append(counts, stack.Count)
				t.Logf("%s grant x%d displayed entity %d stack x%d metadata %x", item, grant, id, stack.Count, p.Data)
			}
		case server.IDPlayTakeItem:
			id, err := r.VarInt()
			if err != nil {
				t.Fatal(err)
			}
			taken[id] = true
		}
	}
	if err := c.Command(fmt.Sprintf("give @s minecraft:%s %d", item, grant)); err != nil {
		t.Fatal(err)
	}
	fenceCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := compactSaveFence(fenceCtx, c, "give-visual-"+item, observe); err != nil {
		t.Fatal(err)
	}
	if actual := total(); !gave || actual != grant {
		t.Fatalf("Give %s x%d success=%t and typed storage count=%d", item, grant, gave, actual)
	}
	if len(counts) == 0 {
		t.Fatalf("Give %s x%d produced no paired visual item", item, grant)
	}
	for id := range paired {
		if taken[id] {
			t.Fatalf("displayed entity %d was collected during the Give", id)
		}
	}
	t.Logf("fully granted %s x%d with displayed stack counts %v", item, grant, counts)
	return counts
}
