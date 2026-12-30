//go:build blackbox

package blackbox

import (
	"context"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// TestCraftingPackets pins the 2x2 player crafting grid: a log in the grid puts
// four planks into the result slot, and taking them clears the grid and moves
// them to the cursor.
func TestCraftingPackets(t *testing.T) {
	const name = "Crafter"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			c, pr, pw := joinPlayBlackbox(t, target.addr, name)
			defer c.Close()
			drainToQuietBlackbox(t, c, pr, 400*time.Millisecond)
			_ = c.SetDeadline(time.Now().Add(15 * time.Second))
			sendChatBlackbox(t, pw, server.IDPlayChatCommandSB, "item replace entity @s hotbar.0 with minecraft:oak_log")
			for {
				p, err := pr.ReadPacket()
				if err != nil {
					t.Fatalf("waiting for hotbar assignment: %v", err)
				}
				if p.ID == server.IDPlaySystemChatCB && chatKey(p.Data) == "commands.item.entity.set.success.single" {
					break
				}
			}
			// A stale state ID is answered with the full contents, so each
			// click takes the current one.
			click := func(slot int16) {
				t.Helper()
				var b protocol.Buffer
				state := syncClickState(t, pr, pw, 0)
				b.VarInt(0) // player inventory window
				b.VarInt(state)
				b.Short(slot)
				b.Byte(0)
				b.VarInt(0)
				b.VarInt(0)
				b.VarInt(0)
				if err := pw.WritePacket(server.IDPlayClickContainerSB, b.Bytes()); err != nil {
					t.Fatal(err)
				}
			}
			// The declared contents are empty, so the server sends each slot
			// and cursor that differs.
			type stack struct{ id, count int32 }
			await := func(slots map[int16]stack, cursor *stack) {
				t.Helper()
				for len(slots) != 0 || cursor != nil {
					p, err := pr.ReadPacket()
					if err != nil {
						t.Fatalf("waiting for slots %v and cursor %v: %v", slots, cursor, err)
					}
					r := protocol.NewPacketReader(p.Data)
					read := func() (got stack) {
						if got.count, _ = r.VarInt(); got.count > 0 {
							got.id, _ = r.VarInt()
						}
						return got
					}
					switch p.ID {
					case server.IDPlayContainerSlot:
						_, _ = r.VarInt()
						_, _ = r.VarInt()
						slot, _ := r.Short()
						if want, ok := slots[slot]; ok && read() == want {
							delete(slots, slot)
						}
					case server.IDPlaySetCarriedItem:
						if cursor != nil && read() == *cursor {
							cursor = nil
						}
					}
				}
			}
			log, planks := stack{world.ItemIDs["oak_log"], 1}, stack{world.ItemIDs["oak_planks"], 4}
			click(36)
			await(map[int16]stack{36: {}}, &log)
			click(1)
			await(map[int16]stack{0: planks, 1: log}, nil)
			click(0)
			await(map[int16]stack{0: {}, 1: {}}, &planks)
		})
	}
}

// TestEatingPackets pins eating at full health and hunger. A golden apple is
// always edible: it leaves the hotbar, adds its effects and raises saturation.
// Set Health does not report a saturation that stays above zero.
func TestEatingPackets(t *testing.T) {
	const name = "Eater"
	targets := requireBlackboxFiles(t, map[string]string{"gamemode": "survival"},
		map[string]string{"ops.json": opsJSONFor(name)}, func(s *server.Server) {
			s.GameMode = server.GameModeSurvival
		})
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			capturePlayCommand(t, peer, "give @s minecraft:golden_apple 1")
			var use protocol.Buffer
			use.VarInt(0) // hand
			use.VarInt(1) // sequence
			use.Float(0)
			use.Float(0)
			if err := peer.SendPacket(server.IDPlayUseItemSB, use.Bytes()); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			effects := map[int32]bool{}
			consumed := false
			for len(effects) < 2 || !consumed {
				p, err := peer.ReadPacket(ctx)
				if err != nil {
					t.Fatalf("waiting to eat (effects=%v consumed=%v): %v", effects, consumed, err)
				}
				r := protocol.NewPacketReader(p.Data)
				switch p.ID {
				case server.IDPlaySetHealth:
					t.Errorf("Set Health %x while eating", p.Data)
				case server.IDPlayUpdateMobEffect:
					_, _ = r.VarInt()
					effect, _ := r.VarInt()
					effects[effect] = true
				case server.IDPlayContainerSlot, server.IDPlaySetPlayerInventory:
					if p.ID == server.IDPlayContainerSlot {
						_, _ = r.VarInt()
						_, _ = r.VarInt()
						_, _ = r.Short()
					} else {
						_, _ = r.VarInt()
					}
					count, _ := r.VarInt()
					consumed = consumed || count == 0
				}
			}
			for _, effect := range []string{"absorption", "regeneration"} {
				if id, _ := server.MobEffectID(effect); !effects[id] {
					t.Errorf("no %s after eating, got %v", effect, effects)
				}
			}
			saturation := ""
			for _, p := range capturePlayCommand(t, peer, "data get entity @s foodSaturationLevel") {
				if key, args, _ := componentArgs("0x79:" + string(p.Data)); key == "commands.data.entity.query" && len(args) == 2 {
					saturation = mobKBComponentTextBB(args[1])
				}
			}
			if saturation != "14.6f" {
				t.Errorf("saturation %q, want 14.6f", saturation)
			}
		})
	}
}
