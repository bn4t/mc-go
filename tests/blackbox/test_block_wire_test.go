//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func editTestBody(pos [3]int32, mode int32, message string) []byte {
	var b protocol.Buffer
	b.Position(pos[0], pos[1], pos[2])
	b.VarInt(mode)
	editorString(&b, message)
	return b.Bytes()
}

func TestTestBlockFramingParity(t *testing.T) {
	pos := [3]int32{-33554432, -2048, 33554431}
	base := editTestBody(pos, 3, "")
	msg := func(s string) []byte { return editTestBody(pos, -2147483648, s) }
	field := func(s ...byte) []byte { return append(bytes.Clone(base[:9]), s...) }
	mode := func(s ...byte) []byte { return append(bytes.Clone(base[:8]), s...) }
	ok := msg(strings.Repeat("a", 32765) + "💠")
	editorFrames(t, server.IDPlaySetTestBlockSB, "set_test_block", "ServerboundSetTestBlockPacket", []editorFrame{
		{"empty", nil, -1},
		{"packed", base[:7], -1},
		{"no-mode", base[:8], -1},
		{"short-mode", mode(0x80), -1},
		{"long-mode", mode(0x80, 0x80, 0x80, 0x80, 0x80, 0, 0), -1},
		{"redundant-mode", mode(0x81, 0x80, 0x80, 0x80, 0, 0), 0},
		{"no-length", base[:9], -1},
		{"negative-length", field(0xff, 0xff, 0xff, 0xff, 15), -1},
		{"unfinished-length", field(0x80), -1},
		{"long-length", field(0x80, 0x80, 0x80, 0x80, 0x80, 0), -1},
		{"redundant-length", field(0x81, 0x80, 0x80, 0x80, 0, 'X'), 0},
		{"short-body", field(2, 'X'), -1},
		{"limit", ok, 0},
		{"last-byte-missing", ok[:len(ok)-1], -1},
		{"ascii-over", msg(strings.Repeat("x", 32768)), -1},
		{"supplementary-over", msg(strings.Repeat("a", 32766) + "💠"), -1},
		{"byte-limit", msg(strings.Repeat("漢", 32767)), 0},
		{"byte-limit-over", msg(strings.Repeat("漢", 32767) + "x"), -1},
		{"trailing", append(ok, 0, 1, 2), 3},
	})
}

// A committed edit emits both packets even for a duplicate value. Keep
// all gameplay observations active through the subsequent player frames.
type testBlockOutput struct {
	pos     [3]int32
	packets []conformance.Packet
}

func (o *testBlockOutput) observer(t *testing.T) func(conformance.Packet) {
	return func(p conformance.Packet) {
		switch p.ID {
		case server.IDPlayBlockEntityData:
			x, y, z, err := protocol.NewPacketReader(p.Data).Position()
			if err != nil {
				t.Fatal(err)
			}
			if [3]int32{x, y, z} != o.pos {
				return
			}
		case server.IDPlayBlockUpdateCB, server.LatestVersion().IDs.PlaySectionBlocksUpdate:
			if len(appendNoteUseUpdate(t, nil, p, o.pos)) == 0 {
				return
			}
		default:
			return
		}
		o.packets = append(o.packets, p)
	}
}

func (o *testBlockOutput) check(m *entityReachProbe, mode, message string, changed bool) {
	t := m.t
	t.Helper()
	watch := o.observer(t)
	tag := editorBlockTag(m, o.pos, watch)
	waitInventoryFrames(m, watch)
	fields := map[string]any{"mode": mode, "powered": int8(1), "message": message}
	want := map[string]any{"mode": mode, "powered": int8(1), "message": message, "components": map[string]any{}}
	if !reflect.DeepEqual(tag, want) {
		msg, _ := tag["message"].(string)
		delete(tag, "message")
		t.Fatalf("tag %v and %d message bytes, want %s and %d bytes", tag, len(msg), mode, len(message))
	}
	pkts := o.packets
	o.packets = nil
	if !changed {
		if len(pkts) != 0 {
			t.Fatalf("silent edit produced %d packets", len(pkts))
		}
		return
	}
	if len(pkts) != 2 || pkts[0].ID != server.IDPlayBlockUpdateCB || pkts[1].ID != server.IDPlayBlockEntityData {
		t.Fatalf("%s edit produced %d packets without the expected state and data pair", mode, len(pkts))
	}
	var state, data protocol.Buffer
	state.Position(o.pos[0], o.pos[1], o.pos[2])
	state.VarInt(map[string]int32{"start": 21738, "log": 21739, "fail": 21740, "accept": 21741}[mode])
	data.Position(o.pos[0], o.pos[1], o.pos[2])
	data.VarInt(45)
	var value bytes.Buffer
	if err := nbt.WriteUnnamed(&value, fields); err != nil {
		t.Fatal(err)
	}
	data.Raw(value.Bytes())
	if !bytes.Equal(pkts[0].Data, state.Bytes()) || !bytes.Equal(pkts[1].Data, data.Bytes()) {
		t.Fatalf("%s state %x want %x, data %d bytes want %d", mode, pkts[0].Data, state.Bytes(), len(pkts[1].Data), len(data.Bytes()))
	}
}

func (o *testBlockOutput) place(m *entityReachProbe) {
	t := m.t
	t.Helper()
	if err := m.client.Command(fmt.Sprintf(`setblock %d %d %d test_block[mode=log]{mode:"log",message:"seed",powered:1b}`, o.pos[0], o.pos[1], o.pos[2])); err != nil {
		t.Fatal(err)
	}
	if err := compactSaveFence(m.ctx, m.client, "test-block-installed", o.observer(t)); err != nil {
		t.Fatal(err)
	}
	o.check(m, "log", "seed", true)
}

func TestTestBlockPacketParity(t *testing.T) {
	runEntityReach(t, "TBWire", func(m *entityReachProbe) {
		enableInventoryClock(m)
		// Same tracked column, well beyond creative interaction range.
		o := testBlockOutput{pos: [3]int32{14, -60, 13}}
		o.place(m)
		for _, x := range []struct {
			mode          int32
			message, want string
		}{
			{0, "", "start"},
			{1, "X", "log"},
			{1, "X", "log"},
			{2, " λ raw:[] ", "fail"},
			{3, "💠\n\tABC", "accept"},
			{0, "quote\"\\", "start"},
			{3, "plain", "accept"},
			{4, "upper", "start"},
			{127, "next", "start"},
			{-2147483648, "min", "start"},
			{-1, "negative", "start"},
			{2147483647, "max", "start"},
			{2, "\x00", "fail"},
			{1, strings.Repeat("a", 32765) + "💠", "log"},
			{0, strings.Repeat("x", 32767), "start"},
			{2, strings.Repeat("漢", 21845), "fail"},
		} {
			sendChatWirePacket(m.t, m.client, server.IDPlaySetTestBlockSB, editTestBody(o.pos, x.mode, x.message))
			o.check(m, x.want, x.message, true)
		}
		sendChatWirePacket(m.t, m.client, server.IDPlaySetTestBlockSB, editTestBody(o.pos, 3, "\xff\xed\xa0\x80X"))
		o.check(m, "accept", "��X", true)
	})
}

func TestTestBlockPermissionParity(t *testing.T) {
	runEditorPermissions(t, func(m *entityReachProbe, actors []editorActor) {
		t := m.t
		o := testBlockOutput{pos: [3]int32{12, -60, 10}}
		o.place(m)
		mode, message := "log", "seed"
		edit := func(a editorActor, gm string, accept bool) {
			text := a.name + "-" + gm
			sendChatWirePacket(t, a.client, server.IDPlaySetTestBlockSB, editTestBody(o.pos, 3, text))
			// Observe only the administrator's stream. Other actors may still
			// have the placement and earlier updates buffered.
			var watch func(conformance.Packet)
			if a.client == m.client {
				watch = o.observer(t)
			}
			editorReceipt(t, a.client, watch)
			if accept {
				mode, message = "accept", text
			}
			o.check(m, mode, message, accept)
		}
		for _, a := range actors {
			edit(a, "creative", a.level >= 2)
		}
		for _, gm := range []string{"survival", "adventure", "spectator", "creative"} {
			a := actors[0]
			movingBorderReply(t, m.command("gamemode "+gm), "commands.gamemode.success.self")
			noteUseCondition(t, m.movingBorderDriver, "if entity @s[gamemode="+gm+"]")
			edit(a, gm, gm == "creative")
		}
		for _, target := range []string{"air", "stone", "barrel"} {
			other := [3]int32{7, -60, 4}
			o2 := testBlockOutput{pos: other}
			m.command("setblock 7 -60 4 " + target)
			noteUseCondition(t, m.movingBorderDriver, "if block 7 -60 4 "+target)
			waitInventoryFrames(m, func(conformance.Packet) {})
			watch := o2.observer(t)
			sendChatWirePacket(t, m.client, server.IDPlaySetTestBlockSB, editTestBody(other, 2, "wrong target"))
			editorReceipt(t, m.client, watch)
			waitInventoryFrames(m, watch)
			if len(o2.packets) != 0 {
				t.Fatalf("editing %s emitted %d updates", target, len(o2.packets))
			}
			noteUseCondition(t, m.movingBorderDriver, "if block 7 -60 4 "+target)
			o.check(m, mode, message, false)
		}
	})
}

func TestTestBlockEncodingParity(t *testing.T) {
	goWorld := filepath.Join(t.TempDir(), "world")
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor("Oversize", "Viewer", "Remote")}, func(s *server.Server) {
		s.WorldDir = goWorld
		s.ViewDistance = 2
		s.SimulationDistance = 2
		for _, n := range []string{"Oversize", "Viewer", "Remote"} {
			s.SetOpLevel(n, 4)
		}
	})
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			join := func(name string, x float64) *entityReachProbe {
				c := compactSaveOpen(t, ctx, host.addr, 776, name)
				placeNoteUsePlayer(t, ctx, c, [3]float64{x, -60, 0.5})
				return &entityReachProbe{movingBorderDriver: &movingBorderDriver{t: t, ctx: ctx, client: c}}
			}
			m := join("Oversize", 0.5)
			movingBorderReply(t, m.command("tick freeze"), "commands.tick.status.frozen")
			enableInventoryClock(m)
			movingBorderReply(t, m.command("forceload add 0 0"), "commands.forceload.added.single")
			viewer := join("Viewer", 1.5)
			remote := join("Remote", 512.5)
			o := testBlockOutput{pos: [3]int32{5, -60, 3}}
			o.place(m)
			o.check(viewer, "log", "seed", true)
			o.check(remote, "log", "seed", false)
			// A legal editor string needs 65,536 bytes once encoded in NBT.
			sendChatWirePacket(t, m.client, server.IDPlaySetTestBlockSB, editTestBody(o.pos, 3, strings.Repeat("漢", 21845)+"A"))
			reject := func(a *entityReachProbe) {
				const packet = "block_entity_data"
				t.Helper()
				watch := o.observer(t)
				p, err := a.client.WaitPacket(ctx, func(p conformance.Packet) bool {
					watch(p)
					return p.ID == server.IDPlayDisconnect || p.ID == server.IDPlayTagQueryCB || p.ID == server.IDPlayBlockEntityData && len(o.packets) > 0
				})
				if err != nil || p.ID != server.IDPlayDisconnect {
					t.Fatalf("%s disconnect got %#x, %v", packet, p.ID, err)
				}
				assertPlayDecodeDetail(t, ctx, a.client, p, "Internal Exception: io.netty.handler.codec.EncoderException: Failed to encode packet 'clientbound/minecraft:"+packet+"'")
				var state protocol.Buffer
				state.Position(o.pos[0], o.pos[1], o.pos[2])
				state.VarInt(21741)
				if len(o.packets) != 1 || o.packets[0].ID != server.IDPlayBlockUpdateCB || !bytes.Equal(o.packets[0].Data, state.Bytes()) {
					t.Fatalf("expected only the updated state, got %d packets", len(o.packets))
				}
				o.packets = nil
			}
			reject(m)
			reject(viewer)
			editorReceipt(t, remote.client, o.observer(t))
			// Tag Query is skippable. The remote player retains a live session and
			// an absent reply before and after the separate region save.
			query := func(id int32) {
				t.Helper()
				var q protocol.Buffer
				q.VarInt(id)
				q.Position(o.pos[0], o.pos[1], o.pos[2])
				sendChatWirePacket(t, remote.client, server.IDPlayBlockEntityTagQuerySB, q.Bytes())
				watch := o.observer(t)
				editorReceipt(t, remote.client, func(p conformance.Packet) {
					watch(p)
					if p.ID == server.IDPlayTagQueryCB {
						t.Fatal("unexpected reply for oversized block tag")
					}
				})
				if len(o.packets) != 0 {
					t.Fatalf("remote received %d block changes", len(o.packets))
				}
			}
			query(1700)
			movingBorderReply(t, remote.command("save-all flush"), "commands.save.success")
			dir := goWorld
			if host.name == "vanilla" {
				dir = filepath.Join(vanillaDirForDebug, "world")
			}
			fields := chunkBlockEntitiesByPos(t, dir)[[3]int{5, -60, 3}]
			if fields["id"] != "minecraft:test_block" || fields["mode"] != "accept" || fields["powered"] != int8(1) || fields["message"] != "" {
				t.Fatalf("saved id=%v mode=%v powered=%v, want accept with empty message", fields["id"], fields["mode"], fields["powered"])
			}
			query(1701)
			// Repair the live value from outside the tracking radius.
			sendChatWirePacket(t, remote.client, server.IDPlaySetTestBlockSB, editTestBody(o.pos, 2, "fixed"))
			o.check(remote, "fail", "fixed", false)
		})
	}
}
