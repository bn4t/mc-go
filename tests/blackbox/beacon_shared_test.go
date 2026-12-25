//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// Keep separate window IDs and state counters for two connections to
// one beacon. A second open can arrive while a payment is pending.
type beaconViewerBB struct {
	*combatClock
	window, state int32
	events        []string
	seeds         []int64
	initial       map[int]string
}
type beaconPairBB struct {
	a, b *beaconViewerBB
}

func withBeaconPairBB(t *testing.T, base string, run func(*beaconPairBB)) {
	t.Helper()
	targets := requireBlackboxFiles(t, map[string]string{"gamemode": "creative", "view-distance": "4", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("Powers", "Buttons")}, func(s *server.Server) { s.GameMode = server.GameModeCreative; s.ViewDistance = 4 })
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			viewer := func(name string, x float64) *beaconViewerBB {
				c := &combatClock{t: t, peer: openChatTestPeer(t, host.addr, name)}
				c.freezeAt(4, x, -60, 8.5, map[[2]int32]bool{{0, 0}: true})
				return &beaconViewerBB{combatClock: c}
			}
			a := viewer("Powers", 6.5)
			a.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			a.command("scoreboard objectives add BeaconTicks minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			a.waitForEntityTicks([2]int32{0, 0})
			a.command("fill 4 -64 4 12 -61 12 "+base, "commands.fill.success")
			a.command("setblock 8 -60 8 beacon", "commands.setblock.success")
			b := viewer("Buttons", 10.5)
			for _, v := range []*beaconViewerBB{a, b} {
				v.command("item replace entity @s inventory.0 with iron_ingot 5", "")
			}
			a.advance(81)
			b.age = a.age
			for _, v := range []*beaconViewerBB{a, b} {
				v.waitPlayerFrames("BeaconTicks", 3)
				v.extra = []int32{server.IDPlayContainerSlot, server.IDPlayOpenScreen, server.IDPlayContainerClose, server.IDPlayContainerContent, server.IDPlayContainerProperty, server.IDPlayBlockChangedAck, server.IDPlaySetCursorItem, server.IDPlayUpdateMobEffect}
				v.observe = v.record
			}
			run(&beaconPairBB{a, b})
		})
	}
}

func (v *beaconViewerBB) record(p conformance.Packet) {
	t := v.t
	r := protocol.NewPacketReader(p.Data)
	emit := func(f string, args ...any) { v.events = append(v.events, fmt.Sprintf(f, args...)) }
	number := func() int32 {
		n, err := r.VarInt()
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	checkWindow := func() {
		if id := number(); id <= 0 || id != v.window {
			t.Fatalf("unexpected window %d want %d on %s", id, v.window, v.peer.Username())
		}
	}
	// Existing cases use bare counts for iron ingots. Name other
	// stacks explicitly so swaps between payment types stay visible.
	stackLabel := func() string {
		stack, err := readSlotBB(r)
		if err != nil {
			t.Fatal(err)
		}
		if stack.Empty() {
			return "0"
		}
		name, ok := world.ItemName(stack.ID)
		if !ok || stack != (server.ItemStack{ID: stack.ID, Count: stack.Count}) {
			t.Fatalf("unexpected stack %+v", stack)
		}
		if name == "iron_ingot" {
			return fmt.Sprint(stack.Count)
		}
		return fmt.Sprintf("%s*%d", name, stack.Count)
	}
	switch p.ID {
	case server.IDPlayOpenScreen:
		w, kind := number(), number()
		if w != v.window+1 || kind != 9 {
			t.Fatalf("open %d kind %d after %d", w, kind, v.window)
		}
		v.window = w
		emit("open")
		return
	case server.IDPlayContainerContent:
		checkWindow()
		v.state = number()
		if v.state != 1 || number() != 37 {
			t.Fatalf("unexpected full content %x", p.Data)
		}
		for i := 0; i < 37; i++ {
			want := v.initial[i]
			if want == "" {
				want = "0"
				if i == 1 {
					want = "5"
				}
			}
			if got := stackLabel(); got != want {
				t.Fatalf("%s initial slot %d has %s want %s", v.peer.Username(), i, got, want)
			}
		}
		if stackLabel() != "0" {
			t.Fatal("nonempty cursor on open")
		}
		emit("content")
	case server.IDPlayContainerProperty:
		checkWindow()
		index, a := r.Short()
		value, b := r.Short()
		if a != nil || b != nil {
			t.Fatalf("short property %x", p.Data)
		}
		emit("p%d=%d", index, value)
	case server.IDPlayContainerSlot:
		checkWindow()
		state := number()
		slot, err := r.Short()
		if err != nil || state != v.state+1 {
			t.Fatalf("slot at state %d after %d: %x", state, v.state, p.Data)
		}
		v.state = state
		emit("s%d=%s", slot, stackLabel())
	case server.IDPlaySetCursorItem:
		emit("cursor=%s", stackLabel())
	case server.IDPlayBlockChangedAck:
		emit("ack=%d", number())
	case server.IDPlayUpdateMobEffect:
		id, effect, amp, duration := number(), number(), number(), number()
		flags, err := r.Byte()
		if err != nil || id != v.peer.EntityID {
			t.Fatalf("bad effect %x", p.Data)
		}
		name, ok := server.MobEffectName(effect)
		if !ok {
			t.Fatalf("unknown effect %d", effect)
		}
		emit("%s/%d/%d/%d", name, amp, duration, flags)
	case server.LatestVersion().IDs.PlaySound:
		id, category := number(), number()
		x, a := r.Int()
		y, b := r.Int()
		z, c := r.Int()
		vol, d := r.Float()
		pitch, e := r.Float()
		seed, f := r.Long()
		valid := z == 68 && vol == 1 && pitch == 1
		if id == 350 || id == 348 {
			// The replacement fixture also opens the chest one block north.
			valid = z == 60 && vol == .5 && pitch >= .9 && pitch < 1
		}
		if a != nil || b != nil || c != nil || d != nil || e != nil || f != nil || x != 68 || y != -476 || category != 4 || !valid {
			t.Fatalf("unexpected sound %x", p.Data)
		}
		v.seeds = append(v.seeds, seed)
		emit("sound=%d", id)
	case server.IDPlaySpawnEntity:
		item, _ := server.EntityTypeID("item")
		if x, ok := fwDecodeSpawn(fwPkt{id: p.ID, data: p.Data}); !ok || x.typ == item {
			t.Fatalf("unexpected drop %x", p.Data)
		}
		return
	case server.IDPlayContainerClose:
		t.Fatalf("unexpected server close %x", p.Data)
	default:
		return
	}
	if r.Remaining() != 0 {
		t.Fatalf("trailing bytes on %x: %x", p.ID, p.Data)
	}
}

func (p *beaconPairBB) expect(label string, first, second []string) {
	p.a.t.Helper()
	for i, v := range []*beaconViewerBB{p.a, p.b} {
		v.waitPlayerFrames("BeaconTicks", 3)
		want := first
		if i == 1 {
			want = second
		}
		if !slices.Equal(v.events, want) {
			v.t.Fatalf("%s %s events %v want %v", label, v.peer.Username(), v.events, want)
		}
		v.events = nil
	}
	if !slices.Equal(p.a.seeds, p.b.seeds) {
		p.a.t.Fatalf("%s sound seeds differ %v %v", label, p.a.seeds, p.b.seeds)
	}
	p.a.seeds, p.b.seeds = nil, nil
}

func (p *beaconPairBB) open(v *beaconViewerBB, seq, levels int32) {
	v.t.Helper()
	p.openPowers(v, seq, levels, 0, 0)
}

func sendBeaconUseBB(v *combatClock, z, hand, seq int32) {
	v.t.Helper()
	sendMenuUseBB(v, 8, z, hand, seq)
}

func sendMenuUseBB(v *combatClock, x, z, hand, seq int32) {
	v.t.Helper()
	var b protocol.Buffer
	b.VarInt(hand)
	b.Position(x, -60, z)
	b.VarInt(1)
	b.Float(.5)
	b.Float(1)
	b.Float(.5)
	b.Bool(false)
	b.Bool(false)
	b.VarInt(seq)
	sendChatWirePacket(v.t, v.peer, server.IDPlayUseItemOnSB, b.Bytes())
}

func (p *beaconPairBB) openPowers(v *beaconViewerBB, seq, levels, primary, secondary int32) {
	v.t.Helper()
	sendBeaconUseBB(v.combatClock, 8, 0, seq)
	events := []string{"open", "content", fmt.Sprintf("p0=%d", levels), fmt.Sprintf("p1=%d", primary), fmt.Sprintf("p2=%d", secondary), fmt.Sprintf("ack=%d", seq)}
	if v == p.a {
		p.expect("open first", events, nil)
	} else {
		p.expect("open second", nil, events)
	}
}
func (p *beaconPairBB) close(v *beaconViewerBB) {
	v.t.Helper()
	var b protocol.Buffer
	b.VarInt(v.window)
	sendChatWirePacket(v.t, v.peer, server.IDPlayCloseContainerSB, b.Bytes())
	p.expect("close", nil, nil)
}
func (p *beaconPairBB) take() {
	p.a.t.Helper()
	sendStaleCollectClick(p.a.t, p.a.peer, p.a.window, p.a.state, 1, 0)
	p.expect("take ingots", []string{"s1=0", "cursor=5"}, nil)
}
func (p *beaconPairBB) pay(left int) {
	p.a.t.Helper()
	sendStaleCollectClick(p.a.t, p.a.peer, p.a.window, p.a.state, 0, 0)
	events := []string{"s0=1"}
	if left > 0 {
		events = append(events, fmt.Sprintf("cursor=%d", left))
	}
	p.expect("pay", events, nil)
}

func (p *beaconPairBB) checkBlock(level int, primary, secondary string) {
	t := p.a.t
	t.Helper()
	args := p.a.command("data get block 8 -60 8", "commands.data.block.query")
	if len(args) != 4 {
		t.Fatalf("missing beacon data %v", args)
	}
	r := snbtReader{s: mobKBComponentTextBB(args[3])}
	data, _ := r.value().(map[string]any)
	effect := func(name string) any {
		if name == "" {
			return nil
		}
		return "minecraft:" + name
	}
	if r.truncated || data["id"] != "minecraft:beacon" || data["Levels"] != float64(level) || data["primary_effect"] != effect(primary) || data["secondary_effect"] != effect(secondary) || data["Items"] != nil {
		t.Fatalf("expected level %d powers %q / %q, got %v", level, primary, secondary, data)
	}
}

func (v *beaconViewerBB) submit(primary, secondary string) {
	t := v.t
	t.Helper()
	var b protocol.Buffer
	for _, name := range []string{primary, secondary} {
		b.Bool(name != "")
		if name == "" {
			continue
		}
		id, ok := server.MobEffectID(name)
		if !ok {
			t.Fatalf("missing effect %q", name)
		}
		b.VarInt(id)
	}
	sendChatWirePacket(t, v.peer, server.IDPlaySetBeaconSB, b.Bytes())
}

func (p *beaconPairBB) choose(level int, primary, secondary string, props ...string) {
	p.a.t.Helper()
	p.a.submit(primary, secondary)
	p.expect("commit "+primary+"/"+secondary, append([]string{"sound=156", "s0=0"}, props...), append([]string{"sound=156"}, props...))
	p.checkBlock(level, primary, secondary)
}

func (p *beaconPairBB) cycle(want ...string) {
	p.a.t.Helper()
	p.a.advance(80)
	p.b.age = p.a.age
	p.expect("one rescan", want, want)
}

func TestBeaconPrivatePaymentParity(t *testing.T) {
	withBeaconPairBB(t, "iron_block", func(p *beaconPairBB) {
		p.checkBlock(4, "", "")
		p.open(p.a, 1, 4)
		p.take()
		p.pay(4)
		// Closing the second window must leave the first payment intact.
		p.open(p.b, 2, 4)
		p.close(p.b)
		p.open(p.b, 3, 4)
		// Each of these keeps both the connection and the payment alive.
		for _, boost := range []string{"speed", "haste", "resistance", "jump_boost", "strength"} {
			p.a.submit("", boost)
			p.expect("boost without primary "+boost, nil, nil)
			p.checkBlock(4, "", "")
		}
		p.choose(4, "speed", "speed", "p1=1", "p2=1")
		p.pay(3)
		p.choose(4, "speed", "speed")
		p.pay(2)
		p.choose(4, "haste", "regeneration", "p1=3", "p2=10")
		p.cycle("haste/0/340/15", "regeneration/0/340/15", "sound=154")
		p.cycle("haste/0/340/7", "regeneration/0/340/7", "sound=154")
		p.pay(1)
		p.choose(4, "", "regeneration", "p1=0")
		p.pay(0)
		p.choose(4, "", "", "p2=0")
		p.close(p.a)
		p.close(p.b)
	})
}

func TestBeaconTierEffectsParity(t *testing.T) {
	withBeaconPairBB(t, "stone", func(p *beaconPairBB) {
		p.checkBlock(0, "", "")
		p.open(p.a, 1, 0)
		p.open(p.b, 2, 0)
		p.take()
		p.pay(4)
		p.choose(0, "", "")
		for i, row := range []struct {
			primary, prop string
			rescan        []string
		}{
			{"speed", "p1=1", []string{"sound=154", "sound=153", "p0=1"}},
			{"resistance", "p1=11", []string{"speed/0/260/15", "sound=154", "p0=2"}},
			{"strength", "p1=5", []string{"resistance/0/300/15", "sound=154", "p0=3"}},
			{"haste", "p1=3", []string{"strength/0/340/15", "sound=154", "p0=4"}},
		} {
			y := -61 - i
			p.a.command(fmt.Sprintf("fill 4 %d 4 12 %d 12 iron_block", y, y), "commands.fill.success")
			p.cycle(row.rescan...)
			p.pay(3 - i)
			p.choose(i+1, row.primary, "", row.prop)
		}
		p.cycle("haste/0/340/15", "sound=154")
		p.a.command("setblock 8 -61 8 stone", "commands.setblock.success")
		p.cycle("sound=155", "p0=0")
		p.checkBlock(0, "haste", "")
		p.close(p.a)
		p.close(p.b)
	})
}
