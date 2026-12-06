package blackbox

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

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
