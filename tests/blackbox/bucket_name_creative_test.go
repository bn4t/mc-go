//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// TestStructuredBucketCreativeEmptyListParity checks measured invalid lists,
// colors, fonts and flags, disconnection and retained inventory separately from commands.
func TestStructuredBucketCreativeEmptyListParity(t *testing.T) {
	names := []string{"NameAudit", "NameSlot0", "NameSlot1", "NameSlot2", "NameSlot3", "NameSlot4", "NameSlot5", "NameSlot6", "NameSlot7", "NameSlot8", "NameSlot9", "NameSlot10", "NameSlot11", "NameSlot12", "NameSlot13", "NameSlot14", "NameSlot15", "NameSlot16", "NameSlot17", "NameSlot18", "NameSlot19", "NameSlot20", "NameSlot21", "NameSlot22", "NameSlot23", "NameSlot24", "NameSlot25"}
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "creative"}, map[string]string{"ops.json": opsJSONFor(names...)}, func(s *server.Server) { s.GameMode = server.GameModeCreative })
	defer tg.cleanup()
	empty := nbt.List{Elem: nbt.TagEnd, Items: []any{}}
	invalid := map[string]any{"text": "Fin", "extra": empty}
	valid := map[string]any{"translate": "example.missing", "fallback": "Fin", "with": empty}
	cases := []struct {
		label      string
		name       any
		slot       int16
		survival   bool
		disconnect bool
		want       any
	}{
		{"invalid hotbar", invalid, 36, false, true, nil},
		{"empty translation arguments", valid, 36, false, false, map[string]any{"translate": "example.missing", "fallback": "Fin"}},
		{"invalid NBT separator", map[string]any{"nbt": "Health", "entity": "@s", "separator": map[string]any{"text": "Fin", "extra": empty}}, 36, false, false, map[string]any{"nbt": "Health", "entity": "@s"}},
		{"invalid survival", invalid, 36, true, false, nil},
		{"invalid result slot", invalid, 0, false, true, nil},
		{"valid survival", valid, 36, true, false, nil},
		{"valid result slot", valid, 0, false, false, nil},
		{"empty component", empty, 36, false, true, nil},
		{"empty component survival", empty, 36, true, false, nil},
		{"empty NBT separator", map[string]any{"nbt": "Health", "entity": "@s", "separator": empty}, 36, false, false, map[string]any{"nbt": "Health", "entity": "@s"}},
		{"invalid color", map[string]any{"text": "Fin", "color": "notacolor"}, 36, false, true, nil},
		{"invalid color survival", map[string]any{"text": "Fin", "color": "notacolor"}, 36, true, false, nil},
		{"valid color", map[string]any{"text": "Fin", "color": "#f"}, 36, false, false, map[string]any{"text": "Fin", "color": "#00000F"}},
		{"invalid color NBT separator", map[string]any{"nbt": "Health", "entity": "@s", "separator": map[string]any{"text": "Fin", "color": "notacolor"}}, 36, false, false, map[string]any{"nbt": "Health", "entity": "@s"}},
		{"invalid font", map[string]any{"text": "Fin", "font": "bad space"}, 36, false, true, nil},
		{"invalid font survival", map[string]any{"text": "Fin", "font": "bad space"}, 36, true, false, nil},
		{"empty font path", map[string]any{"text": "Fin", "font": ""}, 36, false, false, map[string]any{"text": "Fin", "font": "minecraft:"}},
		{"invalid font NBT separator", map[string]any{"nbt": "Health", "entity": "@s", "separator": map[string]any{"text": "Fin", "font": "bad space"}}, 36, false, false, map[string]any{"nbt": "Health", "entity": "@s"}},
		{"invalid flag", map[string]any{"text": "Fin", "bold": "true"}, 36, false, true, nil},
		{"invalid flag survival", map[string]any{"text": "Fin", "bold": "true"}, 36, true, false, nil},
		{"numeric flag", map[string]any{"text": "Fin", "bold": int16(2)}, 36, false, false, map[string]any{"text": "Fin", "bold": int8(1)}},
		{"invalid flag NBT separator", map[string]any{"nbt": "Health", "entity": "@s", "separator": map[string]any{"text": "Fin", "bold": "true"}}, 36, false, false, map[string]any{"nbt": "Health", "entity": "@s"}},
		{"invalid shadow", map[string]any{"text": "Fin", "shadow_color": "red"}, 36, false, true, nil},
		{"invalid shadow survival", map[string]any{"text": "Fin", "shadow_color": "red"}, 36, true, false, nil},
		{"mixed numeric shadow", map[string]any{"text": "Fin", "shadow_color": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"": float32(1)}, map[string]any{"": int32(0)}, map[string]any{"": float64(0)}, map[string]any{"": int8(1)}}}}, 36, false, false, map[string]any{"text": "Fin", "shadow_color": int32(-65536)}},
		{"invalid shadow NBT separator", map[string]any{"nbt": "Health", "entity": "@s", "separator": map[string]any{"text": "Fin", "shadow_color": "red"}}, 36, false, false, map[string]any{"nbt": "Health", "entity": "@s"}},
	}
	bucketID, _ := world.ItemID("cod_bucket")
	wantReason := map[string]any{"translate": "disconnect.genericReason", "with": nbt.List{Elem: nbt.TagString, Items: []any{"Internal Exception: io.netty.handler.codec.DecoderException: Failed to decode packet 'serverbound/minecraft:set_creative_mode_slot'"}}}
	for _, leg := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(leg.name, func(t *testing.T) {
			observer, opr, opw := joinPlayBlackbox(t, leg.addr, names[0])
			defer observer.Close()
			awaitPlayReadyBlackbox(t, leg.name, observer, opr, opw)
			audit := newChatSinkTP(opr, opw)
			for i, tc := range cases {
				t.Run(tc.label, func(t *testing.T) {
					player := names[i+1]
					c, pr, pw := joinPlayBlackbox(t, leg.addr, player)
					defer c.Close()
					awaitPlayReadyBlackbox(t, leg.name, c, pr, pw)
					sink := newChatSinkTP(pr, pw)
					sendCommand(t, pw, `item replace entity @s hotbar.0 with minecraft:stone 1`)
					mode := "creative"
					if tc.survival {
						mode = "survival"
						sendCommand(t, pw, "gamemode survival @s")
					}
					sendCommand(t, pw, fmt.Sprintf(`execute if entity @s[gamemode=%s,nbt={SelectedItem:{id:"minecraft:stone",count:1}}] run say NAME_SLOT_SEEDED`, mode))
					sendCommand(t, pw, "say NAME_SLOT_READY")
					if !structureSaidBB(waitForExactSayBB(t, sink, "NAME_SLOT_READY", 10*time.Second), "NAME_SLOT_SEEDED") {
						t.Fatal("mode or stone sentinel not established")
					}
					var payload, body protocol.Buffer
					if err := nbt.WriteUnnamed(&payload, tc.name); err != nil {
						t.Fatal(err)
					}
					body.Short(tc.slot)
					body.VarInt(1)
					body.VarInt(bucketID)
					body.VarInt(1)
					body.VarInt(0)
					body.VarInt(6)
					body.VarInt(int32(payload.Len()))
					body.Raw(payload.Bytes())
					if err := pw.WritePacket(server.IDPlayCreativeSlotSB, body.Bytes()); err != nil {
						t.Fatal(err)
					}
					if !tc.disconnect {
						var stats protocol.Buffer
						stats.VarInt(1)
						if err := pw.WritePacket(server.IDPlayClientStatusSB, stats.Bytes()); err != nil {
							t.Fatal(err)
						}
					}
					var lines []string
					receipt, closed := false, false
					deadline := time.Now().Add(10 * time.Second)
					for time.Now().Before(deadline) && !closed && (tc.disconnect || !receipt) {
						lines = append(lines, sink.take()...)
						for _, line := range lines {
							if strings.HasPrefix(line, fmt.Sprintf("%#x:", server.LatestVersion().IDs.PlayAwardStats)) {
								receipt = true
							}
						}
						sink.mu.Lock()
						closed = sink.err != nil
						sink.mu.Unlock()
						if !closed && (tc.disconnect || !receipt) {
							time.Sleep(20 * time.Millisecond)
						}
					}
					lines = append(lines, sink.take()...)
					if tc.disconnect {
						var reason any
						for _, line := range lines {
							if strings.HasPrefix(line, fmt.Sprintf("%#x:", server.IDPlayDisconnect)) {
								var err error
								reason, err = nbt.ReadUnnamed(bytes.NewReader([]byte(strings.TrimPrefix(line, fmt.Sprintf("%#x:", server.IDPlayDisconnect)))))
								if err != nil {
									t.Fatal(err)
								}
							}
						}
						if !closed || !reflect.DeepEqual(reason, wantReason) {
							t.Fatalf("disconnect reason=%#v closed=%t", reason, closed)
						}
						retired := false
						deadline = time.Now().Add(10 * time.Second)
						for attempt := 0; !retired && time.Now().Before(deadline); attempt++ {
							marker := fmt.Sprintf("NAME_RETIRED_%d_%d", i, attempt)
							end := fmt.Sprintf("NAME_RETIRE_END_%d_%d", i, attempt)
							sendCommand(t, opw, "execute unless entity @a[name="+player+"] run say "+marker)
							sendCommand(t, opw, "say "+end)
							retired = structureSaidBB(waitForExactSayBB(t, audit, end, 10*time.Second), marker)
						}
						if !retired {
							t.Fatal("disconnected player did not retire")
						}
						rejoined, rr, rw := joinPlayBlackbox(t, leg.addr, player)
						defer rejoined.Close()
						awaitPlayReadyBlackbox(t, leg.name, rejoined, rr, rw)
						check := newChatSinkTP(rr, rw)
						sendCommand(t, rw, `execute if entity @s[nbt={SelectedItem:{id:"minecraft:stone",count:1}}] run say NAME_SLOT_RETAINED`)
						sendCommand(t, rw, "say NAME_SLOT_REJOIN_END")
						if !structureSaidBB(waitForExactSayBB(t, check, "NAME_SLOT_REJOIN_END", 10*time.Second), "NAME_SLOT_RETAINED") {
							t.Error("disconnection changed the persisted sentinel")
						}
						return
					}
					if !receipt || closed {
						t.Fatalf("missing packet-owner receipt or closed connection: receipt=%t closed=%t", receipt, closed)
					}
					if tc.want == nil {
						sendCommand(t, pw, `execute if entity @s[nbt={SelectedItem:{id:"minecraft:stone",count:1}}] run say NAME_SLOT_RETAINED`)
						sendCommand(t, pw, "say NAME_SLOT_CHECK_END")
						if !structureSaidBB(waitForExactSayBB(t, sink, "NAME_SLOT_CHECK_END", 10*time.Second), "NAME_SLOT_RETAINED") {
							t.Error("ignored packet changed the sentinel")
						}
						return
					}
					sendCommand(t, pw, `item replace entity @s weapon.offhand from entity @s weapon.mainhand`)
					sendCommand(t, pw, "say NAME_SLOT_COPY_END")
					lines = waitForExactSayBB(t, sink, "NAME_SLOT_COPY_END", 10*time.Second)
					found := false
					deadline = time.Now().Add(10 * time.Second)
					for !found && time.Now().Before(deadline) {
						for _, line := range lines {
							if slot, ok, err := bucketNamePacket(line, 45, bucketID); err != nil {
								t.Fatal(err)
							} else if ok && slot.hasName && reflect.DeepEqual(slot.name, tc.want) {
								found = true
							}
						}
						if !found {
							time.Sleep(20 * time.Millisecond)
							lines = sink.take()
						}
					}
					if !found {
						t.Errorf("missing retained bucket name %#v", tc.want)
					}
				})
			}
		})
	}
}
