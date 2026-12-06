package blackbox

import (
	"bytes"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestItemSwingAnimationWireParity(t *testing.T) {
	const name = "SwingComponent"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	samples := []struct {
		item string
		body []byte
	}{
		{`stick[minecraft:swing_animation={type:"stab",duration:132}]`, []byte{1, 0xce, 7, 1, 0, 40, 2, 0x84, 1}},
		{`stick[minecraft:swing_animation={}]`, []byte{1, 0xce, 7, 0, 0}},
		{`stick[minecraft:swing_animation={type:"none",duration:1}]`, []byte{1, 0xce, 7, 1, 0, 40, 0, 1}},
		{`wooden_spear[!minecraft:swing_animation]`, []byte{1, 0xae, 0x0a, 0, 1, 40}},
		{"wooden_spear", []byte{1, 0xae, 0x0a, 0, 0}},
	}
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			for _, sample := range samples {
				cmd := "item replace entity @s hotbar.0 with minecraft:" + sample.item
				var found bool
				for _, p := range capturePlayCommand(t, peer, cmd, server.IDPlayContainerSlot) {
					if p.ID != server.IDPlayContainerSlot {
						continue
					}
					r := protocol.NewPacketReader(p.Data)
					window, wErr := r.VarInt()
					_, stateErr := r.VarInt()
					slot, sErr := r.Short()
					if wErr != nil || stateErr != nil || sErr != nil || window != 0 || slot != 36 {
						continue
					}
					body, err := r.Read(r.Remaining())
					if err != nil || !bytes.Equal(body, sample.body) {
						t.Fatalf("%s slot payload %x, want %x: %v", sample.item, body, sample.body, err)
					}
					found = true
				}
				if !found {
					t.Fatalf("%s missing the selected slot", sample.item)
				}
			}
		})
	}
}
