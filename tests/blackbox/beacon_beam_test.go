//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Several columns can complete a scan in the same tick. Compare the
// ordered sounds at each position independently of chunk iteration.
type beaconGridBB struct {
	*combatClock
	sounds map[[2]int][]int32
}

func withBeaconGridBB(t *testing.T, lead int64, fn func(*beaconGridBB)) {
	t.Helper()
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "creative", "view-distance": "4", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("Beam")}, func(s *server.Server) { s.GameMode = server.GameModeCreative; s.ViewDistance = 4 })
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			c := &combatClock{t: t, peer: openChatTestPeer(t, host.addr, "Beam")}
			c.freezeAt(4, 8.5, -60, 3.5, map[[2]int32]bool{{0, 0}: true})
			c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			c.waitForEntityTicks([2]int32{0, 0})
			c.command("fill 0 -61 0 15 -61 15 iron_block", "commands.fill.success")
			if n := (160 - lead - c.age%80) % 80; n > 0 {
				c.advance(n)
			}
			g := &beaconGridBB{combatClock: c, sounds: make(map[[2]int][]int32)}
			c.observe = func(p conformance.Packet) {
				if p.ID != server.LatestVersion().IDs.PlaySound {
					return
				}
				r := protocol.NewPacketReader(p.Data)
				id, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				if id < 153 || id > 156 {
					return
				}
				category, a := r.VarInt()
				x, b := r.Int()
				y, d := r.Int()
				z, e := r.Int()
				vol, f := r.Float()
				pitch, h := r.Float()
				_, i := r.Long()
				if a != nil || b != nil || d != nil || e != nil || f != nil || h != nil || i != nil || r.Remaining() != 0 || category != 4 || x%8 != 4 || y != -476 || z%8 != 4 || vol != 1 || pitch != 1 {
					t.Fatalf("unexpected beacon sound %x", p.Data)
				}
				key := [2]int{int(x / 8), int(z / 8)}
				g.sounds[key] = append(g.sounds[key], id)
			}
			fn(g)
		})
	}
}

func (g *beaconGridBB) put(x, z, dy int, block string) {
	g.t.Helper()
	g.command(fmt.Sprintf("setblock %d %d %d %s", x, -60+dy, z, block), "commands.setblock.success")
}

// Each cell has a level and a sound pattern. A plus means ambient
// followed by activation, a star only ambient, a minus deactivation,
// and a dot silence. Query the level of every cell before checking silence.
func (g *beaconGridBB) row(z int, levels, sounds string) {
	t := g.t
	t.Helper()
	patterns := map[byte][]int32{'+': {154, 153}, '*': {154}, '-': {155}, '.': nil}
	if len(levels) != len(sounds) {
		t.Fatal("mismatched expected row lengths")
	}
	for i := range len(levels) {
		args := g.command(fmt.Sprintf("data get block %d -60 %d Levels", i+1, z), "commands.data.block.query")
		if len(args) != 4 || mobKBComponentTextBB(args[3]) != levels[i:i+1] {
			t.Fatalf("age %d at %d,%d want level %c got %v", g.age, i+1, z, levels[i], args)
		}
	}
	for i := range len(levels) {
		k := [2]int{i + 1, z}
		want, ok := patterns[sounds[i]]
		if !ok || !slices.Equal(g.sounds[k], want) {
			t.Fatalf("age %d at %v sounds %v want %v", g.age, k, g.sounds[k], want)
		}
		delete(g.sounds, k)
	}
}

func (g *beaconGridBB) quiet() {
	g.t.Helper()
	g.now()
	if len(g.sounds) != 0 {
		g.t.Fatalf("age %d unexpected sounds %v", g.age, g.sounds)
	}
}

func TestBeaconBeamScanParity(t *testing.T) {
	withBeaconGridBB(t, 4, func(g *beaconGridBB) {
		heights := []int{0, 1, 8, 9, 10, 11, 18, 19, 20, 21, 28, 29, 30, 35}
		// Place rows four, three, two and one tick before the refresh.
		for row := range 4 {
			z := 6 + 2*row
			for i, h := range heights {
				g.put(i+1, z, 0, "beacon")
				if h > 0 {
					g.put(i+1, z, h, "glass")
				}
			}
			g.advance(1)
			if row < 3 {
				g.quiet()
			}
		}
		levels := []string{"11111111111000", "11111110000000", "11100000000000", "00000000000000"}
		for i, pattern := range []string{"+++++++****...", "+++****.......", "+++...........", ".............."} {
			g.row(6+i*2, levels[i], pattern)
		}
		g.quiet()
		g.advance(1)
		for i, row := range levels {
			g.row(6+i*2, row, strings.Repeat(".", len(row)))
		}
		g.quiet()
		g.advance(79)
		for i, pattern := range []string{"***********+++", "**************", "***++++*******", "+++****++++***"} {
			g.row(6+i*2, strings.Repeat("1", len(heights)), pattern)
		}
		g.quiet()
	})
}

func TestBeaconBeamCoverParity(t *testing.T) {
	withBeaconGridBB(t, 2, func(g *beaconGridBB) {
		cells := []string{"air", "glass", "red_stained_glass", "bedrock", "tinted_glass", "stone", "oak_leaves", "ice", "water", "snow",
			"white_wool", "stone_slab[type=top]", "glowstone", "sea_lantern", "glass_pane", "blue_stained_glass_pane", "slime_block", "honey_block", "oak_slab[type=double]", "barrier",
			"packed_ice", "dirt_path", "farmland", "soul_sand", "cobweb", "powder_snow", "chest", "oak_stairs", "copper_grate", "moss_carpet"}
		for i, b := range cells {
			x, z := i%10+1, 6+3*(i/10)
			g.put(x, z, 0, "beacon")
			if b != "air" {
				g.put(x, z, 1, b)
			}
		}
		g.advance(2)
		g.row(6, "1111001111", "++++..++++")
		g.row(9, "0100111101", ".+..++++.+")
		g.row(12, "0110111111", ".++.++++++")
		g.quiet()
		// Only the first column is now covered. Its last known level
		// stays readable even as an adjacent pyramid loses the shared block.
		for i := range cells {
			block := "air"
			if i == 0 {
				block = "stone"
			}
			g.put(i%10+1, 6+3*(i/10), 1, block)
		}
		g.advance(80)
		g.row(6, "1111111111", ".***++****")
		g.row(9, "1111111111", "+*++****+*")
		g.row(12, "1111111111", "+**+******")
		g.quiet()
		g.put(1, 6, -1, "stone")
		g.advance(80)
		g.row(6, "1011111111", ".-********")
		g.row(9, "1111111111", "**********")
		g.row(12, "1111111111", "**********")
		g.quiet()
		g.put(1, 6, 1, "air")
		g.advance(80)
		g.row(6, "0011111111", "-.********")
		g.row(9, "1111111111", "**********")
		g.row(12, "1111111111", "**********")
		g.quiet()
	})
}

func TestBeaconBeamSelectionParity(t *testing.T) {
	withBeaconPairBB(t, "iron_block", func(p *beaconPairBB) {
		step := func(n int64, events ...string) {
			p.a.t.Helper()
			p.a.advance(n)
			p.b.age = p.a.age
			p.expect(fmt.Sprintf("advance %d to age %d", n, p.a.age), events, events)
		}
		// Start immediately after a refresh. No other tick can recheck
		// the pyramid while we change the beam and confirm selections.
		if n := (80 - p.a.age%80) % 80; n > 0 {
			step(n, "sound=154")
		}
		p.a.command("setblock 8 -60 8 air", "commands.setblock.success")
		p.expect("removed", []string{"sound=155"}, []string{"sound=155"})
		p.a.command("setblock 8 -60 8 beacon", "commands.setblock.success")
		p.open(p.a, 1, 0)
		p.open(p.b, 2, 0)
		p.take()
		p.pay(4)
		p.a.submit("", "")
		p.expect("unscanned", []string{"s0=0"}, nil)
		p.checkBlock(0, "", "")
		step(1)
		p.pay(3)
		p.choose(0, "", "")
		step(79, "sound=154", "sound=153", "p0=4")
		p.a.command("setblock 8 -59 8 stone", "commands.setblock.success")
		p.pay(2)
		p.choose(4, "speed", "", "p1=1")
		step(1)
		p.pay(1)
		p.a.submit("haste", "")
		p.expect("covered", []string{"s0=0", "p1=3"}, []string{"p1=3"})
		p.checkBlock(4, "haste", "")
		p.cycle()
		p.checkBlock(4, "haste", "")
		p.a.command("setblock 8 -59 8 glass", "commands.setblock.success")
		step(1)
		p.pay(0)
		p.choose(4, "speed", "", "p1=1")
		p.cycle("speed/0/340/15", "sound=154")
		p.close(p.a)
		p.close(p.b)
	})
}
