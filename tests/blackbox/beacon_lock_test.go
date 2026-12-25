//go:build blackbox

package blackbox

import (
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Observe both the actor and a nearby player. An action bar belongs
// only to the actor, while the sound and its seed reach both players.
type lockProbeBB struct {
	unopened     bool
	p            *beaconPairBB
	seq, window  int32
	title        any
	kind, soundX int32
	tag          map[string]any
}

func newLockProbeBB(p *beaconPairBB) *lockProbeBB {
	l := &lockProbeBB{p: p, kind: 9, soundX: 68}
	for _, v := range []*beaconViewerBB{p.a, p.b} {
		v.extra = append(v.extra, server.IDPlayBlockEntityData, server.LatestVersion().IDs.PlayActionBarText)
		v.observe = func(q conformance.Packet) { l.record(v, q) }
	}
	return l
}

func (l *lockProbeBB) record(v *beaconViewerBB, q conformance.Packet) {
	t := v.t
	t.Helper()
	emit := func(label string) { v.events = append(v.events, label) }
	r := protocol.NewPacketReader(q.Data)
	number := func() int32 {
		val, err := r.VarInt()
		if err != nil {
			t.Fatalf("packet 0x%x %x: %v", q.ID, q.Data, err)
		}
		return val
	}
	switch q.ID {
	case server.IDPlayBlockEntityData:
		if l.tag == nil {
			return
		}
		x, y, z, err := r.Position()
		if err != nil || x != 8 || y != -60 || z != 8 || number() != 15 {
			t.Fatalf("unexpected block entity %x", q.Data)
		}
		checkBeaconTagBB(t, r, l.tag)
		emit("block")
	case server.IDPlaySystemChatCB:
		if len(q.Data) == 0 || q.Data[len(q.Data)-1] != 1 {
			return
		}
		if l.unopened {
			checkBeaconTagBB(t, protocol.NewPacketReader(q.Data[:len(q.Data)-1]), map[string]any{"translate": "container.spectatorCantOpen", "color": "red"})
			emit("unopened")
			return
		}
		typ := byte(nbt.TagCompound)
		if _, ok := l.title.(string); ok {
			typ = nbt.TagString
		}
		want := map[string]any{"translate": "container.isLocked", "with": nbt.List{Elem: typ, Items: []any{l.title}}}
		checkBeaconTagBB(t, protocol.NewPacketReader(q.Data[:len(q.Data)-1]), want)
		emit("denied")
		return
	case server.LatestVersion().IDs.PlayActionBarText:
		t.Fatalf("unexpected standalone action bar %x", q.Data)
	case server.LatestVersion().IDs.PlaySound:
		if number() != 349 {
			return
		}
		if number() != 4 {
			t.Fatalf("lock sound category %x", q.Data)
		}
		for _, want := range []int32{l.soundX, -476, 68} {
			if n, err := r.Int(); err != nil || n != want {
				t.Fatalf("lock sound source %x", q.Data)
			}
		}
		vol, a := r.Float()
		pitch, b := r.Float()
		seed, c := r.Long()
		if a != nil || b != nil || c != nil || vol != 1 || pitch != 1 {
			t.Fatalf("bad lock sound %x", q.Data)
		}
		v.seeds = append(v.seeds, seed)
		emit("lock")
	case server.IDPlayOpenScreen:
		if number() != l.window || number() != l.kind {
			t.Fatalf("open %x expected window %d kind %d", q.Data, l.window, l.kind)
		}
		checkBeaconTagBB(t, r, l.title)
		emit("open")
	case server.IDPlayContainerClose:
		t.Fatalf("unexpected server close %x", q.Data)
	case server.IDPlayContainerContent:
		if number() != l.window || number() != 1 {
			t.Fatalf("initial content %x", q.Data)
		}
		emit("content")
		return
	case server.IDPlayBlockChangedAck:
		if number() != l.seq {
			t.Fatalf("ack %x expected %d", q.Data, l.seq)
		}
		emit("ack")
	default:
		return
	}
	if r.Remaining() != 0 {
		t.Fatalf("trailing bytes in 0x%x %x", q.ID, q.Data)
	}
}

func (l *lockProbeBB) put(input string, name any, lock map[string]any) {
	a := l.p.a
	a.t.Helper()
	a.command("setblock 8 -60 8 air", "commands.setblock.success")
	l.p.expect("remove", nil, nil)
	l.tag = map[string]any{"Levels": int32(0)}
	l.title = name
	if name == nil {
		l.title = map[string]any{"translate": "container.beacon"}
	} else {
		l.tag["CustomName"] = name
	}
	if lock != nil {
		l.tag["lock"] = lock
	}
	a.command("setblock 8 -60 8 beacon"+input, "commands.setblock.success")
	l.p.expect("place "+input, []string{"block"}, []string{"block"})
	l.tag = nil
}

func (l *lockProbeBB) key(item string) {
	l.p.a.t.Helper()
	l.p.a.command("item replace entity @s weapon.mainhand with "+item, "commands.item.entity.set.success.single")
}

func (l *lockProbeBB) use(label string, hand int32, allow bool) {
	l.p.a.t.Helper()
	l.useAt(label, 8, hand, allow)
}

func (l *lockProbeBB) useAt(label string, x, hand int32, allow bool) {
	a := l.p.a
	a.t.Helper()
	if hand == 0 {
		l.window++
	}
	l.seq++
	sendMenuUseBB(a.combatClock, x, 8, hand, l.seq)
	if hand != 0 {
		l.p.expect(label, []string{"ack"}, nil)
	} else if allow {
		l.p.expect(label, []string{"open", "content", "ack"}, nil)
		var close protocol.Buffer
		close.VarInt(l.window)
		sendChatWirePacket(a.t, a.peer, server.IDPlayCloseContainerSB, close.Bytes())
		l.p.expect("close "+label, nil, nil)
	} else {
		l.p.expect(label, []string{"denied", "lock", "ack"}, []string{"lock"})
	}
}

func TestBeaconLockParity(t *testing.T) {
	withBeaconPairBB(t, "stone", func(p *beaconPairBB) {
		l := newLockProbeBB(p)
		a := p.a
		l.put(`{lock:{items:"stick"}}`, nil, map[string]any{"items": "minecraft:stick"})
		l.use("empty", 0, false)
		a.command("item replace entity @s weapon.offhand with stick", "commands.item.entity.set.success.single")
		l.use("off hand", 1, false)
		l.use("wrong hand", 0, false)
		l.key("stick")
		l.use("main hand", 0, true)
		l.use("off hand with key", 1, false)
		l.put(`{CustomName:{text:"Moon",color:"aqua"},lock:{components:{custom_name:"Key"}}}`,
			map[string]any{"text": "Moon", "color": "aqua"},
			map[string]any{"components": map[string]any{"minecraft:custom_name": "Key"}})
		l.use("no name", 0, false)
		l.key(`stick[custom_name="Key"]`)
		l.use("plain key", 0, true)
		l.key(`stick[custom_name={text:"Key",italic:false}]`)
		l.use("styled key", 0, false)
		a.command("gamemode spectator @s", "commands.gamemode.success.self")
		l.use("spectator", 0, true)
		a.command("gamemode creative @s", "commands.gamemode.success.self")
		l.tag = map[string]any{"Levels": int32(0), "CustomName": l.title}
		a.command("data remove block 8 -60 8 lock", "commands.data.block.modified")
		p.expect("remove lock", []string{"block"}, []string{"block"})
		l.tag = nil
		l.use("removed", 0, true)
		l.put(`{lock:"Key",Lock:"Key"}`, nil, nil)
		l.use("legacy strings", 0, true)
	})
}

func TestBeaconLockItemsParity(t *testing.T) {
	withBeaconPairBB(t, "stone", func(p *beaconPairBB) {
		l := newLockProbeBB(p)
		for _, q := range []struct {
			rule  string
			saved map[string]any
			empty bool
			held  string
			allow bool
		}{
			{`{items:["stick","feather"],count:{min:2,max:3}}`, map[string]any{"items": nbt.List{Elem: nbt.TagString, Items: []any{"minecraft:stick", "minecraft:feather"}}, "count": map[string]any{"min": int32(2), "max": int32(3)}}, false, "feather 2", true},
			{`{items:["stick","unknown"]}`, map[string]any{"items": "minecraft:stick"}, false, "stick", true},
			{`{items:[]}`, map[string]any{"items": nbt.List{Elem: nbt.TagEnd, Items: []any{}}}, false, "stick", false},
			{`{items:"air"}`, map[string]any{"items": "minecraft:air"}, true, "stick", false},
			{`{items:"#planks"}`, map[string]any{"items": "#minecraft:planks"}, false, "oak_planks", true},
			{`{items:"#test:missing"}`, map[string]any{}, true, "stick", true},
			{`{count:{min:1,max:1}}`, map[string]any{"count": int32(1)}, false, "stick 2", false},
			{`{count:{min:3,max:1}}`, map[string]any{}, true, "stick 2", true},
			{`{components:{damage:0}}`, map[string]any{"components": map[string]any{"minecraft:damage": int32(0)}}, false, "wooden_sword", true},
			{`{components:{max_stack_size:64}}`, map[string]any{"components": map[string]any{"minecraft:max_stack_size": int32(64)}}, false, "stick", true},
			{`{components:{custom_data:{key:3}}}`, map[string]any{"components": map[string]any{"minecraft:custom_data": map[string]any{"key": int32(3)}}}, false, "stick[custom_data={key:3,x:2}]", false},
			{`{predicates:{custom_data:{key:3}}}`, map[string]any{"predicates": map[string]any{"minecraft:custom_data": "{key:3}"}}, false, "stick[custom_data={key:3,x:2}]", true},
			{`{predicates:{damage:{damage:{min:2}}}}`, map[string]any{"predicates": map[string]any{"minecraft:damage": map[string]any{"damage": map[string]any{"min": int32(2)}}}}, false, "wooden_sword[damage=3]", true},
		} {
			p.a.t.Logf("lock %s", q.rule)
			l.put(`{CustomName:"Gate",lock:`+q.rule+`}`, "Gate", q.saved)
			l.key("air")
			l.use(q.rule+" empty", 0, q.empty)
			l.key(q.held)
			l.use(q.rule+" "+q.held, 0, q.allow)
		}
	})
}
