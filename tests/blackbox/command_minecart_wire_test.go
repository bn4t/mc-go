//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func commandCartEditBody(id int32, command string, track byte) []byte {
	var b protocol.Buffer
	b.VarInt(id)
	editorString(&b, command)
	b.Byte(track)
	return b.Bytes()
}

func TestCommandCartFramingParity(t *testing.T) {
	empty := commandCartEditBody(-1, "", 255)
	valid := commandCartEditBody(-2147483648, strings.Repeat("a", 32765)+"💠", 128)
	editorFrames(t, server.IDPlaySetCommandMinecartSB, "set_command_minecart", "ServerboundSetCommandMinecartPacket", []editorFrame{
		{"empty", nil, -1},
		{"short-id", []byte{128}, -1},
		{"overlong-id", []byte{128, 128, 128, 128, 128, 0, 0, 0}, -1},
		{"redundant-id", []byte{128, 128, 128, 128, 0, 0, 2}, 0},
		{"no-length", empty[:5], -1},
		{"negative-length", []byte{1, 255, 255, 255, 255, 15, 0}, -1},
		{"truncated-command", []byte{0, 3, 1, 1}, -1},
		{"no-flag", valid[:len(valid)-1], -1},
		{"limit", valid, 0},
		{"too-many-units", commandCartEditBody(-1, strings.Repeat("💠", 16384), 1), -1},
		{"byte-limit", commandCartEditBody(2147483647, strings.Repeat("漢", 32767), 1), 0},
		{"byte-limit-over", commandCartEditBody(2147483647, strings.Repeat("漢", 32767)+"!", 1), -1},
		{"trailing", append(empty, 0, 0), 2},
	})
}

func commandCartMeta(t *testing.T, p conformance.Packet, id int32) []byte {
	t.Helper()
	if p.ID != server.IDPlayEntityMetadata {
		return nil
	}
	r := protocol.NewPacketReader(p.Data)
	got, err := r.VarInt()
	if err != nil {
		t.Fatal(err)
	}
	if got != id {
		return nil
	}
	return p.Data[len(p.Data)-r.Remaining():]
}

func TestCommandCartPacketParity(t *testing.T) {
	runEntityReach(t, "CartControl", func(m *entityReachProbe) {
		t := m.t
		enableInventoryClock(m)
		id, sel := m.targetAt("command_block_minecart", 11.5, -58)
		m.command(`data merge entity ` + sel + ` {LastOutput:"first",LastExecution:12L,SuccessCount:7,Command:"say seed"}`)
		if got := m.query(id, nil); got["Command"] != "say seed" || got["LastOutput"] != "first" || got["SuccessCount"] != int32(0) {
			t.Fatalf("seed %v", got)
		}
		waitInventoryFrames(m, func(conformance.Packet) {})
		var replies commandEditorReplies
		var updates [][]byte
		watch := func(p conformance.Packet) {
			replies.observe(p)
			if data := commandCartMeta(t, p, id); data != nil {
				updates = append(updates, data)
			}
		}
		enabled := true
		for i, x := range []struct {
			flag                    byte
			wire, command           string
			last                    any
			changed, clear, enabled bool
		}{
			{255, "say next", "say next", "first", true, false, true},
			{1, "say next", "say next", "first", false, false, true},
			{0, "say quiet", "say quiet", nil, true, true, true},
			{128, "say quiet", "say quiet", "", false, false, true},
			{0, "", "", nil, true, false, true},
			{2, "", "", nil, false, false, true},
			{127, " ", " ", nil, true, false, true},
			{2, "repeat\u0000\n💠", "repeat\u0000\n💠", nil, true, false, true},
			{3, "\xff\xed\xa0\x80", "��", nil, true, false, true},
			{0, strings.Repeat("a", 32765) + "💠", strings.Repeat("a", 32765) + "💠", nil, true, false, true},
			{255, strings.Repeat("漢", 21845), strings.Repeat("漢", 21845), nil, true, false, true},
			{0, strings.Repeat("x", 32767), strings.Repeat("x", 32767), nil, true, false, true},
			{1, "end", "end", nil, true, false, true},
			{1, "disabled", "disabled", nil, false, false, false},
			{0, "", "", nil, false, false, false},
			{255, "end", "end", nil, false, false, true},
			{1, "again", "again", nil, true, false, true},
		} {
			if enabled != x.enabled {
				enabled = x.enabled
				m.command(fmt.Sprintf("gamerule command_blocks_work %t", enabled))
			}
			sendChatWirePacket(t, m.client, server.IDPlaySetCommandMinecartSB, commandCartEditBody(id, x.wire, x.flag))
			tag := m.query(id, watch)
			waitInventoryFrames(m, watch)
			cmd, _ := tag["Command"].(string)
			track := int8(0)
			if x.flag != 0 {
				track = 1
			}
			if cmd != x.command || tag["TrackOutput"] != track || tag["SuccessCount"] != int32(0) || tag["LastExecution"] != int64(12) || tag["LastOutput"] != x.last {
				t.Fatalf("edit %d got command length %d tracking %v count %v tick %v last %#v", i, len(cmd), tag["TrackOutput"], tag["SuccessCount"], tag["LastExecution"], tag["LastOutput"])
			}
			replies.success(t, x.command, x.enabled)
			if !x.changed {
				if len(updates) != 0 {
					t.Fatalf("edit %d emitted %d unexpected updates", i, len(updates))
				}
				continue
			}
			var want protocol.Buffer
			want.Raw([]byte{13, 4})
			editorString(&want, x.command)
			if x.clear {
				want.Raw([]byte{14, 5, 8, 0, 0})
			}
			want.Byte(255)
			if len(updates) != 1 || !bytes.Equal(updates[0], want.Bytes()) {
				t.Fatalf("edit %d got %d updates, want one of %d bytes", i, len(updates), want.Len())
			}
			updates = nil
		}
		// Each request targets the same live cart. The numbered tag response
		// checks normalization of every nonzero boolean byte separately.
		for i := range 256 {
			sendChatWirePacket(t, m.client, server.IDPlaySetCommandMinecartSB, commandCartEditBody(id, "", byte(i)))
			tag := m.query(id, watch)
			track := int8(1)
			if i == 0 {
				track = 0
			}
			if tag["Command"] != "" || tag["TrackOutput"] != track {
				t.Fatalf("flag %d stored %v", i, tag["TrackOutput"])
			}
		}
		waitInventoryFrames(m, watch)
		replies.check(t, "", "")
		if len(updates) != 1 || !bytes.Equal(updates[0], []byte{13, 4, 0, 255}) {
			t.Fatal("expected only the command clear")
		}
	})
}

// Admit the second viewer outside the arena. When it enters, the cart
// still displays the enabled edit, while its saved command has changed.
func TestCommandCartPairingParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor("CartOwner", "CartLate")}, nil)
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			c := compactSaveOpen(t, ctx, host.addr, 776, "CartOwner")
			placeNoteUsePlayer(t, ctx, c, [3]float64{512.5, -60, 0.5})
			m := &entityReachProbe{movingBorderDriver: &movingBorderDriver{t: t, client: c, ctx: ctx}}
			movingBorderReply(t, m.command("tick freeze"), "commands.tick.status.frozen")
			enableInventoryClock(m)
			id, _ := m.targetAt("command_block_minecart", 518.5, -58)
			command := strings.Repeat("漢", 21845)
			var replies commandEditorReplies
			edit := func(text string, enabled bool) {
				sendChatWirePacket(t, c, server.IDPlaySetCommandMinecartSB, commandCartEditBody(id, text, 1))
				if m.query(id, replies.observe)["Command"] != text {
					t.Fatal("edit not applied")
				}
				waitInventoryFrames(m, replies.observe)
				replies.success(t, text, enabled)
			}
			edit(command, true)
			m.command("gamerule command_blocks_work false")
			edit("hidden", false)
			late := compactSaveOpen(t, ctx, host.addr, 776, "CartLate")
			if err := late.Command("tp @s 513.5 -60 0.5"); err != nil {
				t.Fatal(err)
			}
			var spawned, metadata, position, column, resident bool
			var want protocol.Buffer
			want.Raw([]byte{4, 8, 1, 5, 8, 1, 13, 4})
			editorString(&want, command)
			want.Byte(255)
			watch := func(p conformance.Packet) {
				switch p.ID {
				case server.IDPlaySyncPos:
					x, y, z, ok := parseSyncPos(p.Data)
					if ok && x == 513.5 && y == -60 && z == 0.5 {
						position = true
					}
				case server.IDPlayChunkData:
					r := protocol.NewPacketReader(p.Data)
					x, a := r.Int()
					z, b := r.Int()
					if a != nil || b != nil {
						t.Fatal("invalid chunk")
					}
					if x == 32 && z == 0 {
						column = true
					}
				case server.IDPlayChunkBatchDone:
					if column {
						resident = true
					}
				}
				if p.ID == server.IDPlaySpawnEntity {
					eid, err := protocol.NewPacketReader(p.Data).VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if eid == id {
						spawned = true
					}
				}
				if p.ID == server.IDPlayDisconnect {
					t.Fatalf("late viewer disconnected: %x", p.Data)
				}
				data := commandCartMeta(t, p, id)
				if data == nil {
					return
				}
				if !spawned || !bytes.Equal(data, want.Bytes()) {
					t.Fatalf("spawned %t, got %d bytes starting %x want %d", spawned, len(data), data[:min(len(data), 29)], want.Len())
				}
				metadata = true
			}
			ready, stop := context.WithTimeout(ctx, 15*time.Second)
			defer stop()
			if _, err := late.WaitPacket(ready, func(p conformance.Packet) bool {
				watch(p)
				return position && resident
			}); err != nil {
				t.Fatalf("arrival position %t column %t, %v", position, resident, err)
			}
			// A completed destination batch can follow the teleport. Re-evaluate
			// tracking with real movement inside the column, retaining every packet.
			for i := 0; i == 0 || !metadata; i++ {
				if ready.Err() != nil {
					t.Fatalf("cart %d spawned %t, no pairing data", id, spawned)
				}
				if err := late.Move(513.5+0.125*float64(i%2), -60, 0.5, 0, 0, true); err != nil {
					t.Fatal(err)
				}
				editorReceipt(t, late, watch)
			}
			if m.query(id, nil)["Command"] != "hidden" {
				t.Fatal("pairing rewrote the command")
			}
		})
	}
}

func TestCommandCartPermissionParity(t *testing.T) {
	runEditorPermissions(t, func(m *entityReachProbe, actors []editorActor) {
		t := m.t
		id, _ := m.targetAt("command_block_minecart", 12.5, -58)
		other, _ := m.targetAt("minecart", 11.5, -58)
		text := ""
		apply := func(a editorActor, target int32, mode string, allowed bool) {
			t.Helper()
			value := a.name + " " + mode
			var replies commandEditorReplies
			sendChatWirePacket(t, a.client, server.IDPlaySetCommandMinecartSB, commandCartEditBody(target, value, 2))
			editorReceipt(t, a.client, replies.observe)
			tag := m.query(id, nil)
			switch {
			case !allowed:
				replies.check(t, "advMode.notAllowed", "")
			case target != id:
				replies.check(t, "", "")
			default:
				text = value
				replies.success(t, text, true)
			}
			if tag["Command"] != text {
				t.Fatalf("%s %s target %d got %v want %q", a.name, mode, target, tag["Command"], text)
			}
		}
		for _, a := range actors {
			for _, target := range []int32{id, other, a.client.EntityID, -1, 2147483647} {
				apply(a, target, "creative", a.level >= 2)
			}
		}
		for _, mode := range []string{"survival", "adventure", "spectator", "creative"} {
			movingBorderReply(t, m.command("gamemode "+mode), "commands.gamemode.success.self")
			noteUseCondition(t, m.movingBorderDriver, "if entity @s[gamemode="+mode+"]")
			apply(actors[0], id, mode, mode == "creative")
		}
	})
}
