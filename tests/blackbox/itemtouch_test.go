package blackbox

import (
	"encoding/binary"
	"fmt"
	"reflect"
	"strconv"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Player.aiStep touches nearby items on connection ticks, even under freeze.
// Counts/removal/metadata are wire observations, not server internals.
func TestFrozenItemPickupParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"view-distance": "4", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("ItemTouch")}, func(s *server.Server) { s.ViewDistance = 4 })
	defer tg.cleanup()
	run := func(addr string) [][]float64 {
		peer := openChatTestPeer(t, addr, "ItemTouch")
		c := &combatClock{t: t, peer: peer}
		c.freezeAt(4, .5, 70, .5, map[[2]int32]bool{{0, 0}: true})
		c.command("gamerule minecraft:keep_inventory true", "commands.gamerule.set")
		c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
		c.command("setblock 0 69 0 stone", "commands.setblock.success")
		c.command("scoreboard objectives add TouchClock minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		c.waitForEntityTicks([2]int32{0, 0})
		var source, takes, removes, meta int32
		invSlots := map[int16]int32{}
		c.extra = []int32{server.IDPlayContainerSlot, server.IDPlayContainerContent, server.IDPlaySetPlayerInventory}
		c.observe = func(p conformance.Packet) {
			r := protocol.NewPacketReader(p.Data)
			switch p.ID {
			case server.IDPlayContainerSlot:
				wid, e := r.VarInt()
				_, _ = r.VarInt()
				slot, e2 := r.Short()
				it, e3 := readSlotBB(r)
				if e == nil && e2 == nil && e3 == nil && wid == 0 {
					invSlots[slot] = it.Count
				}
			case server.IDPlayContainerContent:
				wid, e := r.VarInt()
				_, _ = r.VarInt()
				n, e2 := r.VarInt()
				if e == nil && e2 == nil && wid == 0 {
					for i := int32(0); i < n; i++ {
						it, e := readSlotBB(r)
						if e != nil {
							break
						}
						invSlots[int16(i)] = it.Count
					}
				}
			case server.IDPlaySetPlayerInventory:
				slot, e := r.VarInt()
				it, e2 := readSlotBB(r)
				if e == nil && e2 == nil {
					if slot < 9 {
						slot += 36
					} else if slot == 40 {
						slot = 45
					}
					invSlots[int16(slot)] = it.Count
				}
			case server.IDPlaySpawnEntity:
				eid, e := r.VarInt()
				if e != nil {
					return
				}
				_, _ = r.UUID()
				typ, e := r.VarInt()
				if e == nil {
					if n, ok := server.EntityTypeName(typ); ok && n == "item" {
						source = eid
					}
				}
			case server.IDPlayTakeItem:
				eid, e := r.VarInt()
				_, _ = r.VarInt()
				n, e2 := r.VarInt()
				if e == nil && e2 == nil && eid == source {
					takes += n
				}
			case server.IDPlayRemoveEntity:
				n, e := r.VarInt()
				if e == nil {
					for range n {
						eid, e := r.VarInt()
						if e == nil && eid == source {
							removes++
						}
					}
				}
			case server.IDPlayEntityMetadata:
				eid, e := r.VarInt()
				if e != nil || eid != source {
					return
				}
				for {
					idx, e := r.Byte()
					if e != nil || idx == 255 {
						break
					}
					ser, e := r.Byte()
					if e != nil {
						break
					}
					if idx == 8 && ser == 7 {
						it, e := readSlotBB(r)
						if e == nil {
							meta = it.Count
						}
						break
					}
					if !skipMetaVal(r, ser) {
						break
					}
				}
			}

		}
		command := func(cmd string) { c.command(cmd, "") }
		// Pickup runs on admitted player frames, even with the world frozen.
		// Pin both clocks and drain the slot update before taking any snapshot.
		frame := func() int64 {
			args := c.command("scoreboard players get @s TouchClock", "commands.scoreboard.players.get.success")
			if len(args) >= 2 {
				if m, ok := args[1].(map[string]any); ok {
					if v, ok := m[""].(int32); ok {
						return int64(v)
					}
				}
				if v, err := strconv.ParseInt(mobKBComponentTextBB(args[1]), 10, 32); err == nil {
					return v
				}
			}
			t.Fatalf("missing player frame %v", args)
			return 0
		}
		settle := func() {
			deadline := time.Now().Add(10 * time.Second)
			target := frame() + 3
			for frame() < target {
				if time.Now().After(deadline) {
					t.Fatalf("player clock did not reach %d", target)
				}
			}
			if c.now() != c.age {
				t.Fatal("world advanced during player frames")
			}
		}
		reset := func(mode string) {
			command("kill @e[type=item]")
			command("gamemode " + mode)
			command("clear @s")
			invSlots = map[int16]int32{}
			source = 0
			takes = 0
			removes = 0
			meta = -1
		}
		spawn := func(count int, extra string) {
			source = 0
			takes = 0
			removes = 0
			meta = -1
			command(fmt.Sprintf(`summon item 0.5 70.1 0.5 {Tags:["touchcase"],NoGravity:1b,Motion:[0d,0d,0d],Item:{id:"minecraft:stone",count:%d}%s}`, count, extra))
		}
		step := func() { c.advance(1) }
		snap := func() []float64 {
			settle()
			if source == 0 || meta < 1 {
				t.Fatalf("unpaired item %d count %d", source, meta)
			}
			const sel = "@e[tag=touchcase,limit=1]"
			left, delay, age := -1., -1., -1.
			if removes == 0 {
				args := c.command("data get entity "+sel, "commands.data.entity.query")
				if len(args) != 2 {
					t.Fatalf("missing item %v", args)
				}
				reader := snbtReader{s: mobKBComponentTextBB(args[1])}
				data, _ := reader.value().(map[string]any)
				item, _ := data["Item"].(map[string]any)
				var countOK, delayOK, ageOK bool
				left, countOK = item["count"].(float64)
				delay, delayOK = data["PickupDelay"].(float64)
				age, ageOK = data["Age"].(float64)
				if reader.truncated || !countOK || !delayOK || !ageOK {
					t.Fatalf("invalid dropped item %v", data)
				}
			} else {
				c.command("execute if entity "+sel, "commands.execute.conditional.fail")
			}
			inv := float64(invSlots[36])
			if inv == 0 {
				inv = -1
			}
			off := float64(invSlots[45])
			if off == 0 {
				off = -1
			}
			return []float64{inv, left, delay, age, float64(takes), float64(removes), float64(meta), off}
		}
		fill := func() {
			for i := 0; i < 9; i++ {
				command(fmt.Sprintf("item replace entity @s hotbar.%d with minecraft:dirt 64", i))
			}
			for i := 0; i < 27; i++ {
				command(fmt.Sprintf("item replace entity @s inventory.%d with minecraft:dirt 64", i))
			}
		}
		var out [][]float64
		reset("creative")
		spawn(3, "")
		out = append(out, snap())
		reset("survival")
		spawn(3, ",PickupDelay:2s")
		out = append(out, snap())
		step()
		out = append(out, snap())
		step()
		out = append(out, snap())
		reset("survival")
		fill()
		command("item replace entity @s weapon.offhand with minecraft:dirt 64")
		command("item replace entity @s hotbar.0 with minecraft:stone 60")
		spawn(10, "")
		out = append(out, snap())
		step()
		out = append(out, snap())
		reset("survival")
		fill()
		spawn(3, "")
		step()
		out = append(out, snap())
		reset("creative")
		fill()
		spawn(3, "")
		out = append(out, snap())
		reset("survival")
		spawn(3, ",PickupDelay:-1s")
		step()
		out = append(out, snap())
		reset("survival")
		spawn(3, ",Owner:[I;0,0,0,1]")
		step()
		out = append(out, snap())
		own := server.OfflineUUID("ItemTouch")
		owner := fmt.Sprintf(",Owner:[I;%d,%d,%d,%d]", int32(binary.BigEndian.Uint32(own[0:4])), int32(binary.BigEndian.Uint32(own[4:8])), int32(binary.BigEndian.Uint32(own[8:12])), int32(binary.BigEndian.Uint32(own[12:16])))
		reset("survival")
		spawn(3, owner)
		out = append(out, snap())
		reset("spectator")
		spawn(3, "")
		step()
		out = append(out, snap())
		reset("survival")
		command("kill @s")
		spawn(3, "")
		step()
		out = append(out, snap())
		return out
	}
	want := run(tg.vanilla)
	expected := [][]float64{
		{3, -1, -1, -1, 3, 1, 3, -1}, {-1, 3, 2, 0, 0, 0, 3, -1}, {-1, 3, 1, 1, 0, 0, 3, -1}, {3, -1, -1, -1, 3, 1, 3, -1},
		{64, 6, 0, 0, 0, 0, 10, 64}, {64, 6, 0, 1, 0, 0, 10, 64}, {64, 3, 0, 1, 0, 0, 3, -1}, {64, -1, -1, -1, 3, 1, 3, -1},
		{-1, 3, -1, 1, 0, 0, 3, -1}, {-1, 3, 0, 1, 0, 0, 3, -1}, {3, -1, -1, -1, 3, 1, 3, -1}, {-1, 3, 0, 1, 0, 0, 3, -1}, {-1, 3, 0, 1, 0, 0, 3, -1},
	}
	if !reflect.DeepEqual(want, expected) {
		t.Errorf("vanilla pickup fixture changed: %v", want)
	}
	got := run(tg.mcgo)
	t.Logf("vanilla %v; mcgo %v", want, got)
	if !reflect.DeepEqual(want, got) {
		t.Fatal("item player touch differs")
	}
}
