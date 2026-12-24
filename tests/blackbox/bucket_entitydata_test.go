package blackbox

import (
	"fmt"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// Check the original and released fish by distinct spawn IDs. The
// pickup's window-zero slot is the actual component sent to the client.
func TestBucketEntityDataParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "survival", "view-distance": "3", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("BE")}, func(s *server.Server) { s.GameMode = server.GameModeSurvival; s.ViewDistance = 3 })
	defer tg.cleanup()
	cod, _ := server.EntityTypeID("cod")
	bucket, _ := world.ItemID("cod_bucket")
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			l := joinThrowLane(t, host.addr, "BE")
			defer l.c.Close()
			cmd := func(s string) { sendCommand(t, l.pw, s) }
			cmd("tick freeze")
			cmd("gamerule minecraft:spawn_mobs false")
			cmd("tp @s 8.5 -60 8.5 90 0")
			l.after(4)
			if l.pos != [3]float64{8.5, -60, 8.5} || !l.loaded[[2]int32{0, 0}] {
				t.Fatalf("position %v or unloaded pond", l.pos)
			}
			cmd("setblock 9 -60 8 minecraft:water")
			cmd("setblock 8 -60 8 air")
			cmd("item replace entity @s hotbar.0 with minecraft:water_bucket")
			l.await(3, "water_bucket", 1)
			fish := func(events []eggEvent, x float64) int32 {
				t.Helper()
				id := int32(-1)
				for _, e := range events {
					if e.kind != "spawn" || e.etype != cod {
						continue
					}
					if id >= 0 || e.sx != x || e.sy != -60 || e.sz != 8.5 {
						t.Fatalf("unexpected cod spawn %+v, want x=%g", e, x)
					}
					id = e.eid
				}
				if id < 0 {
					t.Fatalf("no cod at %g -60 8.5", x)
				}
				return id
			}
			check := func(stage string, data map[string]any) {
				t.Helper()
				if data["Health"] != float32(2) || data["NoAI"] != int8(1) || data["Silent"] != int8(1) {
					t.Fatalf("%s data %#v", stage, data)
				}
			}
			query := func(id, tx int32) map[string]any {
				t.Helper()
				var root map[string]any
				l.observe = func(p protocol.Packet) {
					if p.ID != server.IDPlayTagQueryCB {
						return
					}
					r := protocol.NewPacketReader(p.Data)
					got, err := r.VarInt()
					if err != nil || got != tx || root != nil {
						t.Fatalf("transaction %d want %d: %v", got, tx, err)
					}
					value, err := nbt.ReadUnnamed(bucketNameReader{r})
					root, _ = value.(map[string]any)
					if err != nil || root == nil || r.Remaining() != 0 {
						t.Fatalf("cod tag %#v trailing %d: %v", value, r.Remaining(), err)
					}
				}
				var q protocol.Buffer
				q.VarInt(tx)
				q.VarInt(id)
				if err := l.pw.WritePacket(server.IDPlayEntityTagQuerySB, q.Bytes()); err != nil {
					t.Fatal(err)
				}
				l.after(2)
				l.observe = nil
				if root == nil {
					t.Fatalf("missing cod query %d", tx)
				}
				return root
			}
			cmd("summon minecraft:cod 9.5 -60 8.5 {Health:2.0f,NoAI:1b,Silent:1b}")
			source := fish(l.after(5), 9.5)
			check("summoned", query(source, 301))
			var data map[string]any
			l.observe = func(p protocol.Packet) {
				if p.ID != server.IDPlayContainerSlot {
					return
				}
				slot, ok, err := bucketNamePacket(fmt.Sprintf("%#x:%s", p.ID, p.Data), 36, bucket)
				if err != nil {
					t.Fatal(err)
				}
				if ok {
					check("held", slot.data)
					data = slot.data
				}
			}
			var ib protocol.Buffer
			ib.VarInt(source)
			ib.VarInt(0)
			ib.Raw([]byte{0xf9, 0xff, 0x5f, 0xff, 0x2b, 0x81})
			ib.Bool(false)
			if err := l.pw.WritePacket(server.IDPlayInteractSB, ib.Bytes()); err != nil {
				t.Fatal(err)
			}
			caught := l.after(4)
			l.observe = nil
			assertRemoved(t, "caught cod", caught, source)
			if data == nil {
				t.Fatal("no cod bucket in hotbar slot 0")
			}
			requireResult := func(condition, marker string) {
				t.Helper()
				cmd("execute if " + condition + " run say " + marker)
				var lines []string
				for _, e := range l.after(2) {
					if e.kind == "chat" {
						lines = append(lines, fmt.Sprintf("%#x:%s", e.data, e.chat))
					}
				}

				if !structureSaidBB(lines, marker) {
					t.Fatalf("missing %s", marker)
				}
			}
			requireResult("items entity @s weapon.mainhand minecraft:cod_bucket", "HeldFish")
			if err := sendMovePosRotPitch(l.pw, 8.5, -60, 8.5, 0, 90); err != nil {
				t.Fatal(err)
			}
			l.after(2)
			sendUseItemAim(t, l.pw, 0, 3001, 0, 90)
			released := l.await(5, "bucket", 1)
			dest := fish(released, 8.5)
			requireResult("block 8 -60 8 minecraft:water", "ReleasedWater")
			if dest == source {
				t.Fatal("reused original cod")
			}
			tag := query(dest, 302)
			check("released", tag)
			if tag["FromBucket"] != int8(1) {
				t.Fatalf("released cod FromBucket=%#v", tag["FromBucket"])
			}
		})
	}
}
