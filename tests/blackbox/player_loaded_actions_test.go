//go:build blackbox

package blackbox

import (
	"bytes"
	"reflect"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Player tag queries are handled in movement and action packet order.
func playerLoadQuery(t *testing.T, addr string, cl playSession, eid int32) func() map[string]any {
	var tx int32
	return func() map[string]any {
		t.Helper()
		tx++
		var query protocol.Buffer
		query.VarInt(tx)
		query.VarInt(eid)
		if err := cl.pw.WritePacket(server.IDPlayEntityTagQuerySB, query.Bytes()); err != nil {
			t.Fatal(err)
		}
		reply := readUntil(t, addr, cl, func(p protocol.Packet) bool {
			if p.ID == server.IDPlaySyncPos {
				t.Fatalf("unexpected sync %x", p.Data)
			}
			return p.ID == server.IDPlayTagQueryCB
		})
		buf := bytes.NewReader(reply.Data)
		got, err := protocol.ReadVarInt(buf)
		if err != nil || got != tx {
			t.Fatalf("transaction %d, want %d: %v", got, tx, err)
		}
		tag, err := nbt.ReadUnnamed(buf)
		if err != nil {
			t.Fatal(err)
		}
		m, ok := tag.(map[string]any)
		if !ok || buf.Len() != 0 {
			t.Fatalf("entity query: tag %T with %d trailing bytes", tag, buf.Len())
		}
		return m
	}
}

func TestPlayerLoadedActionsParity(t *testing.T) {
	tg := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor("LoadAction")}, nil)
	defer tg.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			c, r, w := joinPlayQuietView(t, target.addr, "LoadAction", 2)
			defer c.Close()
			cl := playSession{conn: c, pr: r, pw: w}
			join := readUntil(t, target.addr, cl, func(p protocol.Packet) bool { return p.ID == server.IDPlayJoinGame })
			eid, err := protocol.NewPacketReader(join.Data).Int()
			if err != nil {
				t.Fatal(err)
			}
			waitTeleportBlackbox(t, c, r, w, 1)
			if err := c.SetDeadline(time.Now().Add(20 * time.Second)); err != nil {
				t.Fatal(err)
			}
			query := playerLoadQuery(t, target.addr, cl, eid)
			setup := func() {
				sendCommand(t, w, "item replace entity @s weapon.mainhand with minecraft:stone 4")
				sendCommand(t, w, "item replace entity @s weapon.offhand with minecraft:dirt 2")
				sendCommand(t, w, "tellraw @s \"hands-set\"")
				readUntil(t, target.addr, cl, func(p protocol.Packet) bool {
					return p.ID == server.IDPlaySystemChatCB && bytes.Contains(p.Data, []byte("hands-set"))
				})
			}
			stone := func(count int32) map[string]any {
				return map[string]any{"id": "minecraft:stone", "count": count}
			}
			dirt := map[string]any{"id": "minecraft:dirt", "count": int32(2)}
			check := func(stage string, step string, main, off map[string]any) {
				t.Helper()
				tag := query()
				inv := nbt.List{Items: []any{}}
				if main != nil {
					slot := map[string]any{"Slot": int8(0), "id": main["id"], "count": main["count"]}
					inv = nbt.List{Elem: nbt.TagCompound, Items: []any{slot}}
				}
				equip := map[string]any{"offhand": off}
				if _, ok := tag["SelectedItem"]; ok {
					t.Fatalf("%s %s: unexpected SelectedItem in query", stage, step)
				}
				if !reflect.DeepEqual(tag["Inventory"], inv) || !reflect.DeepEqual(tag["equipment"], equip) {
					t.Fatalf("%s %s: inventory %#v, equipment %#v, want %#v and %#v", stage, step, tag["Inventory"], tag["equipment"], inv, equip)
				}
			}
			for _, stage := range []string{"loading", "ready", "spectator"} {
				switch stage {
				case "ready":
					if err := w.WritePacket(server.IDPlayPlayerLoadedSB, nil); err != nil {
						t.Fatal(err)
					}
				case "spectator":
					sendCommand(t, w, "gamemode spectator @s")
				}
				setup()
				check(stage, "setup", stone(4), dirt)
				for _, step := range []struct {
					name      string
					action    int32
					main, off map[string]any
				}{
					{"drop one", 4, stone(3), dirt},
					{"swap", 6, dirt, stone(3)},
					{"drop stack", 3, nil, stone(3)},
				} {
					sendDig(t, w, step.action, 0, 0, 0, 0)
					if stage == "ready" {
						check(stage, step.name, step.main, step.off)
					} else {
						check(stage, step.name, stone(4), dirt)
					}
				}
			}
		})
	}
}
