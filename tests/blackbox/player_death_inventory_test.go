//go:build blackbox

package blackbox

import (
	"fmt"
	"math"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// Both the owner and the witness get each spawn with its stack before
// event 3. On the next tracker pass each item gets one frozen move and
// a second stack. The order between different items on that pass varies.
type deathLootBB struct {
	viewer    *beaconViewerBB
	player    int32
	height    float64
	ids       []int32
	stacks    []server.ItemStack
	moved     map[int32]bool
	pending   int32
	animation bool
}

func (d *deathLootBB) record(q conformance.Packet) {
	t := d.viewer.t
	t.Helper()
	r := protocol.NewPacketReader(q.Data)
	number := func() int32 {
		n, e := r.VarInt()
		if e != nil {
			t.Fatal(e)
		}
		return n
	}
	switch q.ID {
	case server.IDPlaySpawnEntity:
		a, ok := fwDecodeSpawn(fwPkt{id: q.ID, data: q.Data})
		item, _ := server.EntityTypeID("item")
		if !ok || a.typ != item || a.eid <= 0 || slices.Contains(d.ids, a.eid) || d.pending != 0 || d.animation ||
			a.x != 6.5 || a.y != d.height || a.z != 8.5 || a.data != 0 ||
			!(math.Hypot(a.vx, a.vz) <= .5002 && math.Abs(a.vy-.2) <= .0002) {
			t.Fatalf("unexpected death drop %+v after %v, height %v", a, d.ids, d.height)
		}
		d.ids = append(d.ids, a.eid)
		d.pending = a.eid
		return
	case server.IDPlayEntityEvent:
		subject, e := r.Int()
		code, f := r.Byte()
		if e != nil || f != nil || subject != d.player || code != 3 || d.animation || d.pending != 0 {
			t.Fatalf("unexpected event %x after %v", q.Data, d.ids)
		}
		d.animation = true
	case server.LatestVersion().IDs.PlayMoveEntityPos:
		id := number()
		if !slices.Contains(d.ids, id) {
			return
		}
		dx, a := r.Short()
		dy, b := r.Short()
		dz, c := r.Short()
		ground, e := r.Byte()
		if a != nil || b != nil || c != nil || e != nil || dx != 0 || dy != 0 || dz != 0 || ground != 0 || !d.animation || d.moved[id] || d.pending != 0 {
			t.Fatalf("bad frozen death drop move %x", q.Data)
		}
		d.moved[id] = true
		d.pending = id
	case server.IDPlayEntityMetadata:
		id := number()
		i := slices.Index(d.ids, id)
		if i < 0 {
			return
		}
		index, e := r.Byte()
		if e != nil || d.pending != id || index != 8 || number() != 7 {
			t.Fatalf("bad death drop header %x", q.Data)
		}
		it, f := readSlotBB(r)
		end, g := r.Byte()
		if f != nil || g != nil || end != 255 || it.Empty() {
			t.Fatalf("bad death drop stack %x", q.Data)
		}
		if !d.animation {
			d.stacks = append(d.stacks, it)
		} else if d.stacks[i] != it {
			t.Fatalf("death drop %d changed from %v to %v", id, d.stacks[i], it)
		}
		d.pending = 0
	default:
		return
	}
	if r.Remaining() != 0 {
		t.Fatalf("trailing data in %#x %x", q.ID, q.Data)
	}
}

func TestPlayerDeathInventoryParity(t *testing.T) {
	for _, label := range []string{"inventory", "payment", "scaled"} {
		t.Run(label, func(t *testing.T) {
			withBeaconPairBB(t, "iron_block", func(p *beaconPairBB) {
				a, b := p.a, p.b
				t := a.t
				b.command("gamerule keep_inventory false", "commands.gamerule.set")
				a.command("gamemode survival @s", "commands.gamemode.success.self")
				scale := float32(1)
				var window int32
				slots := []int16{5, 6, 7, 8, 9, 26, 36, 43, 45}
				if label == "payment" {
					p.open(a, 1, 4)
					p.take()
					p.pay(4)
					window = 1
					slots = []int16{4, 18, 28, 31, 35}
				}
				a.observe = nil
				b.observe = nil
				if label == "scaled" {
					scale = 1.5
					a.command("attribute @s minecraft:scale base set 1.5", "")
				}
				var want []server.ItemStack
				include := func(item string, n int32) {
					id, ok := world.ItemID(item)
					if !ok {
						t.Fatal(item)
					}
					want = append(want, server.ItemStack{ID: id, Count: n})
				}
				put := func(slot, item string, n int32, cursed bool) {
					desc := item
					if cursed {
						desc += "[enchantments={vanishing_curse:1}]"
					} else {
						include(item, n)
					}
					a.command(fmt.Sprintf("item replace entity @s %s with %s %d", slot, desc, n), "commands.item.entity.set.success.single")
				}
				put("hotbar.0", "stick", 3, label == "scaled")
				if label == "payment" {
					put("hotbar.3", "wooden_sword", 1, true)
					put("inventory.3", "stick", 7, true)
				}
				put("hotbar.7", "feather", 2, false)
				if label != "payment" {
					include("iron_ingot", 5)
				}
				put("inventory.17", "diamond", 4, false)
				put("weapon.offhand", "apple", 5, false)
				put("armor.feet", "diamond_boots", 1, label != "inventory")
				put("armor.legs", "golden_leggings", 1, false)
				put("armor.chest", "iron_chestplate", 1, false)
				put("armor.head", "leather_helmet", 1, false)
				if label == "scaled" {
					put("armor.body", "diamond_horse_armor", 1, false)
					put("saddle", "saddle", 1, false)
				}
				b.waitPlayerFrames("BeaconTicks", 3)
				a.now()

				watch := func(v *beaconViewerBB) *deathLootBB {
					d := &deathLootBB{viewer: v, player: a.peer.EntityID, height: -60 + float64(float32(1.62)*scale) - float64(float32(.3)), moved: map[int32]bool{}}
					v.extra = append(v.extra, server.IDPlaySetHealth, server.IDPlayCombatDeath, server.IDPlaySetPlayerInventory, server.LatestVersion().IDs.PlayMoveEntityPos)
					v.observe = d.record
					return d
				}
				own, seen := watch(a), watch(b)
				// Both hands and the four worn slots are occupied. The
				// scaled case also equips the two command-only slots.
				equipment := false
				b.observe = func(q conformance.Packet) {
					if q.ID != server.IDPlaySetEquipment {
						seen.record(q)
						return
					}
					r := protocol.NewPacketReader(q.Data)
					id, e := r.VarInt()
					if e != nil || id != a.peer.EntityID || !seen.animation || equipment {
						t.Fatalf("unexpected equipment clear %x", q.Data)
					}
					n := 6
					if label == "scaled" {
						n = 8
					}
					for i := 0; i < n; i++ {
						want := byte(i)
						if i+1 < n {
							want |= 0x80
						}
						slot, e := r.Byte()
						item, f := readSlotBB(r)
						if e != nil || f != nil || slot != want || !item.Empty() {
							t.Fatalf("equipment clear slot %d in %x", i, q.Data)
						}
					}
					if r.Remaining() != 0 {
						t.Fatalf("trailing equipment %x", q.Data)
					}
					equipment = true
				}
				death, zero := false, false
				var cleared []int16
				var revision int32
				a.observe = func(q conformance.Packet) {
					r := protocol.NewPacketReader(q.Data)
					switch q.ID {
					case server.IDPlayCombatDeath:
						id, e := r.VarInt()
						if e != nil || id != a.peer.EntityID || death || len(own.ids) > 0 || own.animation {
							t.Fatalf("unexpected combat death %x", q.Data)
						}
						death = true
					case server.IDPlayContainerSlot:
						win, e := r.VarInt()
						state, f := r.VarInt()
						slot, g := r.Short()
						it, h := readSlotBB(r)
						if e != nil || f != nil || g != nil || h != nil || !it.Empty() || r.Remaining() != 0 || win != window || !own.animation || zero ||
							state <= 0 || len(cleared) > 0 && state != revision+1 {
							t.Fatalf("bad slot clear %x after %v state %d", q.Data, cleared, revision)
						}
						revision = state
						cleared = append(cleared, slot)
					case server.IDPlaySetHealth:
						hp, e := r.Float()
						if e != nil || hp != 0 || zero || !slices.Equal(cleared, slots) {
							t.Fatalf("health %v after clear %v want %v", hp, cleared, slots)
						}
						zero = true
					case server.IDPlaySetEquipment, server.IDPlayContainerContent, server.IDPlayContainerClose, server.IDPlaySetPlayerInventory, server.IDPlaySetCursorItem:
						t.Fatalf("unexpected death inventory packet %#x %x", q.ID, q.Data)
					}
					own.record(q)
				}
				b.command("kill Powers", "commands.kill.success.single")
				b.waitPlayerFrames("BeaconTicks", 4)
				a.now()
				if !equipment {
					t.Fatal("missing observer equipment clear")
				}
				if !death || !zero || !slices.Equal(own.ids, seen.ids) {
					t.Fatalf("death=%v health zero=%v owner %v witness %v cleared %v", death, zero, own.ids, seen.ids, cleared)
				}
				for _, d := range []*deathLootBB{own, seen} {
					if !d.animation || d.pending != 0 || len(d.moved) != len(want) || !slices.Equal(d.stacks, want) {
						t.Fatalf("%s animation=%v pending=%d moved=%v items %v want %v", d.viewer.peer.Username(), d.animation, d.pending, d.moved, d.stacks, want)
					}
				}
				t.Logf("both viewers saw %d drops at Y %.8f, owner cleared window %d slots %v", len(want), own.height, window, cleared)
			})
		})
	}
}
