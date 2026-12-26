//go:build blackbox

package blackbox

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestCreativeBundleTemplatesParity(t *testing.T) {
	runEntityReach(t, "CarryCreative", func(m *entityReachProbe) {
		t := m.t
		enableInventoryClock(m)
		sum := sha256.New()
		for _, name := range []string{"bundle", "gray_bundle", "stone"} {
			// An empty string is a removal, 00 is an explicit empty list.
			for i, encoded := range []string{
				"",
				"00",
				"0193040101004c01056c6576656c023135",
				"01830b0101004c00",
				"01010100014c",
				"0101010000",
				"02370100009c07010000",
				"0201010000fb08030000",
				"0101020000",
				"0101400000",
				"01c707010000",
				"01820b0100014c",
				"01820b0101004d00",
				"01830b0100014d",
				"01db020101004a049e089e089e089e08",
				"01e90a0101004b00",
				"01010101004c020171036f6e6501610374776f",
				"01a9080101003201820b0101004c010b686f6e65795f6c6576656c0130",
				"01e7020101004b08000000000000000101010000",
				"01014601000155",
				"010101020006080003546167000a030001610000000100",
				"01820b0103004d004c010b686f6e65795f6c6576656c013306080003546167",
				"01010101003200",
				"01a908010000",
				"01e104010000",
				"02810b40000001020000",
				"020101000001030000",
				"01aa0801010032020101000056010000",
			} {
				m.command("clear @s")
				body, err := hex.DecodeString(encoded)
				if err != nil {
					t.Fatal(err)
				}
				var p protocol.Buffer
				p.Short(36)
				p.VarInt(1)
				p.VarInt(world.ItemIDs[name])
				if encoded == "" {
					p.VarInt(0)
					p.VarInt(1)
					p.VarInt(50)
				} else {
					p.VarInt(1)
					p.VarInt(0)
					p.VarInt(50)
					p.VarInt(int32(len(body)))
					p.Raw(body)
				}
				watch := func(q conformance.Packet) {
					switch q.ID {
					case server.IDPlaySetHeldItemCB, server.IDPlayContainerSlot, server.IDPlayContainerContent, server.IDPlaySetCursorItem, server.IDPlaySetPlayerInventory, server.IDPlayDisconnect:
						t.Fatalf("unexpected packet after edit %d %x %x", i, q.ID, q.Data)
					}
				}
				sendChatWirePacket(t, m.client, server.IDPlayCreativeSlotSB, p.Bytes())
				waitInventoryFrames(m, watch)
				after := m.query(m.client.EntityID, watch)
				if after["SelectedItemSlot"] != int32(0) {
					t.Fatalf("edit %d changed selected slot", i)
				}
				fmt.Fprintf(sum, "%s\t%s\t%v\n", name, encoded, after["Inventory"])
			}
		}
		if got := fmt.Sprintf("%x", sum.Sum(nil)); got != "23f62fdd5084a19ef72c70213e3b91310245d22986302cb4f7c35ab5e0043032" {
			t.Fatalf("bundle template inventories %s", got)
		}
	})
}
