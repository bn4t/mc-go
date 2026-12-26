//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// These commands fit the editor and entity metadata. Only their NBT
// string representations exceed the modified UTF-8 length limit.
func TestCommandEditorOverflowParity(t *testing.T) {
	goWorld := filepath.Join(t.TempDir(), "world")
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor("LargeCommand")}, func(s *server.Server) {
		s.WorldDir = goWorld
		s.SetOpLevel("LargeCommand", 4)
	})
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			c := compactSaveOpen(t, ctx, host.addr, 776, "LargeCommand")
			placeNoteUsePlayer(t, ctx, c, [3]float64{0.5, -60, 0.5})
			m := &entityReachProbe{movingBorderDriver: &movingBorderDriver{t: t, client: c, ctx: ctx}}
			movingBorderReply(t, m.command("tick freeze"), "commands.tick.status.frozen")
			enableInventoryClock(m)
			pos := [3]int32{12, -60, 10}
			m.command(`setblock 12 -60 10 command_block{Command:"seed"}`)
			if tag := editorBlockTag(m, pos, nil); tag["Command"] != "seed" {
				t.Fatal("missing seed")
			}
			id, _ := m.targetAt("command_block_minecart", 10.5, -58)
			waitInventoryFrames(m, func(conformance.Packet) {})
			checkSilent := func() {
				t.Helper()
				var q protocol.Buffer
				m.tx++
				q.VarInt(m.tx)
				q.Position(pos[0], pos[1], pos[2])
				sendChatWirePacket(t, c, server.IDPlayBlockEntityTagQuerySB, q.Bytes())
				m.requestQuery(id)
				editorReceipt(t, c, func(p conformance.Packet) {
					if p.ID == server.IDPlayTagQueryCB {
						t.Fatal("received tag for unencodable command")
					}
				})
			}
			for i, row := range []struct{ command, preview string }{
				{strings.Repeat("漢", 21845) + "A", "Command set: " + strings.Repeat("漢", 243)},
				{strings.Repeat("a", 242) + "💠" + strings.Repeat("漢", 21845), "Command set: " + strings.Repeat("a", 242) + "\xed\xa0\xbd"},
				{strings.Repeat("漢", 32767), "Command set: " + strings.Repeat("漢", 243)},
			} {
				var warning bytes.Buffer
				if err := nbt.WriteUnnamed(&warning, map[string]any{
					"color": "red", "translate": "multiplayer.message_not_delivered",
					"with": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"color": "yellow", "text": row.preview}}},
				}); err != nil {
					t.Fatal(err)
				}
				warning.WriteByte(0)
				for _, block := range []bool{true, false} {
					var replies, metadata [][]byte
					var states int
					watch := func(p conformance.Packet) {
						if p.ID == server.IDPlaySystemChatCB && !bytes.Contains(p.Data, []byte("scoreboard")) && !bytes.Contains(p.Data, []byte("shop-frame-")) {
							replies = append(replies, p.Data)
						}
						if data := commandCartMeta(t, p, id); data != nil {
							metadata = append(metadata, data)
						}
						states += len(appendNoteUseUpdate(t, nil, p, pos))
					}
					if block {
						sendChatWirePacket(t, c, server.IDPlaySetCommandBlockSB, commandBlockEditBody(pos, row.command, 2, 1))
					} else {
						sendChatWirePacket(t, c, server.IDPlaySetCommandMinecartSB, commandCartEditBody(id, row.command, 1))
					}
					editorReceipt(t, c, watch)
					waitInventoryFrames(m, watch)
					if len(replies) != 1 {
						t.Fatalf("case %d block %t received %d warnings", i, block, len(replies))
					}
					if !bytes.Equal(replies[0], warning.Bytes()) {
						t.Errorf("case %d block %t got warning %d bytes ending %x, want %d", i, block, len(replies[0]), replies[0][max(0, len(replies[0])-98):], warning.Len())
					}
					if block {
						if states != 1 || len(metadata) != 0 {
							t.Errorf("case %d block states=%d metadata=%d", i, states, len(metadata))
						}
					} else {
						var want protocol.Buffer
						want.Raw([]byte{13, 4})
						editorString(&want, row.command)
						want.Byte(255)
						if len(metadata) != 1 || !bytes.Equal(metadata[0], want.Bytes()) || states != 0 {
							t.Errorf("case %d cart metadata=%d states=%d", i, len(metadata), states)
						}
					}
				}
				checkSilent()
			}
			movingBorderReply(t, m.command("save-all flush"), "commands.save.success")
			root := goWorld
			if host.name == "vanilla" {
				root = filepath.Join(vanillaDirForDebug, "world")
			}
			fields := chunkBlockEntitiesByPos(t, root)[[3]int{12, -60, 10}]
			if fields["id"] != "minecraft:command_block" || fields["Command"] != "" || fields["TrackOutput"] != int8(1) {
				t.Fatal("bad command block on disk")
			}
			cols, err := world.LoadEntityRegionChunks(world.DimensionDir(root, "minecraft:overworld"))
			if err != nil {
				t.Fatal(err)
			}
			count := 0
			for _, tag := range cols[[2]int32{}] {
				if tag["id"] == "minecraft:command_block_minecart" {
					count++
					if tag["Command"] != "" || tag["TrackOutput"] != int8(1) {
						t.Fatal("bad command cart on disk")
					}
				}
			}
			if count != 1 {
				t.Fatalf("saved %d carts", count)
			}
			checkSilent()
			sendChatWirePacket(t, c, server.IDPlaySetCommandBlockSB, commandBlockEditBody(pos, "fixed", 2, 1))
			sendChatWirePacket(t, c, server.IDPlaySetCommandMinecartSB, commandCartEditBody(id, "fixed", 1))
			if editorBlockTag(m, pos, nil)["Command"] != "fixed" || m.query(id, nil)["Command"] != "fixed" {
				t.Fatal("edits did not recover")
			}
		})
	}
}
