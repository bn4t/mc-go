package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestPickBlockEntityDataWireParity(t *testing.T) {
	const name = "PickBlockData"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "3", "simulation-distance": "3"},
		map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			capturePlayCommand(t, peer, "gamemode creative")
			capturePlayCommand(t, peer, "setblock 1 69 0 stone")
			capturePlayCommand(t, peer, "setblock 2 69 0 stone")
			capturePlayCommand(t, peer, "setblock 1 70 0 oak_sign")
			capturePlayCommand(t, peer, `data merge block 1 70 0 {front_text:{messages:["pick wire","","",""],color:"blue",has_glowing_text:1b},is_waxed:1b}`)
			capturePlayCommand(t, peer, "tp @s 0.5 70 0.5", server.IDPlaySyncPos)
			capturePlayCommand(t, peer, "clear @s", server.IDPlayContainerSlot)
			item, _ := world.ItemID("oak_sign")
			pick := func(flag byte, selected byte) []byte {
				t.Helper()
				var request protocol.Buffer
				request.Position(1, 70, 0)
				request.Byte(flag)
				sendChatWirePacket(t, peer, server.IDPlayPickItemFromBlockSB, request.Bytes())
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				held, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == server.IDPlaySetHeldItemCB })
				if err != nil || !bytes.Equal(held.Data, []byte{selected}) {
					t.Fatalf("pick with flag %x: held body %x, want %x: %v", flag, held.Data, selected, err)
				}
				slot, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == server.IDPlayContainerSlot })
				if err != nil {
					t.Fatal(err)
				}
				r := protocol.NewPacketReader(slot.Data)
				window, e1 := r.VarInt()
				_, e2 := r.VarInt()
				slotIndex, e3 := r.Short()
				count, e4 := r.VarInt()
				id, e5 := r.VarInt()
				if e1 != nil || e2 != nil || e3 != nil || e4 != nil || e5 != nil ||
					window != 0 || slotIndex != 36+int16(selected) || count != 1 || id != item {
					t.Fatalf("unexpected sign slot packet %x for selection %d", slot.Data, selected)
				}
				return slot.Data[len(slot.Data)-r.Remaining():]
			}
			if plain := pick(0, 0); !bytes.Equal(plain, []byte{0, 0}) {
				t.Fatalf("plain sign component header = %x, want 0000", plain)
			}
			patch := pick(0xff, 1)
			r := protocol.NewPacketReader(patch)
			added, e1 := r.VarInt()
			removed, e2 := r.VarInt()
			component, e3 := r.VarInt()
			payload := patch[len(patch)-r.Remaining():]
			kind, e4 := r.VarInt()
			value, e5 := r.UnnamedTag()
			data, _ := value.(map[string]any)
			want := map[string]any{
				"front_text": map[string]any{"color": "blue", "has_glowing_text": int8(1), "messages": nbt.List{Elem: nbt.TagString, Items: []any{"pick wire", "", "", ""}}},
				"back_text":  map[string]any{"color": "black", "has_glowing_text": int8(0), "messages": nbt.List{Elem: nbt.TagString, Items: []any{"", "", "", ""}}},
				"is_waxed":   int8(1),
			}
			if e1 != nil || e2 != nil || e3 != nil || e4 != nil || e5 != nil || r.Remaining() != 0 ||
				added != 1 || removed != 0 || component != 60 || kind != 7 || !reflect.DeepEqual(data, want) {
				t.Fatalf("sign component added=%d removed=%d type=%d kind=%d NBT %#v errors %v %v %v %v %v",
					added, removed, component, kind, value, e1, e2, e3, e4, e5)
			}
			capturePlayCommand(t, peer, "clear @s", server.IDPlayContainerSlot)
			var creative protocol.Buffer
			creative.Short(37)
			creative.VarInt(1)
			creative.VarInt(item)
			creative.VarInt(1)
			creative.VarInt(0)
			creative.VarInt(component)
			creative.VarInt(int32(len(payload)))
			creative.Raw(payload)
			sendChatWirePacket(t, peer, server.IDPlayCreativeSlotSB, creative.Bytes())
			var use protocol.Buffer
			use.VarInt(0)
			use.Position(2, 69, 0)
			use.VarInt(1)
			use.Float(0.5)
			use.Float(1)
			use.Float(0.5)
			use.Bool(false)
			use.Bool(false)
			use.VarInt(1)
			sendChatWirePacket(t, peer, server.IDPlayUseItemOnSB, use.Bytes())
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			packet, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
				if p.ID != server.IDPlayBlockEntityData {
					return false
				}
				r := protocol.NewPacketReader(p.Data)
				x, y, z, err := r.Position()
				return err == nil && x == 2 && y == 70 && z == 0
			})
			if err != nil {
				t.Fatalf("placing the imported picked sign: %v", err)
			}
			r = protocol.NewPacketReader(packet.Data)
			_, _, _, _ = r.Position()
			kind, e1 = r.VarInt()
			value, e2 = r.UnnamedTag()
			if e1 != nil || e2 != nil || kind != 7 || r.Remaining() != 0 || !reflect.DeepEqual(value, want) {
				t.Fatalf("placed sign kind=%d NBT %#v errors %v %v", kind, value, e1, e2)
			}
		})
	}
}

// Oracle: official 26.2 SHA-1 823e2250d24b3ddac457a60c92a6a941943fcd6a,
// wire observation and Temurin 25.0.5 javap facts from
// ServerGamePacketListenerImpl.tryPickItem and Inventory pick helpers.
func TestPickBlockInventoryParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor("P")}, nil)
	defer targets.cleanup()
	run := func(name, addr string) []float64 {
		c, pr, pw := joinPlayBlackbox(t, addr, "P")
		defer c.Close()
		awaitPlayReadyBlackbox(t, name, c, pr, pw)
		sink := newChatSinkResolvedTP(pr, pw)
		serial := 0
		command := func(cmd string) {
			sendCommand(t, pw, cmd)
			serial++
			marker := fmt.Sprintf("PICK_BARRIER_%d", serial)
			sendCommand(t, pw, "say "+marker)
			waitForExactSayBB(t, sink, marker, 30*time.Second)
		}
		command("tick freeze")
		command("tp @s 0.5 70 0.5")
		command("setblock 1 70 0 stone")
		command("clear @s")
		command("gamemode creative")
		pick := func(hotbar, count int32) {
			var b protocol.Buffer
			b.Position(1, 70, 0)
			b.Bool(false)
			if err := pw.WritePacket(server.IDPlayPickItemFromBlockSB, b.Bytes()); err != nil {
				t.Fatal(err)
			}
			inventoryPrefix := fmt.Sprintf("%#x:", server.IDPlaySetPlayerInventory)
			slotPrefix := fmt.Sprintf("%#x:", server.IDPlayContainerSlot)
			deadline := time.Now().Add(15 * time.Second)
			for time.Now().Before(deadline) {
				for _, line := range sink.take() {
					var r *protocol.PacketReader
					if raw, ok := strings.CutPrefix(line, inventoryPrefix); ok {
						r = protocol.NewPacketReader([]byte(raw))
						if slot, err := r.VarInt(); err != nil || slot != hotbar {
							continue
						}
					} else if raw, ok := strings.CutPrefix(line, slotPrefix); ok {
						r = protocol.NewPacketReader([]byte(raw))
						window, windowErr := r.VarInt()
						_, stateErr := r.VarInt()
						slot, slotErr := r.Short()
						if windowErr != nil || stateErr != nil || slotErr != nil || window != 0 || int32(slot) != 36+hotbar {
							continue
						}
					} else {
						continue
					}
					if stack, err := readSlotBB(r); err == nil && stack.ID == server.ItemStone && stack.Count == count {
						return
					}
				}
				time.Sleep(20 * time.Millisecond)
			}
			t.Fatalf("%s: pick receipt missing stone %d in hotbar slot %d: %s", name, count, hotbar, sink.health())
		}
		get := func(path string) float64 {
			serial++
			marker := fmt.Sprintf("PICK_QUERY_%d", serial)
			sendCommand(t, pw, "data get entity @s "+path)
			sendCommand(t, pw, "say "+marker)
			for _, line := range waitForExactSayBB(t, sink, marker, 15*time.Second) {
				if i := strings.Index(line, "data.entity.query"); i >= 0 {
					return lastNumber(line[:i])
				}
			}
			t.Fatalf("no query reply for %s", path)
			return -1
		}

		pick(0, 1)
		out := []float64{get("SelectedItem.count"), get("SelectedItemSlot")}
		// The first main-inventory slot was skipped by the old offset search.
		command("clear @s")
		command("item replace entity @s inventory.0 with stone 17")
		command("item replace entity @s hotbar.0 with dirt 3")
		command("gamemode survival")
		pick(1, 17)
		out = append(out, get("SelectedItem.count"), get("SelectedItemSlot"))
		// A matching stack with a name must not satisfy a plain pick result.
		command("clear @s")
		command("gamemode creative")
		command(`item replace entity @s hotbar.0 with stone[custom_name='"Named"'] 9`)
		pick(1, 1)
		out = append(out, get("SelectedItem.count"), get("SelectedItemSlot"))
		return out
	}
	want := run("vanilla", targets.vanilla)
	t.Logf("vanilla %v", want)
	got := run("mc-go", targets.mcgo)
	if !reflect.DeepEqual(want, got) {
		t.Fatalf("vanilla %v; mc-go %v", want, got)
	}
	if !reflect.DeepEqual(want, []float64{1, 0, 17, 1, 1, 1}) {
		t.Fatalf("unexpected measured picks: %v", want)
	}
}
