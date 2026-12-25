//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Await the sequence of this click. The editor, when present, precedes the acknowledgment.
func signCheckTap(p *mobAirProbe, x, y, z, hand, face, seq int32) ([]byte, string) {
	t, c := p.t, p.client
	var tap protocol.Buffer
	tap.VarInt(hand)
	tap.Position(x, y, z)
	tap.VarInt(face)
	tap.Float(.5)
	tap.Float(.5)
	tap.Float(.5)
	tap.Bool(false)
	tap.Bool(false)
	tap.VarInt(seq)
	var open []byte
	var trace string
	seen := false
	watch := func(q conformance.Packet) {
		switch q.ID {
		case server.IDPlayOpenSignEditor:
			open = append(open, q.Data...)
			trace += "e"
		case server.IDPlayBlockChangedAck:
			r := protocol.NewPacketReader(q.Data)
			a, err := r.VarInt()
			if err != nil || r.Remaining() != 0 {
				t.Fatalf("malformed acknowledgment %x", q.Data)
			}
			if a == seq {
				seen = true
				trace += "a"
			}
		}
	}
	sendChatWirePacket(t, c, server.IDPlayUseItemOnSB, tap.Bytes())
	noteUseFence(t, p.ctx, c, fmt.Sprintf("t%d", seq), watch)
	if !seen {
		waitNoteUsePacket(t, p.ctx, c, "sign use", func(q conformance.Packet) bool { watch(q); return seen })
	}
	return open, trace
}

func expectSignClick(p *mobAirProbe, x, y, z, hand, face, seq int32, target [3]int32, side byte) {
	p.t.Helper()
	got, order := signCheckTap(p, x, y, z, hand, face, seq)
	var want protocol.Buffer
	expected := "a"
	if side != '-' {
		want.Position(target[0], target[1], target[2])
		want.Bool(side == '1')
		expected = "ea"
	}
	if order != expected || !bytes.Equal(got, want.Bytes()) {
		p.t.Fatalf("sign use %d at %v: editor %x order %q, want %x %q", seq, target, got, order, want.Bytes(), expected)
	}
}

// Each row reads clockwise from south, then the center. Compare
// the position and side bytes, including exactly edge-on views.
func TestSignOrientationWireParity(t *testing.T) {
	runMobAirProbe(t, "SignAngle", func(p *mobAirProbe) {
		p.command("gamemode creative")
		p.command("clear @s")
		p.command("tp @s 8.5 -60 0.5 0 0")
		var seq int32
		rotating := []string{
			"111000111", "111000010", "111100010", "111100000",
			"011110000", "011110000", "011111000", "001111000",
			"001111101", "000111101", "000111111", "000011111",
			"100011111", "100001111", "110001111", "110000111",
		}
		for _, family := range []struct {
			kind  string
			sides []string
		}{
			{"oak_sign", rotating}, {"oak_hanging_sign", rotating},
			{"oak_wall_sign", []string{"111000111", "111110001", "001111101", "100011111"}},
			{"oak_wall_hanging_sign", []string{"111000111", "011110000", "000111101", "100011111"}},
		} {
			for state, sides := range family.sides {
				field := fmt.Sprintf("rotation=%d", state)
				if len(family.sides) == 4 {
					field = "facing=" + []string{"south", "west", "north", "east"}[state]
				}
				for i, v := range [][2]int32{{0, 2}, {-2, 2}, {-2, 0}, {-2, -2}, {0, -2}, {2, -2}, {2, 0}, {2, 2}, {0, 0}} {
					x, z := 8-v[0], -v[1]
					cmd := fmt.Sprintf("setblock %d -60 %d minecraft:%s[%s] strict", x, z, family.kind, field)
					movingBorderReply(p.t, p.command(cmd), "commands.setblock.success")
					seq++
					expectSignClick(p, x, -60, z, 0, 1, seq, [3]int32{x, -60, z}, sides[i])
				}
			}
		}
		for _, pivot := range []struct {
			kind string
			z    float64
		}{{"oak_wall_sign", .0625}, {"oak_wall_hanging_sign", .5}} {
			p.command("setblock 8 -60 0 minecraft:" + pivot.kind + "[facing=south] strict")
			for i, dz := range []float64{-.0001, 0, .0001} {
				p.command(fmt.Sprintf("tp @s 9.5 -60 %.4f 0 0", pivot.z+dz))
				seq++
				expectSignClick(p, 8, -60, 0, 0, 1, seq, [3]int32{8, -60, 0}, "011"[i])
			}
		}
	})
}

func signRecordBB(p *mobAirProbe, pos [3]int32, seq int32) map[string]any {
	p.t.Helper()
	return readSignRecordBB(p.t, p.ctx, p.client, pos, seq)
}

func readSignRecordBB(t *testing.T, ctx context.Context, c *conformance.PlayClient, pos [3]int32, seq int32) map[string]any {
	t.Helper()
	var b protocol.Buffer
	b.VarInt(seq)
	b.Position(pos[0], pos[1], pos[2])
	sendChatWirePacket(t, c, server.IDPlayBlockEntityTagQuerySB, b.Bytes())
	q := waitNoteUsePacket(t, ctx, c, "sign tag", func(q conformance.Packet) bool { return q.ID == server.IDPlayTagQueryCB })
	r := protocol.NewPacketReader(q.Data)
	got, a := r.VarInt()
	value, e := r.UnnamedTag()
	tag, ok := value.(map[string]any)
	if a != nil || got != seq || e != nil || !ok || r.Remaining() != 0 {
		t.Fatalf("sign tag %d at %v: %x", seq, pos, q.Data)
	}
	return tag
}

func signTextReceipt(p *mobAirProbe, pos [3]int32, seq int32, front, back [4]string, waxed bool) {
	t := p.t
	t.Helper()
	tag := signRecordBB(p, pos, seq)
	wantWaxed := int8(0)
	if waxed {
		wantWaxed = 1
	}
	if tag["is_waxed"] != wantWaxed {
		t.Fatalf("sign %d waxed %v, want %v", seq, tag["is_waxed"], wantWaxed)
	}
	for key, want := range map[string][4]string{"front_text": front, "back_text": back} {
		side, _ := tag[key].(map[string]any)
		lines, _ := side["messages"].(nbt.List)
		if lines.Elem != nbt.TagString || len(lines.Items) != 4 {
			t.Fatalf("sign %d %s: %#v", seq, key, side)
		}
		for i, s := range want {
			if lines.Items[i] != s {
				t.Fatalf("sign %d %s: %#v want %q", seq, key, side, want)
			}
		}
	}
}

func submitSignLines(p *mobAirProbe, pos [3]int32, front bool, lines [4]string, seq int32) {
	p.t.Helper()
	var b protocol.Buffer
	b.Position(pos[0], pos[1], pos[2])
	b.Bool(front)
	for _, s := range lines {
		b.String(s)
	}
	sendChatWirePacket(p.t, p.client, server.IDPlayUpdateSignSB, b.Bytes())
	noteUseFence(p.t, p.ctx, p.client, fmt.Sprintf("signed%d", seq), func(conformance.Packet) {})
}

func TestSignSubmissionWireParity(t *testing.T) {
	runMobAirProbe(t, "SignOwner", func(p *mobAirProbe) {
		p.command("gamemode creative")
		p.command("clear @s")
		at := [3]int32{8, -60, 0}
		for i, tc := range []struct {
			name                  string
			open                  byte
			turn, writeFront, wax bool
		}{
			{"without editor", '-', false, true, false},
			{"offhand", '-', false, true, false},
			{"front", '1', false, true, false},
			{"opposite", '1', false, false, false},
			{"walk around", '1', true, true, false},
			{"walk around and write back", '1', true, false, false},
			{"back", '0', false, false, false},
			{"front from behind", '0', false, true, false},
			{"waxed while open", '1', false, true, true},
			{"max length", '0', false, true, false},
		} {
			seq := int32(100 + i)
			p.t.Log(tc.name)
			p.command("tp @s 8.5 -60 2.5 0 0")
			p.command("setblock 8 -60 0 air")
			p.command("setblock 8 -60 0 oak_sign[rotation=0] strict")
			if tc.open == '0' {
				p.command("tp @s 8.5 -60 -1.5 0 0")
			}
			if tc.open != '-' {
				expectSignClick(p, 8, -60, 0, 0, 1, seq, at, tc.open)
			} else if tc.name == "offhand" {
				expectSignClick(p, 8, -60, 0, 1, 1, seq, at, '-')
			}
			if tc.turn {
				p.command("tp @s 8.5 -60 -1.5 0 0")
			}
			if tc.wax {
				p.command("data merge block 8 -60 0 {is_waxed:1b}")
			}
			lines := [4]string{"a§lb§rc§dd§xe§ff§gH§Z", "", "§Ae§1f§og§Lh§K", "signal 🐚"}
			if tc.name == "max length" {
				lines[3] = strings.Repeat("🐚", 192)
			}
			submitSignLines(p, at, tc.writeFront, lines, seq)
			lines[0], lines[2] = "abcd§xef§gH§Z", "efgh"
			var front, back [4]string
			if tc.open != '-' && !tc.wax {
				if tc.writeFront {
					front = lines
				} else {
					back = lines
				}
			}
			signTextReceipt(p, at, seq, front, back, tc.wax)
			// An accepted write has consumed the editor for either side.
			submitSignLines(p, at, !tc.writeFront, [4]string{"replay"}, seq+50)
			signTextReceipt(p, at, seq+50, front, back, tc.wax)
		}
	})
}

// Moving while the world is frozen keeps the editor open. On a level tick the
// player's interaction range, mode bonus and eye position all count.
func TestSignEditRangeWireParity(t *testing.T) {
	runMobAirProbe(t, "SignRange", func(p *mobAirProbe) {
		p.command("clear @s")
		var seq int32
		pos := [3]int32{8, -60, 0}
		for _, mode := range []string{"creative", "survival"} {
			p.command("gamemode " + mode)
			for _, tc := range []struct {
				z                  float64
				step, back         bool
				reach              int
				creative, survival bool
			}{
				{10.5, false, false, 0, true, true},
				{18.5, false, false, 0, true, true},
				{18.5, false, true, 0, true, true},
				{10.5, true, false, 0, false, false},
				{10.5, true, true, 0, false, false},
				{9.4, true, true, 0, true, true},
				{9.5, true, true, 0, true, false},
				{9.97, true, false, 0, true, false},
				{9.98, true, false, 0, false, false},
				{8.5, true, false, 0, true, true},
				{7, true, false, 1, false, false},
				{5.9, true, false, 1, true, true},
				{5.99, true, false, 1, true, false},
				{12.5, true, false, 15, true, true},
				{18.5, true, false, 15, true, true},
			} {
				p.command("tp @s 8.5 -60 2.5 0 0")
				if tc.reach != 0 {
					p.command(fmt.Sprintf("attribute @s minecraft:block_interaction_range base set %d", tc.reach))
				}
				p.command("setblock 8 -60 0 air")
				p.command("setblock 8 -60 0 minecraft:oak_sign[rotation=0] strict")
				seq++
				expectSignClick(p, 8, -60, 0, 0, 1, seq, pos, '1')
				p.command(fmt.Sprintf("tp @s 8.5 -60 %.5f 0 0", tc.z))
				if tc.step {
					p.stepWatching(1, func(conformance.Packet) {})
				}
				if tc.back {
					p.command("tp @s 8.5 -60 2.5 0 0")
				}

				lines := [4]string{"range", "", "b", "c"}
				submitSignLines(p, pos, true, lines, seq)
				accepted := tc.creative
				if mode == "survival" {
					accepted = tc.survival
				}
				if !accepted {
					lines = [4]string{}
				}
				signTextReceipt(p, pos, seq+300, lines, [4]string{}, false)
				if tc.reach != 0 {
					p.command("attribute @s minecraft:block_interaction_range base reset")
				}
			}
		}
	})
}
