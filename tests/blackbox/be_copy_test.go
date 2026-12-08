package blackbox

import (
	"fmt"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// TestBECopyParity pins the copy_components / block-entity NBT surfaces
// the storage-block loot tables declare (datagen + jar-measured, 26.2):
//
//   - setblock tags: CustomName stays a verbatim JSON string, Items a
//     per-slot list ({Slot byte, id, count}), LootTable/LootTableSeed
//     the RandomizableContainer fields (seed written only when != 0).
//   - break: the loot tables' copy_components[custom_name] pulls the
//     BE's name onto the dropped stack; a container's Items spill;
//     a shulker box keeps contents in container + its loot table in
//     container_loot (persistent-only — never on the wire).
//   - place: applyImplicitComponents puts a stack's custom_name /
//     container / container_loot back onto the fresh block entity.
func TestBECopyParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("Cpy"),
	}, func(s *server.Server) {
		s.GameMode = server.GameModeSurvival
	})
	defer targets.cleanup()

	for _, tc := range []struct{ tag, addr string }{
		{"vanilla", targets.vanilla},
		{"mc-go", targets.mcgo},
	} {
		t.Run(tc.tag, func(t *testing.T) {
			c, pr, pw := joinPlayBlackbox(t, tc.addr, "Cpy")
			defer c.Close()
			drainToJoinBlackbox(t, tc.tag, pr)
			awaitPlayReadyBlackbox(t, tc.tag, c, pr, pw)

			sawSay := func(events []eggEvent, marker string) bool {
				for _, event := range events {
					if event.kind == "chat" && event.data == 0x21 && structureSaidBB([]string{fmt.Sprintf("%#x:%s", event.data, event.chat)}, marker) {
						return true
					}
				}
				return false
			}
			probeCondition := func(condition string, i int) bool {
				marker := fmt.Sprintf("ZCP-ok-%d", i)
				deadline := time.Now().Add(9 * time.Second)
				for time.Now().Before(deadline) {
					sendCommand(t, pw, "execute "+condition+" run say "+marker)
					if sawSay(eggDrainFor(t, c, pr, pw, 400*time.Millisecond), marker) {
						return true
					}
				}
				return false
			}
			probeHit := func(spec string, i int) string {
				if probeCondition("if "+spec, i) {
					return "hit"
				}
				return "none"
			}
			probeAbsent := func(spec string, i int) string {
				if probeCondition("unless "+spec, i) {
					return "absent"
				}
				return "unconfirmed"
			}

			dig := func(action int, pos [3]int32, seq int) {
				var b protocol.Buffer
				b.VarInt(int32(action))
				b.Position(pos[0], pos[1], pos[2])
				b.VarInt(1)
				b.VarInt(int32(seq))
				if err := pw.WritePacket(server.IDPlayPlayerActionSB, b.Bytes()); err != nil {
					t.Fatal(err)
				}
			}
			// A typed block predicate confirms the break before the player moves away.
			digBreak := func(pos [3]int32, seq int, bname string) {
				for i := 0; i < 5; i++ {
					dig(0, pos, seq+i*2)
					eggDrainFor(t, c, pr, pw, 800*time.Millisecond)
					dig(2, pos, seq+i*2+1)
					marker := fmt.Sprintf("ZCP-gone-%d", seq+i*2+1)
					sendCommand(t, pw, fmt.Sprintf("execute unless block %d %d %d minecraft:%s run say %s", pos[0], pos[1], pos[2], bname, marker))
					if sawSay(eggDrainFor(t, c, pr, pw, 400*time.Millisecond), marker) {
						return
					}
				}
				t.Fatalf("%s: block %s at %v never broke", tc.tag, bname, pos)
			}

			// moveGround lands a PlayMovePosSB with the onGround flag so
			// vanilla's getDestroyProgress takes the /30 (not the /100
			// off-ground) path — the harness sends no moves otherwise.
			moveGround := func(x, y, z float64) {
				var b protocol.Buffer
				b.Double(x)
				b.Double(y)
				b.Double(z)
				b.Byte(0x01)
				if err := pw.WritePacket(server.IDPlayMovePosSB, b.Bytes()); err != nil {
					t.Fatal(err)
				}
			}
			moveReceipt := 40
			standAt := func(x, y, z float64) {
				sendCommand(t, pw, fmt.Sprintf("tp @s %.2f %.2f %.2f 0 0", x, y, z))
				deadline := time.Now().Add(12 * time.Second)
				for time.Now().Before(deadline) {
					for _, event := range eggDrainFor(t, c, pr, pw, 400*time.Millisecond) {
						if event.kind != "syncpos" || event.etype != int32(x*100) || event.data != int32(y*100) || event.b0 != int32(z*100) {
							continue
						}
						moveGround(x, y, z)
						moveReceipt++
						pose := fmt.Sprintf("data entity @s {Pos:[%gd,%gd,%gd],OnGround:1b}", x, y, z)
						if probeHit(pose, moveReceipt) != "hit" {
							t.Fatalf("%s: player did not reach grounded pose %v", tc.tag, [3]float64{x, y, z})
						}
						return
					}
				}
				t.Fatalf("%s: no position packet for %v", tc.tag, [3]float64{x, y, z})
			}
			held := func(item string, receipt int) {
				if probeHit("items entity @s weapon.mainhand minecraft:"+item, receipt) != "hit" {
					t.Fatalf("%s: did not observe held %s", tc.tag, item)
				}
			}

			sendCommand(t, pw, "gamemode survival @s")
			// The player can reach the chests here without picking up their drops.
			standAt(12.5, -60, 11.5)
			sendCommand(t, pw, "clear @s")
			sendCommand(t, pw, "item replace entity @s hotbar.0 with diamond_axe 1")
			held("diamond_axe", 30)

			// === Leg 1: chest NBT in, name out on break.
			sendCommand(t, pw, `setblock 12 -60 14 minecraft:chest{CustomName:"{\"text\":\"Bob\"}",Items:[{Slot:0b,id:"minecraft:dirt",count:3}]}`)
			eggDrainFor(t, c, pr, pw, 700*time.Millisecond)
			if p := probeHit(`data block 12 -60 14 {CustomName:"{\"text\":\"Bob\"}"}`, 0); p != "hit" {
				t.Fatalf("%s: leg1 CustomName probe = %s — want the verbatim JSON string", tc.tag, p)
			}
			if p := probeHit(`data block 12 -60 14 {Items:[{id:"minecraft:dirt"}]}`, 1); p != "hit" {
				t.Fatalf("%s: leg1 Items probe = %s — want the slot list", tc.tag, p)
			}
			digBreak([3]int32{12, -60, 14}, 0, "chest")
			standAt(40, -60, 40)
			if p := probeHit(`entity @e[type=minecraft:item,nbt={Item:{id:"minecraft:chest",components:{"minecraft:custom_name":"{\"text\":\"Bob\"}"}}}]`, 2); p != "hit" {
				t.Fatalf("%s: leg1 dropped-name probe = %s — want custom_name on the drop", tc.tag, p)
			}
			if p := probeHit(`entity @e[type=minecraft:item,nbt={Item:{id:"minecraft:dirt"}}]`, 3); p != "hit" {
				t.Fatalf("%s: leg1 spill probe = %s — want the contents spilled", tc.tag, p)
			}
			sendCommand(t, pw, "kill @e[type=minecraft:item]")
			standAt(12.5, -60, 11.5)

			// === Leg 2: armed shulker box — breaking unpacks the loot
			// table into the slots (vanilla's isEmpty → unpackLootTable
			// inside playerWillDestroy), so the drop carries container +
			// custom_name and container_loot is consumed.
			sendCommand(t, pw, `item replace entity @s hotbar.0 with diamond_pickaxe 1`)
			held("diamond_pickaxe", 31)
			sendCommand(t, pw, `setblock 12 -60 15 minecraft:shulker_box{CustomName:"{\"text\":\"Shk\"}",LootTable:"minecraft:chests/simple_dungeon",LootTableSeed:777,Items:[{Slot:2b,id:"minecraft:gold_ingot",count:7}]}`)
			eggDrainFor(t, c, pr, pw, 700*time.Millisecond)
			if p := probeHit(`data block 12 -60 15 {LootTable:"minecraft:chests/simple_dungeon"}`, 4); p != "hit" {
				t.Fatalf("%s: leg2 LootTable probe = %s — want the table id", tc.tag, p)
			}
			if p := probeHit(`data block 12 -60 15 {LootTableSeed:777L}`, 5); p != "hit" {
				t.Fatalf("%s: leg2 LootTableSeed probe = %s — want the long seed", tc.tag, p)
			}
			digBreak([3]int32{12, -60, 15}, 20, "shulker_box")
			standAt(40, -60, 40)
			if p := probeHit(`entity @e[type=minecraft:item,nbt={Item:{id:"minecraft:shulker_box",components:{"minecraft:container":[{}]}}}]`, 6); p != "hit" {
				t.Fatalf("%s: leg2 container probe = %s — want rolled loot inside the drop", tc.tag, p)
			}
			if p := probeAbsent(`entity @e[type=minecraft:item,nbt={Item:{components:{"minecraft:container_loot":{}}}}]`, 7); p != "absent" {
				t.Fatalf("%s: leg2 container_loot probe = %s — armed table must be consumed", tc.tag, p)
			}
			if p := probeHit(`entity @e[type=minecraft:item,nbt={Item:{id:"minecraft:shulker_box",components:{"minecraft:custom_name":"{\"text\":\"Shk\"}"}}}]`, 8); p != "hit" {
				t.Fatalf("%s: leg2 shulker-name probe = %s — want custom_name on the drop", tc.tag, p)
			}
			sendCommand(t, pw, "kill @e[type=minecraft:item]")
			standAt(12.5, -60, 13.5)

			// === Leg 3: place round-trip — a shulker stack's
			// container/container_loot/custom_name land back on the
			// placed block entity.
			sendCommand(t, pw, `item replace entity @s hotbar.0 with shulker_box[container_loot={loot_table:"minecraft:chests/simple_dungeon",seed:42L},custom_name="{\"text\":\"Plc\"}",container=[{item:{id:"minecraft:diamond",count:2},slot:0}]] 1`)
			held("shulker_box", 32)
			sendUseItemOn(t, pw, 12, -61, 16, 1, 10)
			eggDrainFor(t, c, pr, pw, 700*time.Millisecond)
			if p := probeHit(`data block 12 -60 16 {LootTable:"minecraft:chests/simple_dungeon"}`, 9); p != "hit" {
				t.Fatalf("%s: leg3 LootTable probe = %s — want the armed table", tc.tag, p)
			}
			if p := probeHit(`data block 12 -60 16 {LootTableSeed:42L}`, 10); p != "hit" {
				t.Fatalf("%s: leg3 LootTableSeed probe = %s — want seed 42", tc.tag, p)
			}
			if p := probeHit(`data block 12 -60 16 {CustomName:"{\"text\":\"Plc\"}"}`, 11); p != "hit" {
				t.Fatalf("%s: leg3 CustomName probe = %s — want the placed name", tc.tag, p)
			}
			if p := probeAbsent(`data block 12 -60 16 {Items:[{id:"minecraft:diamond"}]}`, 12); p != "absent" {
				t.Fatalf("%s: leg3 Items probe = %s — armed table hides Items", tc.tag, p)
			}

			// === Leg 4: named chest place — custom_name alone names
			// the block entity too.
			sendCommand(t, pw, `item replace entity @s hotbar.0 with chest[custom_name="{\"text\":\"PCh\"}"] 1`)
			held("chest", 33)
			sendUseItemOn(t, pw, 12, -61, 17, 1, 12)
			eggDrainFor(t, c, pr, pw, 700*time.Millisecond)
			if p := probeHit(`data block 12 -60 17 {CustomName:"{\"text\":\"PCh\"}"}`, 13); p != "hit" {
				t.Fatalf("%s: leg4 chest-name probe = %s — want the name on the placed chest", tc.tag, p)
			}
		})
	}
}
