package blackbox

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// TestBunkBedStandUpParity puts a roof over the upper bunk's surround
// ring. The sleeper should wake beside the lower bunk, where the bunk
// branch searches before considering the upper bed's own cells.
func TestBunkBedStandUpParity(t *testing.T) {
	const actor = "BuA"
	targets := requireBlackboxFiles(t, nil,
		map[string]string{"ops.json": opsJSONFor(actor)}, nil)
	defer targets.cleanup()

	for _, target := range []struct{ name, addr string }{
		{"vanilla", targets.vanilla}, {"mcgo", targets.mcgo},
	} {
		t.Run(target.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			c := compactSaveOpen(t, ctx, target.addr, 776, actor)

			var serial int
			command := func(cmd string, observe func(conformance.Packet)) {
				t.Helper()
				if err := c.Command(cmd); err != nil {
					t.Fatal(err)
				}
				serial++
				readCtx, done := context.WithTimeout(ctx, 8*time.Second)
				defer done()
				if err := compactSaveFence(readCtx, c, fmt.Sprintf("bunk-fence-%d", serial), observe); err != nil {
					t.Fatalf("%q fence: %v", cmd, err)
				}
			}
			requireReply := func(cmd, wantKey string) {
				t.Helper()
				var key string
				command(cmd, func(p conformance.Packet) {
					if p.ID == server.IDPlaySystemChatCB {
						if got, _, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data)); ok {
							key = got
						}
					}
				})
				if key != wantKey {
					t.Fatalf("%q reply = %q, want %q", cmd, key, wantKey)
				}
			}
			matches := func(condition string) bool {
				token := fmt.Sprintf("bunk-state-%d", serial)
				var seen bool
				command("execute "+condition+` run tellraw @s "`+token+`"`, func(p conformance.Packet) {
					seen = seen || compactSaveLiteralToken(p, token)
				})
				return seen
			}
			requireState := func(condition string) {
				t.Helper()
				if !matches(condition) {
					t.Fatalf("missing state receipt for %s", condition)
				}
			}

			requireReply("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			command("kill @e[type=!minecraft:player]", nil)
			requireReply("tp @s 44.5 -60 42.5 0 0", "commands.teleport.success.location.single")
			requireState("if entity @s[x=44.5,y=-60,z=42.5,distance=..0.01]")

			// Lower bunk on the ground, upper bunk one cell up. Both
			// face south. Keep air above the two bed halves for sleeping.
			for _, placement := range []string{
				"setblock 44 -60 44 minecraft:red_bed[part=foot,facing=south]",
				"setblock 44 -60 45 minecraft:red_bed[part=head,facing=south]",
				"setblock 44 -59 44 minecraft:red_bed[part=foot,facing=south]",
				"setblock 44 -59 45 minecraft:red_bed[part=head,facing=south]",
			} {
				requireReply(placement, "commands.setblock.success")
			}
			requireReply("fill 43 -58 43 45 -58 46 minecraft:stone", "commands.fill.success")
			requireReply("setblock 44 -58 44 minecraft:air", "commands.setblock.success")
			requireReply("setblock 44 -58 45 minecraft:air", "commands.setblock.success")
			requireState("if block 44 -60 44 minecraft:red_bed[part=foot,facing=south] if block 44 -60 45 minecraft:red_bed[part=head,facing=south] if block 44 -59 44 minecraft:red_bed[part=foot,facing=south] if block 44 -59 45 minecraft:red_bed[part=head,facing=south] if block 43 -58 45 minecraft:stone if block 44 -58 44 minecraft:air if block 44 -58 45 minecraft:air")
			requireReply("time set 13000", "commands.time.set.absolute")

			// Let the world process the new clock value before the
			// one-shot click. The time-set reply can arrive in the
			// same tick that still holds the daytime bed rule.
			gameAge := func() int64 {
				t.Helper()
				var age int64 = -1
				command("time query gametime", func(p conformance.Packet) {
					if p.ID != server.IDPlaySystemChatCB {
						return
					}
					key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
					if ok && key == "commands.time.query.gametime" && len(args) == 1 {
						if value, ok := args[0].(int64); ok {
							age = value
						}
					}
				})
				if age < 0 {
					t.Fatal("missing game time after setting night")
				}
				return age
			}
			age := gameAge()
			nightDeadline := time.Now().Add(5 * time.Second)
			for gameAge() <= age {
				if time.Now().After(nightDeadline) {
					t.Fatal("world did not advance after setting night")
				}
			}

			// Click the upper head and keep reading until the server
			// acknowledges the prediction. The live sleeping position
			// separately proves that it applied the interaction.
			var use protocol.Buffer
			use.VarInt(0)
			use.Position(44, -59, 45)
			use.VarInt(1)
			use.Float(0.5)
			use.Float(1)
			use.Float(0.5)
			use.Bool(false)
			use.Bool(false)
			use.VarInt(1)
			mixedSend(t, c, server.IDPlayUseItemOnSB, use.Bytes())
			var interactionChat []string
			mixedWait(t, c, func(p conformance.Packet) bool {
				switch p.ID {
				case server.IDPlaySystemChatCB:
					if key, _, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data)); ok && (strings.Contains(key, ".bed.") || strings.HasPrefix(key, "sleep.")) {
						interactionChat = append(interactionChat, key)
					}
				case server.IDPlayBlockChangedAck:
					r := protocol.NewPacketReader(p.Data)
					seq, err := r.VarInt()
					return err == nil && seq == 1 && r.Remaining() == 0
				}
				return false
			})
			sleepDeadline := time.Now().Add(2 * time.Second)
			for !matches("if data entity @s {sleeping_pos:[I;44,-59,45]}") {
				if time.Now().After(sleepDeadline) {
					t.Fatalf("acknowledged upper bed click did not set sleeping_pos, interaction chat %v", interactionChat)
				}
				time.Sleep(50 * time.Millisecond)
			}

			// Let the normal night skip wake the only player, then check
			// the original lower-ring stand-up target west of the head.
			deadline := time.Now().Add(12 * time.Second)
			for !matches("unless data entity @s sleeping_pos") {
				if time.Now().After(deadline) {
					t.Fatal("sleeper did not wake through the night skip")
				}
				time.Sleep(150 * time.Millisecond)
			}
			requireState("if entity @s[x=43.5,y=-60,z=45.5,distance=..0.01]")
		})
	}
}
