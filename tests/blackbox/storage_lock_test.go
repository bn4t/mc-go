//go:build blackbox

package blackbox

import (
	"context"
	"reflect"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func (l *lockProbeBB) query(x int32) map[string]any {
	t := l.p.a.t
	t.Helper()
	var b protocol.Buffer
	tx := 1000 + l.seq*10 + x
	b.VarInt(tx)
	b.Position(x, -60, 8)
	sendChatWirePacket(t, l.p.a.peer, server.IDPlayBlockEntityTagQuerySB, b.Bytes())
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	response, err := l.p.a.peer.WaitPacket(ctx, func(p conformance.Packet) bool {
		return p.ID == server.LatestVersion().IDs.PlayTagQueryCB || p.ID == server.IDPlayDisconnect
	})
	if err != nil || response.ID == server.IDPlayDisconnect {
		t.Fatalf("missing query %d packet %#x err %v", tx, response.ID, err)
	}
	r := protocol.NewPacketReader(response.Data)
	id, e := r.VarInt()
	tag, f := r.UnnamedTag()
	fields, ok := tag.(map[string]any)
	if e != nil || f != nil || id != tx || !ok || r.Remaining() != 0 {
		t.Fatalf("bad query %d reply %x", tx, response.Data)
	}
	return fields
}

func TestStorageLockParity(t *testing.T) {
	withBeaconPairBB(t, "stone", func(p *beaconPairBB) {
		a := p.a
		l := newLockProbeBB(p)
		for _, q := range []struct {
			block, title string
			kind         int32
		}{
			{"chest", "chest", 2}, {"trapped_chest", "chest", 2}, {"copper_chest", "chest", 2}, {"weathered_copper_chest", "chest", 2},
			{"barrel", "barrel", 2}, {"dispenser", "dispenser", 6}, {"dropper", "dropper", 6},
			{"shulker_box", "shulkerBox", 20}, {"red_shulker_box", "shulkerBox", 20},
			{"brewing_stand", "brewing", 11}, {"blast_furnace", "blast_furnace", 10}, {"smoker", "smoker", 22}, {"furnace", "furnace", 14}, {"hopper", "hopper", 16}, {"crafter", "crafter", 7},
		} {
			l.title = map[string]any{"translate": "container." + q.title}
			l.kind = q.kind
			a.command("setblock 8 -60 8 "+q.block+`{lock:{items:"stick"}}`, "commands.setblock.success")
			fields := l.query(8)
			if !reflect.DeepEqual(fields["lock"], map[string]any{"items": "minecraft:stick"}) {
				a.t.Fatalf("%s saved lock %#v", q.block, fields)
			}
			l.use("deny "+q.block, 0, false)
			l.key("stick")
			l.use("key "+q.block, 0, true)
			l.key("air")
		}
		// Removing the predicate must affect both the query and the next use.
		a.command("data remove block 8 -60 8 lock", "commands.data.block.modified")
		if tag := l.query(8); tag["lock"] != nil {
			a.t.Fatalf("removed lock %#v", tag)
		}
		l.use("unlocked crafter", 0, true)
	})
}

func TestDoubleChestLockParity(t *testing.T) {
	withBeaconPairBB(t, "stone", func(p *beaconPairBB) {
		l := newLockProbeBB(p)
		a := p.a
		a.command(`setblock 8 -60 8 chest[facing=north]{CustomName:"West",lock:{items:"stick"}}`, "commands.setblock.success")
		a.command(`setblock 9 -60 8 chest[facing=north,type=right]{CustomName:"East",lock:{items:"feather"}}`, "commands.setblock.success")
		l.kind, l.title, l.soundX = 5, "East", 72
		for i, key := range []string{"", "stick", "feather"} {
			if i > 0 {
				l.key(key)
			}
			l.useAt(key+" west", 8, 0, false)
			l.useAt(key+" east", 9, 0, false)
		}
		// A blocked lid on either side prevents the open attempt itself,
		// including the lock check and the allocation of a menu number.
		a.command("setblock 8 -59 8 stone", "commands.setblock.success")
		for _, x := range []int32{8, 9} {
			l.seq++
			sendMenuUseBB(a.combatClock, x, 8, 0, l.seq)
			p.expect("blocked", []string{"ack"}, nil)
		}
		a.command("setblock 8 -59 8 air", "commands.setblock.success")
		a.command("data remove block 8 -60 8 lock", "commands.data.block.modified")
		l.useAt("east key from west", 8, 0, true)
		l.key("air")
		l.useAt("one remaining lock", 8, 0, false)
		a.command("gamemode spectator @s", "commands.gamemode.success.self")
		l.useAt("spectator", 9, 0, true)
	})
}

// Inspecting a locked chest as a spectator does not authorize generating
// its contents. The table and seed remain available to the next opener.
func TestStorageLootLockParity(t *testing.T) {
	runStorageLootLock(t, "chest", 2)
}
func TestHopperLootLockParity(t *testing.T) {
	runStorageLootLock(t, "hopper", 16)
}
func runStorageLootLock(t *testing.T, block string, kind int32) {
	withBeaconPairBB(t, "stone", func(p *beaconPairBB) {
		a := p.a
		l := newLockProbeBB(p)
		l.kind, l.title = kind, map[string]any{"translate": "container." + block}
		const table = "minecraft:chests/abandoned_mineshaft"
		a.command(`setblock 8 -60 8 `+block+`{lock:{items:"stick"},LootTable:"`+table+`",LootTableSeed:7L}`, "commands.setblock.success")
		armed := func(label string) {
			a.t.Helper()
			fields := l.query(8)
			if fields["LootTable"] != table || fields["LootTableSeed"] != int64(7) || fields["Items"] != nil || !reflect.DeepEqual(fields["lock"], map[string]any{"items": "minecraft:stick"}) {
				a.t.Fatalf("%s unexpectedly changed loot %#v", label, fields)
			}
		}
		armed("placed")
		l.use("deny", 0, false)
		armed("denied")
		a.command("gamemode spectator @s", "commands.gamemode.success.self")
		l.window++
		l.seq++
		l.unopened = true
		sendBeaconUseBB(a.combatClock, 8, 0, l.seq)
		p.expect("unopened", []string{"unopened", "ack"}, nil)
		l.unopened = false
		armed("spectator")
		a.command("gamemode creative @s", "commands.gamemode.success.self")
		l.key("stick")
		l.use("open loot", 0, true)
		fields := l.query(8)
		items, ok := fields["Items"].(nbt.List)
		if !ok || len(items.Items) == 0 || fields["LootTable"] != nil || fields["LootTableSeed"] != nil || !reflect.DeepEqual(fields["lock"], map[string]any{"items": "minecraft:stick"}) {
			a.t.Fatalf("unpacked %s %#v", block, fields)
		}
		l.key("air")
		a.command("gamemode spectator @s", "commands.gamemode.success.self")
		l.use("spectator after unpack", 0, true)
	})
}

func TestShulkerLockClearanceParity(t *testing.T) {
	withBeaconPairBB(t, "stone", func(p *beaconPairBB) {
		a := p.a
		l := newLockProbeBB(p)
		l.kind, l.title = 20, map[string]any{"translate": "container.shulkerBox"}
		blocked := func(label string) {
			l.seq++
			sendBeaconUseBB(a.combatClock, 8, 0, l.seq)
			p.expect(label, []string{"ack"}, nil)
		}
		for _, q := range []struct{ facing, adjacent string }{
			{"east", "9 -60 8"}, {"west", "7 -60 8"}, {"north", "8 -60 7"},
			{"south", "8 -60 9"}, {"down", "8 -61 8"}, {"up", "8 -59 8"},
		} {
			a.command("setblock 8 -60 8 blue_shulker_box[facing="+q.facing+`]{lock:{items:"stick"}}`, "commands.setblock.success")
			a.command("setblock "+q.adjacent+" bedrock", "commands.setblock.success")
			blocked(q.facing)
			a.command("setblock "+q.adjacent+" air", "commands.setblock.success")
			l.use(q.facing+" clear", 0, false)
		}
		a.command("setblock 8 -59 8 stone_slab[type=bottom]", "commands.setblock.success")
		blocked("bottom slab")
		a.command("setblock 8 -59 8 stone_slab[type=top]", "commands.setblock.success")
		l.key("stick")
		l.use("top slab", 0, true)
	})
}
