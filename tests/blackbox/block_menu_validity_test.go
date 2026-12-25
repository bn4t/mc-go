//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type menuBlockCaseBB struct {
	block string
	menu  int32
}

// Check both ways an empty menu can expire while game time is frozen.
// The player's feet cross a chunk boundary on the way to the reach limit.
func testBlockMenuValidityBB(t *testing.T, cases []menuBlockCaseBB) {
	t.Helper()
	const name = "Counter"
	tg := requireBlackboxFiles(t,
		map[string]string{"gamemode": "creative", "view-distance": "4", "command-spam-threshold-seconds": "0"},
		map[string]string{"ops.json": opsJSONFor(name)},
		func(s *server.Server) { s.GameMode = server.GameModeCreative; s.ViewDistance = 4 })
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			a := &combatClock{t: t, peer: openChatTestPeer(t, host.addr, name)}
			a.freezeAt(4, 6.5, -60, 8.5, map[[2]int32]bool{{0, 0}: true, {1, 0}: true})
			a.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			a.command("scoreboard objectives add MenuTicks minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			a.waitForEntityTicks([2]int32{0, 0}, [2]int32{1, 0})
			a.command("fill 3 -62 4 21 -61 11 stone", "commands.fill.success")
			a.waitPlayerFrames("MenuTicks", 3)
			a.extra = []int32{server.IDPlayOpenScreen, server.IDPlayContainerClose, server.IDPlayContainerContent, server.IDPlayBlockChangedAck}
			var events []string
			a.observe = func(q conformance.Packet) {
				r := protocol.NewPacketReader(q.Data)
				next := func() int32 {
					v, e := r.VarInt()
					if e != nil {
						t.Fatal(e)
					}
					return v
				}
				switch q.ID {
				case server.IDPlayOpenScreen:
					events = append(events, fmt.Sprintf("open%d=%d", next(), next()))
					return
				case server.IDPlayContainerContent:
					events = append(events, fmt.Sprintf("content%d", next()))
					return
				case server.IDPlayContainerClose:
					events = append(events, fmt.Sprintf("close%d", next()))
				case server.IDPlayBlockChangedAck:
					events = append(events, fmt.Sprintf("ack%d", next()))
				default:
					return
				}
				if r.Remaining() != 0 {
					t.Fatalf("trailing bytes %#x %x", q.ID, q.Data)
				}
			}
			move := func(x float64) {
				a.command(fmt.Sprintf("tp @s %.4f -60 8.5 0 0", x), "commands.teleport.success.location.single")
				if err := a.peer.Move(x, -60, 8.5, 0, 0, true); err != nil {
					t.Fatal(err)
				}
			}
			var seq int32
			for _, tc := range cases {
				check := func(step string, want ...string) {
					t.Helper()
					a.waitPlayerFrames("MenuTicks", 2)
					if !slices.Equal(events, want) {
						t.Errorf("%s %s got %v want %v", tc.block, step, events, want)
					}
					events = nil
				}
				open := func() {
					seq++
					sendMenuUseBB(a, 8, 8, 0, seq)
					check("use", fmt.Sprintf("open%d=%d", seq, tc.menu), fmt.Sprintf("content%d", seq), fmt.Sprintf("ack%d", seq))
				}
				a.command("setblock 8 -60 8 "+tc.block, "commands.setblock.success")
				open()
				// Eye to nearest face. At creative reach 5 the menu allows
				// four additional blocks. The eye is 0.62 above the top.
				move(17.975)
				check("inside")
				move(17.99)
				check("outside", fmt.Sprintf("close%d", seq))
				move(6.5)
				check("return")
				open()
				a.command("setblock 8 -60 8 stone", "commands.setblock.success")
				check("replaced", fmt.Sprintf("close%d", seq))
				t.Logf("checked %s through menu %d", tc.block, seq)
			}
		})
	}
}

func TestWorkstationValidityParity(t *testing.T) {
	testBlockMenuValidityBB(t, []menuBlockCaseBB{
		{"crafting_table", 12},
		{"anvil", 8},
		{"chipped_anvil", 8},
		{"damaged_anvil", 8},
		{"smithing_table", 21},
		{"stonecutter", 24},
		{"loom", 18},
		{"cartography_table", 23},
		{"grindstone", 15},
		{"enchanting_table", 13},
	})
}
