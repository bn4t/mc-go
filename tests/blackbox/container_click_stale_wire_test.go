package blackbox

import (
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestStaleContainerClickWireParity(t *testing.T) {
	const name = "StaleClickWire"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			d := newClickDriverOn(t, target.addr, name, "minecraft:chest", 2, [][2]string{{"hotbar.0", "minecraft:stone 5"}}, nil)
			item := stackKey(server.ItemStack{ID: world.ItemIDs["stone"], Count: 5})
			if d.snap.menu[54] != item || d.snap.carried != "-" {
				t.Fatalf("invalid pickup precondition: slot %q carried %q", d.snap.menu[54], d.snap.carried)
			}
			state := d.state
			var body protocol.Buffer
			body.VarInt(d.win)
			body.VarInt(d.state + 1000)
			body.Short(54)
			body.Byte(0)
			body.VarInt(0)
			body.VarInt(0)
			body.Bool(false)
			if err := d.pw.WritePacket(server.IDPlayClickContainerSB, body.Bytes()); err != nil {
				t.Fatal(err)
			}
			deadline := time.Now().Add(15 * time.Second)
			for time.Now().Before(deadline) {
				for _, p := range d.sink.take() {
					if p.id == server.IDPlayContainerSlot || p.id == server.IDPlaySetCarriedItem {
						t.Fatalf("received inventory delta %#x before the stale-click snapshot", p.id)
					}
					if p.id != server.IDPlayContainerContent {
						continue
					}
					r := protocol.NewPacketReader(p.data)
					window, err := r.VarInt()
					if err != nil || window != d.win {
						continue
					}
					gotState, err := r.VarInt()
					if err != nil || gotState != (state+1)&32767 {
						t.Fatalf("resync state ID %d, prior %d, decode error %v", gotState, state, err)
					}
					d.foldPkts([]usePkt{p})
					if d.snap.menu[54] != "-" || d.snap.carried != item {
						t.Fatalf("stale click resync: slot %q carried %q, want empty slot and %q on cursor", d.snap.menu[54], d.snap.carried, item)
					}
					return
				}
				time.Sleep(15 * time.Millisecond)
			}
			t.Fatal("no container content after stale click")
		})
	}
}
