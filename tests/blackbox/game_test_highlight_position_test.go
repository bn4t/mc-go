package blackbox

import (
	"bytes"
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const testHighlightID = 0x28

type highlightProbe struct {
	t    *testing.T
	peer *conformance.PlayClient
	size string
}
type testPoint [3]int32

// Valid controls here use nonnegative relative coordinates.
var missPoint = testPoint{-1, -1, -1}

func runHighlightProbe(t *testing.T, size string, check func(highlightProbe)) {
	const name = "TestBounds"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			p := highlightProbe{t, openChatTestPeer(t, target.addr, name), size}
			p.command("tick freeze")
			capturePlayCommand(t, p.peer, "gamemode creative")
			check(p)
		})
	}
}
func (p highlightProbe) command(cmd string) {
	p.t.Helper()
	replies := capturePlayCommand(p.t, p.peer, cmd)
	if len(replies) != 1 {
		p.t.Fatalf("%s: got %d setup replies", cmd, len(replies))
	}
	switch key := chatKey(replies[0].Data); key {
	case "commands.setblock.success", "commands.fill.success", "commands.tick.status.frozen", "commands.data.block.modified":
	default:
		p.t.Fatalf("%s: %s", cmd, key)
	}
}
func (p highlightProbe) move(x int32, z float64) {
	p.t.Helper()
	capturePlayCommand(p.t, p.peer, fmt.Sprintf("tp @s %.1f 70 %.1f 180 0", float64(x)+.5, z), server.IDPlaySyncPos)
	assertPlayControlOutcome(p.t, p.peer, "")
}
func (p highlightProbe) place(a testPoint, rot string) {
	p.t.Helper()
	p.command(fmt.Sprintf(`setblock %d %d %d minecraft:test_instance_block{data:{size:[I;%s],rotation:"%s",ignore_entities:0b,status:"cleared",test:"minecraft:always_pass"}}`, a[0], a[1], a[2], p.size, rot))
}
func (p highlightProbe) clear(a testPoint) {
	p.t.Helper()
	p.command(fmt.Sprintf("setblock %d %d %d air", a[0], a[1], a[2]))
}

// Each assertion compares the signed looked-at position, all three
// relative coordinates, the feedback and the exact number of packets.
func (p highlightProbe) expect(cmd string, hit, offset testPoint) {
	p.t.Helper()
	replies := capturePlayCommand(p.t, p.peer, cmd, testHighlightID)
	if offset == missPoint {
		miss := fmt.Sprintf("commands.test.error.no_test_containing_pos%d%d%d", hit[0], hit[1], hit[2])
		if len(replies) != 1 || replies[0].ID != server.IDPlaySystemChatCB || chatTextBlackbox(p.t, replies[0].Data) != miss {
			p.t.Fatalf("%s hit %v: want only %s, got %v", cmd, hit, miss, replies)
		}
		return
	}
	var want protocol.Buffer
	want.Position(hit[0], hit[1], hit[2])
	want.Position(offset[0], offset[1], offset[2])
	msg := fmt.Sprintf("commands.test.relative_positioncommands.test.coordinates%d%d%d", offset[0], offset[1], offset[2])
	if len(replies) != 2 || replies[0].ID != server.IDPlaySystemChatCB || chatTextBlackbox(p.t, replies[0].Data) != msg || replies[1].ID != testHighlightID || !bytes.Equal(replies[1].Data, want.Bytes()) {
		p.t.Fatalf("%s hit %v offset %v: want %s then %x, got %v", cmd, hit, offset, msg, want.Bytes(), replies)
	}
}

func TestGameTestHighlightBoundsParity(t *testing.T) {
	runHighlightProbe(t, "4,4,5", func(p highlightProbe) {
		p.command("fill -8 69 11 -1 69 11 stone")
		p.command("fill -8 71 7 -1 71 7 stone")
		a := testPoint{-6, 69, 4}
		// "180" is the registry name. "clockwise_180" exercises invalid data.
		for _, tc := range []struct {
			rot   string
			width int32
		}{
			{"none", 4}, {"clockwise_90", 5}, {"180", 4}, {"clockwise_180", 0}, {"counterclockwise_90", 5},
		} {
			p.place(a, tc.rot)
			for x := int32(-7); x <= -1; x++ {
				p.move(x, 11.5)
				relative := missPoint
				if x >= -6 && x < -6+tc.width {
					relative = testPoint{x + 6, 1, 2}
				}
				p.expect("test pos hit", testPoint{x, 71, 7}, relative)
			}
			p.clear(a)
		}
		p.move(-5, 11.5)
		hit := testPoint{-5, 71, 7}
		test := func(offset testPoint) { t.Helper(); p.expect("test pos", hit, offset) }
		for y := int32(66); y <= 71; y++ {
			pos := testPoint{-6, y, 4}
			p.place(pos, "none")
			relative := missPoint
			if y >= 67 && y <= 70 {
				relative = testPoint{1, 70 - y, 2}
			}
			test(relative)
			p.clear(pos)
		}
		p.place(a, "none")
		for _, cmd := range []string{"execute at @s run test pos", "execute positioned -1 99 9 run test pos target", "execute rotated 90 0 run test pos north", "execute as @s run test pos", "test pos"} {
			p.expect(cmd, hit, testPoint{1, 1, 2})
		}
		p.expect("execute in the_nether run test pos", hit, missPoint)
		p.place(testPoint{-5, 69, 5}, "none")
		test(testPoint{1, 1, 2})
		p.clear(testPoint{-5, 69, 5})
		p.clear(a)
		first, second := testPoint{-6, 69, 5}, testPoint{-7, 69, 6}
		p.place(first, "none")
		p.place(second, "none")
		test(testPoint{1, 1, 1})
		p.clear(first)
		test(testPoint{2, 1, 0})
		p.place(first, "none")
		test(testPoint{2, 1, 0})
		p.clear(first)
		p.clear(second)
		p.clear(hit)
		p.place(testPoint{-6, 69, 0}, "none")
		hit = testPoint{-5, 71, 1}
		test(testPoint{1, 1, 0})
		p.command("setblock -5 71 1 stone")
		test(testPoint{1, 1, 0})
		p.clear(hit)
		p.command("setblock -5 71 0 stone")
		test(testPoint{1, 1, 0})
		p.command("setblock -5 71 2 water")
		test(testPoint{1, 1, 0})
		p.command("setblock -5 71 3 glass")
		hit = testPoint{-5, 71, 3}
		test(testPoint{1, 1, 2})
	})
}

func TestGameTestPointOrderParity(t *testing.T) {
	runHighlightProbe(t, "12,12,12", func(p highlightProbe) {
		p.command("setblock 6 69 11 stone")
		p.command("setblock 6 71 6 stone")
		p.move(6, 11.5)
		hit := testPoint{6, 71, 6}
		expect := func(offset testPoint) { t.Helper(); p.expect("test pos", hit, offset) }
		// Each addition precedes all earlier choices, across both horizontal
		// chunk boundaries and a vertical section. Remove them in reverse.
		steps := []struct{ pos, want testPoint }{
			{testPoint{6, 69, 5}, testPoint{0, 1, 0}},
			{testPoint{4, 69, 3}, testPoint{2, 1, 2}},
			{testPoint{-1, 69, 2}, testPoint{7, 1, 3}},
			{testPoint{2, 69, -1}, testPoint{4, 1, 6}},
			{testPoint{-3, 69, -1}, testPoint{9, 1, 6}},
			{testPoint{-1, 62, -3}, testPoint{7, 8, 8}},
		}
		for _, step := range steps {
			p.place(step.pos, "none")
			expect(step.want)
		}
		for i := len(steps) - 1; i >= 0; i-- {
			p.clear(steps[i].pos)
			if i == 0 {
				expect(missPoint)
			} else {
				expect(steps[i-1].want)
			}
		}
		// Within a section, tie breaks depend on insertion order. Visit 14
		// overlapping boxes, then remove one at a time in the same order.
		var positions []testPoint
		for z := int32(2); z <= 3; z++ {
			for x := int32(0); x <= 6; x++ {
				positions = append(positions, testPoint{x, 69, z})
			}
		}
		for i, pos := range positions {
			p.place(pos, "none")
			if i < 3 {
				expect(testPoint{6, 1, 3})
			} else {
				expect(testPoint{3, 1, 3})
			}
		}
		for i, pos := range positions {
			p.clear(pos)
			switch {
			case i < 3:
				expect(testPoint{3, 1, 3})
			case i < 9:
				expect(testPoint{4, 1, 2})
			case i < 13:
				expect(testPoint{int32(12 - i), 1, 2})
			default:
				expect(missPoint)
			}
		}
		a, b := testPoint{5, 69, 2}, testPoint{4, 69, 3}
		p.place(a, "none")
		expect(testPoint{1, 1, 3})
		p.place(b, "none")
		expect(testPoint{1, 1, 3})
		p.command("data merge block 5 69 2 {data:{ignore_entities:1b}}")
		expect(testPoint{1, 1, 3})
		p.clear(a)
		expect(testPoint{2, 1, 2})
		p.place(a, "none")
		expect(testPoint{2, 1, 2})
	})
}

func TestGameTestPointGrowthParity(t *testing.T) {
	runHighlightProbe(t, "12,12,12", func(p highlightProbe) {
		p.command("setblock 14 69 18 stone")
		p.command("setblock 14 71 14 stone")
		p.move(14, 18.5)
		hit := testPoint{14, 71, 14}
		a, b := testPoint{6, 69, 5}, testPoint{10, 66, 9}
		first, second := testPoint{8, 1, 8}, testPoint{4, 4, 4}
		expect := func(offset testPoint) { t.Helper(); p.expect("test pos", hit, offset) }
		// The fillers never cover the hit. Number 11 brings this section
		// to 13 entries. The choice stays changed after all are cleared.
		for pass := 0; pass < 2; pass++ {
			p.place(a, "none")
			expect(first)
			p.place(b, "none")
			want := second
			if pass == 1 {
				want = first
			}
			expect(want)
			for x := int32(0); x < 11; x++ {
				p.place(testPoint{x, 64, 0}, "none")
				if x == 10 {
					want = first
				}
				expect(want)
			}
			for x := int32(10); x >= 0; x-- {
				p.clear(testPoint{x, 64, 0})
				expect(first)
			}
			p.clear(b)
			expect(first)
			p.clear(a)
			expect(missPoint)
		}
	})
}

func TestGameTestPointCollisionParity(t *testing.T) {
	runHighlightProbe(t, "12,12,12", func(p highlightProbe) {
		p.command("setblock 14 69 18 stone")
		p.command("setblock 14 71 14 stone")
		p.move(14, 18.5)
		hit := testPoint{14, 71, 14}
		a, b := testPoint{6, 69, 5}, testPoint{10, 66, 9}
		first, second := testPoint{8, 1, 8}, testPoint{4, 4, 4}
		expect := func(offset testPoint) { t.Helper(); p.expect("test pos", hit, offset) }
		p.place(a, "none")
		expect(first)
		p.place(b, "none")
		expect(second)
		// Nine unrelated controllers in one bucket change the order
		// two additions before the usual 13th point in this section.
		filler := func(x int32) testPoint { return testPoint{x, 71, (6 - x) & 15} }
		for x := int32(0); x < 11; x++ {
			p.place(filler(x), "none")
			if x < 8 {
				expect(second)
			} else {
				expect(first)
			}
		}
		for x := int32(10); x >= 0; x-- {
			p.clear(filler(x))
			expect(first)
		}
		p.clear(b)
		expect(first)
		p.clear(a)
		expect(missPoint)
	})
}
