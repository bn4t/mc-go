//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"maps"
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
			movingBorderReply(t, capturePlayCommand(t, peer, "tp @s 8.5 -60 10.5"), "commands.teleport.success.location.single")
			if err := peer.Move(8.5, -60, 10.5, 180, 15, true); err != nil {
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
					openStyledContainer(t, peer, pos, int32(i+1), 2, title, map[int32]namedLootStack{0: {fixture.item, fixture.itemCount}})
					movingBorderReply(t, capturePlayCommand(t, peer, "setblock 8 -60 8 air"), "commands.setblock.success")
				}) {
					return
				}
			}
		})
	}
}

func TestStyledDoubleChestTitleParity(t *testing.T) {
	const actor = "NamedDouble"
	targets := requireBlackboxFiles(t,
		map[string]string{"view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(actor)},
		func(s *server.Server) { s.SetOpLevel(actor, 4) })
	defer targets.cleanup()

	firstTag, firstTitle := styledContainerFixtureName("Right half")
	secondTag, secondTitle := styledContainerFixtureName("Left half")
	cases := []struct {
		name        string
		right, left string
		title       any
	}{
		{"both-named", firstTag, secondTag, firstTitle},
		{"right-only", firstTag, "", firstTitle},
		{"left-only", "", secondTag, secondTitle},
		{"empty-right", `""`, secondTag, ""},
		{"unnamed", "", "", map[string]any{"translate": "container.chestDouble"}},
	}
	halves := []struct {
		x        int32
		side, id string
		count    int32
	}{
		{9, "right", "diamond", 3},
		{8, "left", "emerald", 2},
	}
	cargo := map[int32]namedLootStack{0: {"diamond", 3}, 27: {"emerald", 2}}
	for _, leg := range []struct{ name, addr string }{
		{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo},
	} {
		t.Run(leg.name, func(t *testing.T) {
			peer := openChatTestPeer(t, leg.addr, actor)
			defer peer.Close()
			movingBorderReply(t, capturePlayCommand(t, peer, "tp @s 9 -60 10.5"), "commands.teleport.success.location.single")
			if err := peer.Move(9, -60, 10.5, 180, 15, true); err != nil {
				t.Fatal(err)
			}
			var sequence int32
			for _, fixture := range cases {
				t.Run(fixture.name, func(t *testing.T) {
					names := []string{fixture.right, fixture.left}
					for i, half := range halves {
						tag := ""
						if names[i] != "" {
							tag = "CustomName:" + names[i] + ","
						}
						command := fmt.Sprintf(`setblock %d -60 8 minecraft:chest[facing=north,type=%s]{%sItems:[{Slot:0b,id:"minecraft:%s",count:%d}]} strict`,
							half.x, half.side, tag, half.id, half.count)
						movingBorderReply(t, capturePlayCommand(t, peer, command), "commands.setblock.success")
					}
					movingBorderReply(t, capturePlayCommand(t, peer,
						"execute if block 8 -60 8 minecraft:chest[facing=north,type=left] if block 9 -60 8 minecraft:chest[facing=north,type=right]"), "commands.execute.conditional.pass")
					for _, half := range halves {
						t.Run("open-"+half.side, func(t *testing.T) {
							sequence++
							openStyledContainer(t, peer, [3]int32{half.x, -60, 8}, sequence, 5, fixture.title, cargo)
						})
					}
					movingBorderReply(t, capturePlayCommand(t, peer, "fill 8 -60 8 9 -60 8 air"), "commands.fill.success")
				})
			}
		})
	}
}

func openStyledContainer(t *testing.T, peer *conformance.PlayClient, pos [3]int32, sequence, kind int32, title any, cargo map[int32]namedLootStack) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	var window int32
	var content bool
	wantSize := int32(63)
	if kind == 5 {
		wantSize = 90
	}
	observe := func(p conformance.Packet) {
		switch p.ID {
		case server.IDPlayOpenScreen:
			r := protocol.NewPacketReader(p.Data)
			id, idErr := r.VarInt()
			menu, menuErr := r.VarInt()
			tag, tagErr := r.Read(r.Remaining())
			got, decodeErr := nbt.ReadUnnamed(bytes.NewReader(tag))
			if idErr != nil || menuErr != nil || tagErr != nil || decodeErr != nil || id <= 0 || menu != kind {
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
			if stateErr != nil || countErr != nil || count != wantSize {
				t.Fatalf("container window %d slots=%d, want %d", id, count, wantSize)
			}
			actual := make(map[int32]namedLootStack, len(cargo))
			for i := int32(0); i < count; i++ {
				stack, err := readSlotBB(r)
				if err != nil {
					t.Fatalf("container window %d slot %d: %v", id, i, err)
				}
				if !stack.Empty() {
					name, ok := world.ItemName(stack.ID)
					if !ok {
						t.Fatalf("unknown item %d in slot %d", stack.ID, i)
					}
					actual[i] = namedLootStack{strings.TrimPrefix(name, "minecraft:"), stack.Count}
				}
			}
			cursor, err := readSlotBB(r)
			if err != nil || !cursor.Empty() || r.Remaining() != 0 || !maps.Equal(actual, cargo) {
				t.Fatalf("container window %d cargo=%v cursor=%v, want %v and an empty cursor, error=%v", id, actual, cursor, cargo, err)
			}
			content = true
		}
	}
	sendHeldNoteHeadUse(t, ctx, peer, pos, 3, [3]float32{.5, .5, 1}, sequence, observe)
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
