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

type menuBlockProbeBB struct {
	*combatClock
	seq    int32
	events []string
}

func withBlockMenuBB(t *testing.T, files map[string]string, test func(*menuBlockProbeBB)) {
	t.Helper()
	const name = "Counter"
	if files == nil {
		files = make(map[string]string)
	}
	files["ops.json"] = opsJSONFor(name)
	dir := worldClockDirectoryBB(t, files)
	tg := requireBlackboxFiles(t,
		map[string]string{"gamemode": "creative", "view-distance": "4", "command-spam-threshold-seconds": "0"},
		files,
		func(s *server.Server) { s.WorldDir = dir; s.GameMode = server.GameModeCreative; s.ViewDistance = 4 })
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

			v := &menuBlockProbeBB{combatClock: a}
			a.observe = v.record
			test(v)
		})
	}
}

func (v *menuBlockProbeBB) record(q conformance.Packet) {
	t := v.t
	t.Helper()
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
		v.events = append(v.events, fmt.Sprintf("open%d=%d", next(), next()))
		return
	case server.IDPlayContainerContent:
		v.events = append(v.events, fmt.Sprintf("content%d", next()))
		return
	case server.IDPlayContainerClose:
		v.events = append(v.events, fmt.Sprintf("close%d", next()))
	case server.IDPlayBlockChangedAck:
		v.events = append(v.events, fmt.Sprintf("ack%d", next()))
	default:
		return
	}
	if r.Remaining() != 0 {
		t.Fatalf("trailing bytes %#x %x", q.ID, q.Data)
	}
}
func (v *menuBlockProbeBB) move(x float64) {
	t := v.t
	t.Helper()
	v.command(fmt.Sprintf("tp @s %.4f -60 8.5 0 0", x), "commands.teleport.success.location.single")
	if err := v.peer.Move(x, -60, 8.5, 0, 0, true); err != nil {
		t.Fatal(err)
	}
}
func (v *menuBlockProbeBB) set(block string) {
	v.t.Helper()
	v.command("setblock 8 -60 8 "+block, "commands.setblock.success")
}

func (v *menuBlockProbeBB) check(step string, want ...string) {
	t := v.t
	t.Helper()
	v.waitPlayerFrames("MenuTicks", 2)
	if !slices.Equal(v.events, want) {
		t.Errorf("window %d %s got %v want %v", v.seq, step, v.events, want)
	}
	v.events = nil
}

func (v *menuBlockProbeBB) open(menu int32) {
	v.t.Helper()
	v.seq++
	sendMenuUseBB(v.combatClock, 8, 8, 0, v.seq)
	v.check("use", fmt.Sprintf("open%d=%d", v.seq, menu), fmt.Sprintf("content%d", v.seq), fmt.Sprintf("ack%d", v.seq))
}
func (v *menuBlockProbeBB) closed(step string) {
	v.t.Helper()
	v.check(step, fmt.Sprintf("close%d", v.seq))
}

// Check both ways an empty menu can expire while game time is frozen.
// The player's feet cross a chunk boundary on the way to the reach limit.
func testBlockMenuValidityBB(t *testing.T, cases []menuBlockCaseBB) {
	t.Helper()
	withBlockMenuBB(t, nil, func(v *menuBlockProbeBB) {
		for _, tc := range cases {
			v.set(tc.block)
			v.open(tc.menu)
			// The eye is 0.62 above the top. In creative the menu reach is 5+4.
			v.move(17.975)
			v.check("inside")
			v.move(17.99)
			v.closed("outside")
			v.move(6.5)
			v.check("return")
			v.open(tc.menu)
			v.set("stone")
			v.closed("replaced")
			v.t.Logf("checked %s through menu %d", tc.block, v.seq)
		}
	})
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

func storageMenuCasesBB() []menuBlockCaseBB {
	return []menuBlockCaseBB{
		{"barrel", 2},
		{"dispenser", 6},
		{"dropper", 6},
		{"crafter", 7},
		{"brewing_stand", 11},
		{"furnace", 14},
		{"smoker", 22},
		{"blast_furnace", 10},
		{"hopper", 16},
		{"shulker_box", 20},
		{"blue_shulker_box", 20},
		{"ender_chest", 2},
		{"lectern[has_book=true]{Book:{id:\"minecraft:writable_book\",count:1}}", 17},
	}
}

func TestStorageValidityParity(t *testing.T) { testBlockMenuValidityBB(t, storageMenuCasesBB()) }
