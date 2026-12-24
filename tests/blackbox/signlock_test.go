package blackbox

import (
	"bytes"
	"fmt"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Check each exchange on live clients. The scoreboard provides player
// frames even when a refused interaction produces no sign packets.
func TestSignEditorLockParity(t *testing.T) {
	const name = "SignLock"
	targets := requireBlackboxFiles(t, map[string]string{"command-spam-threshold-seconds": "0", "view-distance": "4"}, map[string]string{"ops.json": opsJSONFor(name, name+"B", name+"C")}, func(s *server.Server) { s.ViewDistance = 4 })
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			a := joinThrowLane(t, host.addr, name)
			b := joinThrowLane(t, host.addr, name+"B")
			c := joinThrowLane(t, host.addr, name+"C")
			// Say barriers are visible to the other players as well.
			b.seq, c.seq = 1000, 2000
			move := func(l *throwLane, x int) {
				t.Helper()
				sendCommand(t, l.pw, fmt.Sprintf("tp @s %d.5 -60 3.5 180 10", x))
				l.after(5)
				if l.pos != [3]float64{float64(x) + .5, -60, 3.5} || !l.loaded[[2]int32{int32(x >> 4), 0}] {
					t.Fatalf("%s position %v or missing column %d", l.name, l.pos, x>>4)
				}
			}
			// Each sign is placed by someone in its loaded column.
			setup := func(l *throwLane, x int) {
				t.Helper()
				sendCommand(t, l.pw, "gamemode creative")
				move(l, x)
				sendCommand(t, l.pw, fmt.Sprintf("setblock %d -60 0 oak_sign[rotation=0]", x))
				marker := fmt.Sprintf("ReadySign%dX", x)
				sendCommand(t, l.pw, fmt.Sprintf("execute if block %d -60 0 minecraft:oak_sign[rotation=0] run say %s", x, marker))
				var lines []string
				for _, e := range l.after(5) {
					if e.kind == "chat" {
						lines = append(lines, fmt.Sprintf("%#x:%s", e.data, e.chat))
					}
				}
				if !structureSaidBB(lines, marker) {
					t.Fatalf("missing sign %d", x)
				}
			}
			setup(a, 8)
			setup(b, 32)
			setup(c, 56)
			move(b, 8)
			a.after(3)
			c.after(3)
			var seq int32
			click := func(l *throwLane, x int32, item string, allowed bool) {
				t.Helper()
				if item == "" {
					sendCommand(t, l.pw, "clear @s")
					l.after(2)
				} else {
					sendCommand(t, l.pw, "item replace entity @s hotbar.0 with "+item)
					l.await(3, item, 1)
				}
				seq++
				var use protocol.Buffer
				use.VarInt(0)
				use.Position(x, -60, 0)
				use.VarInt(3)
				use.Float(.5)
				use.Float(.5)
				use.Float(.5)
				use.Bool(false)
				use.Bool(false)
				use.VarInt(seq)
				var want protocol.Buffer
				want.Position(x, -60, 0)
				want.Bool(true)
				var opens int
				l.observe = func(p protocol.Packet) {
					switch p.ID {
					case server.IDPlayOpenSignEditor:
						if !bytes.Equal(p.Data, want.Bytes()) {
							t.Fatalf("%s click %d: editor %x", l.name, seq, p.Data)
						}
						opens++
					case server.IDPlayBlockEntityData:
						r := protocol.NewPacketReader(p.Data)
						xx, yy, zz, err := r.Position()
						if err != nil || xx == x && yy == -60 && zz == 0 {
							t.Fatalf("%s click %d changed sign: %x", l.name, seq, p.Data)
						}
					}
				}
				if err := l.pw.WritePacket(server.IDPlayUseItemOnSB, use.Bytes()); err != nil {
					t.Fatal(err)
				}
				events := l.after(4)
				l.observe = nil
				seen := false
				for _, e := range events {
					if e.kind == "ack" && e.b0 == seq {
						seen = true
					}
				}
				if !seen || opens > 1 || (opens == 1) != allowed {
					t.Fatalf("%s click %d sign %d held %q: ack=%t editors=%d want open=%t", l.name, seq, x, item, seen, opens, allowed)
				}
			}
			// Both clients must see the write before the next use. Inspect
			// the block entity packet on each connection, including the dye.
			write := func(holder, other *throwLane, line string) {
				t.Helper()
				signUpdate(t, holder.pw, [3]int{8, -60, 0}, true, [4]string{line, "", "", ""})
				for _, l := range []*throwLane{holder, other} {
					var updates int
					l.observe = func(p protocol.Packet) {
						if p.ID != server.IDPlayBlockEntityData {
							return
						}
						r := protocol.NewPacketReader(p.Data)
						x, y, z, err := r.Position()
						if err != nil {
							t.Fatal(err)
						}
						if x != 8 || y != -60 || z != 0 {
							return
						}
						typ, e := r.VarInt()
						raw, f := r.UnnamedTag()
						data, _ := raw.(map[string]any)
						side, _ := data["front_text"].(map[string]any)
						messages, _ := side["messages"].(nbt.List)
						if e != nil || f != nil || typ != 7 || r.Remaining() != 0 || side["color"] != "black" || len(messages.Items) != 4 || messages.Items[0] != line {
							t.Fatalf("%s expected %s, got type %d %#v", l.name, line, typ, data)
						}
						updates++
					}
					l.after(5)
					l.observe = nil
					if updates != 1 {
						t.Fatalf("%s saw %d writes of %q", l.name, updates, line)
					}
				}
			}
			click(a, 8, "", true)
			click(b, 8, "", false)
			move(b, 32)
			click(b, 32, "", true)
			move(b, 8)
			click(b, 8, "red_dye", false)
			write(a, b, "hi")
			click(b, 8, "", true)
			click(a, 8, "", false)
			write(b, a, "b")
			click(a, 8, "", true)
			click(a, 8, "", true)
			move(a, 13)
			click(b, 8, "", false)
			move(a, 20)
			click(b, 8, "", true)
			move(a, 8)
			click(a, 8, "", false)
			move(a, 56)
			click(a, 56, "", true)
			c.after(4)
			if err := a.c.Close(); err != nil {
				t.Fatal(err)
			}
			assertRemoved(t, "departed editor", c.after(6), a.player)
			click(c, 56, "", true)
		})
	}
}
