//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func styledContainerFixtureName(label string) (string, map[string]any) {
	return fmt.Sprintf(`{text:%q,color:"gold",bold:1b,extra:[{text:" storage",italic:1b}]}`, label),
		map[string]any{
			"text": label, "color": "gold", "bold": int8(1),
			"extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": " storage", "italic": int8(1)}}},
		}
}

func TestStyledContainerMenuTitleParity(t *testing.T) {
	const actor = "NamedMenu"
	targets := requireBlackboxFiles(t,
		map[string]string{"view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(actor)},
		func(s *server.Server) { s.SetOpLevel(actor, 4) })
	defer targets.cleanup()
	pos := [3]int32{8, -60, 8}
	for _, leg := range []struct{ name, addr string }{
		{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo},
	} {
		t.Run(leg.name, func(t *testing.T) {
			peer := openChatTestPeer(t, leg.addr, actor)
			defer peer.Close()
			movingBorderReply(t, capturePlayCommand(t, peer, "tp @s 6.5 -60 8.5"), "commands.teleport.success.location.single")
			if err := peer.Move(6.5, -60, 8.5, -90, 15, true); err != nil {
				t.Fatal(err)
			}
			for i, fixture := range []struct {
				block     string
				named     bool
				item      string
				itemCount int32
			}{
				{"chest", true, "emerald", 2},
				{"barrel", true, "diamond", 3},
				{"barrel", false, "coal", 4},
			} {
				if !t.Run(fmt.Sprintf("%s-named-%t", fixture.block, fixture.named), func(t *testing.T) {
					nameField := ""
					var title any = map[string]any{"translate": "container." + fixture.block}
					if fixture.named {
						tag, styled := styledContainerFixtureName("Menu " + fixture.block)
						nameField = "CustomName:" + tag + ","
						title = styled
					}
					place := fmt.Sprintf(`setblock 8 -60 8 minecraft:%s{%sItems:[{Slot:0b,id:"minecraft:%s",count:%d}]}`,
						fixture.block, nameField, fixture.item, fixture.itemCount)
					movingBorderReply(t, capturePlayCommand(t, peer, place), "commands.setblock.success")
					openStyledContainer(t, peer, pos, int32(i+1), title, world.ItemIDs[fixture.item], fixture.itemCount)
					movingBorderReply(t, capturePlayCommand(t, peer, "setblock 8 -60 8 air"), "commands.setblock.success")
				}) {
					return
				}
			}
		})
	}
}

func openStyledContainer(t *testing.T, peer *conformance.PlayClient, pos [3]int32, sequence int32, title any, itemID, itemCount int32) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	var window int32
	var content bool
	observe := func(p conformance.Packet) {
		switch p.ID {
		case server.IDPlayOpenScreen:
			r := protocol.NewPacketReader(p.Data)
			id, idErr := r.VarInt()
			menu, menuErr := r.VarInt()
			tag, tagErr := r.Read(r.Remaining())
			got, decodeErr := nbt.ReadUnnamed(bytes.NewReader(tag))
			if idErr != nil || menuErr != nil || tagErr != nil || decodeErr != nil || id <= 0 || menu != 2 {
				t.Fatalf("invalid container screen id=%d menu=%d title=%#v", id, menu, got)
			}
			if !reflect.DeepEqual(got, title) {
				t.Errorf("container title = %#v, want %#v", got, title)
			}
			window = id
		case server.IDPlayContainerContent:
			r := protocol.NewPacketReader(p.Data)
			id, err := r.VarInt()
			if err != nil || window <= 0 || id != window {
				return
			}
			_, stateErr := r.VarInt()
			count, countErr := r.VarInt()
			slot, slotErr := readSlotBB(r)
			if stateErr != nil || countErr != nil || slotErr != nil || count != 63 || slot.ID != itemID || slot.Count != itemCount {
				t.Fatalf("container window %d slots=%d first=%+v, want 63 and item %d×%d", id, count, slot, itemID, itemCount)
			}
			content = true
		}
	}
	sendHeldNoteHeadUse(t, ctx, peer, pos, 4, [3]float32{0, .5, .5}, sequence, observe)
	if !content {
		if _, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
			observe(p)
			return content
		}); err != nil {
			t.Fatalf("container %v did not open and send contents: %v", pos, err)
		}
	}
	var close protocol.Buffer
	close.VarInt(window)
	sendChatWirePacket(t, peer, server.IDPlayCloseContainerSB, close.Bytes())
}
