package blackbox

// TestInventoryAdvancementParity gives the player items and diffs the
// advancement flush: story/mine_diamond's "diamond" criterion and the
// root's "crafting_table" are inventory_changed triggers on the game
// tree (the recipe tree already had this trigger wired). Giving both
// items at once exercises the OR-list and the def fan-out vanilla
// emits when story/root completes.

import (
	"context"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestInventoryAdvancementParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("InvAdv"),
	}, func(s *server.Server) {
		s.GameMode = server.GameModeCreative
	})
	defer targets.cleanup()

	run := func(addr string) *advFlush {
		f := &advFlush{defs: map[string][]byte{}, prog: map[string]map[string]bool{}, removed: map[string]bool{}}
		peer := openChatTestPeer(t, addr, "InvAdv")
		var gives int
		fold := func(p conformance.Packet) {
			switch p.ID {
			case server.IDPlayUpdateAdvance:
				decodeUpdateAdv(t, p.Data, f)
			case server.IDPlaySystemChatCB:
				key := chatKey(p.Data)
				f.chats = append(f.chats, key)
				if key == "commands.give.success.single" {
					gives++
				}
			}
		}
		for _, p := range peer.InitialPackets() {
			fold(p)
		}
		for _, cmd := range []string{
			"gamemode survival @s",
			"give @s minecraft:diamond",
			"give @s minecraft:crafting_table",
		} {
			if err := peer.Command(cmd); err != nil {
				t.Fatal(err)
			}
		}
		ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
		defer cancel()
		for gives < 2 ||
			!f.prog["minecraft:story/mine_diamond"]["diamond"] ||
			!f.prog["minecraft:story/root"]["crafting_table"] {
			p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
				return p.ID == server.IDPlayUpdateAdvance || p.ID == server.IDPlaySystemChatCB
			})
			if err != nil {
				t.Fatalf("%s: missing inventory advancement or give receipt: %v", addr, err)
			}
			fold(p)
		}
		for _, p := range capturePlayCommand(t, peer, "list", server.IDPlayUpdateAdvance) {
			fold(p)
		}
		return f
	}

	want := run(targets.vanilla)
	got := run(targets.mcgo)
	if !want.prog["minecraft:story/mine_diamond"]["diamond"] {
		t.Fatalf("vanilla: mine_diamond/diamond not obtained: %v", want.prog["minecraft:story/mine_diamond"])
	}
	if !want.prog["minecraft:story/root"]["crafting_table"] {
		t.Fatalf("vanilla: story/root crafting_table not obtained: %v", want.prog["minecraft:story/root"])
	}
	if diffs := diffAdvFlush(want, got); len(diffs) > 0 {
		t.Fatalf("inventory_changed parity: %d diffs\n%s", len(diffs), joinLines(diffs))
	}
}
