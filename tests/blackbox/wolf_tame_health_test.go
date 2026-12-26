//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Every interaction must be acknowledged. Failed rolls may only emit
// smoke. Capture the first successful roll and its tracker updates.
type wolfTameTrace struct {
	id      int32
	events  []byte
	packets []string
}

func (w *wolfTameTrace) observe(t *testing.T, d *combatClock) {
	t.Helper()
	d.observe = func(f conformance.Packet) {
		r := protocol.NewPacketReader(f.Data)
		switch f.ID {
		case server.IDPlaySpawnEntity:
			id, a := r.VarInt()
			_, b := r.UUID()
			typ, c := r.VarInt()
			kind, _ := server.EntityTypeName(typ)
			if a != nil || b != nil || c != nil {
				t.Fatal("short add")
			}
			if kind == "wolf" {
				if w.id != 0 || id <= 0 {
					t.Fatalf("unexpected wolf %d", id)
				}
				w.id = id
			}
		case server.IDPlayEntityEvent:
			id, err := r.Int()
			if err != nil {
				t.Fatal(err)
			}
			if w.id != 0 && id == w.id {
				event, err := r.Byte()
				if err != nil || r.Remaining() != 0 || (event != 6 && event != 7) {
					t.Fatalf("unexpected event %x", f.Data)
				}
				w.events = append(w.events, event)
			}
		case server.IDPlayEntityMetadata, server.IDPlayUpdateAttributes:
			id, err := r.VarInt()
			if err != nil {
				t.Fatal(err)
			}
			if w.id != 0 && id == w.id {
				p, _ := r.Read(r.Remaining())
				w.packets = append(w.packets, fmt.Sprintf("%x/%x", f.ID, p))
			}
		}
	}
}

func (w *wolfTameTrace) tame(t *testing.T, d *combatClock, clock, actor, tag string, health int, mod string, delta int) {
	t.Helper()
	if w.id == 0 {
		t.Fatal("missing wolf add")
	}
	w.packets = nil
	var p protocol.Buffer
	p.VarInt(w.id)
	p.VarInt(0)
	p.VarInt(0)
	p.Bool(false)
	for attempt := 0; attempt < 96; attempt++ {
		if err := d.peer.SendPacket(server.IDPlayInteractSB, p.Bytes()); err != nil {
			t.Fatal(err)
		}
		d.waitPlayerFrames(clock, 1)
		if len(w.events) != attempt+1 {
			t.Fatalf("%s attempt %d events %v", tag, attempt+1, w.events)
		}
		if w.events[attempt] == 7 {
			break
		}
	}
	if w.events[len(w.events)-1] != 7 {
		t.Fatalf("%s did not tame", tag)
	}
	d.waitPlayerFrames(clock, 2)

	var meta, attrs protocol.Buffer
	meta.Byte(9)
	meta.Byte(3)
	meta.Float(float32(health))
	meta.Byte(18)
	meta.Byte(0)
	meta.Byte(4)
	meta.Byte(19)
	meta.Byte(13)
	meta.Bool(true)
	meta.UUID(server.OfflineUUID(actor))
	meta.Byte(255)
	attrs.VarInt(1)
	attrs.VarInt(23)
	attrs.Double(40)
	if mod == "" {
		attrs.VarInt(0)
	} else {
		attrs.VarInt(1)
		attrs.String(mod)
		attrs.Double(float64(delta))
		attrs.Byte(0)
	}
	want := []string{fmt.Sprintf("63/%x", meta.Bytes()), fmt.Sprintf("83/%x", attrs.Bytes())}
	if !slices.Equal(w.packets, want) {
		t.Fatalf("%s tame packets %v want %v", tag, w.packets, want)
	}

	d.observe = nil
}

// Keep the world still during the actual bone interactions. A successful
// roll must change the attribute instance as well as the displayed health.
// Then admit world ticks, reload the record and finally clear the owner.
func TestWolfTameHealthWireParity(t *testing.T) {
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		const clock = "tameclock"
		d.waitForEntityTicks([2]int32{})
		d.command("scoreboard objectives add "+clock+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		d.waitForPlayerClock(clock)
		d.command("item replace entity RelPilot weapon.mainhand with bone 64", "commands.item.entity.set.success.single")
		d.extra = []int32{server.IDPlayUpdateAttributes}
		for i, tc := range []struct {
			fields string
			wild   int
			mod    string
			delta  int
			health int
		}{
			{"", 8, "", 0, 40},
			{",Health:2f", 2, "", 0, 40},
			{",Health:11f,attributes:[{id:max_health,base:13d}]", 11, "", 0, 40},
			{",Health:7f,attributes:[{id:max_health,base:12d,modifiers:[{id:'test:six',amount:6d,operation:'add_value'}]}]", 7, "test:six", 6, 40},
			{",Health:5f,attributes:[{id:max_health,base:9d,modifiers:[{id:'test:penalty',amount:-4d,operation:'add_value'}]}]", 5, "test:penalty", -4, 36},
		} {
			var trace wolfTameTrace
			trace.observe(t, d)
			tag := fmt.Sprintf("Wild%d", i)
			sel := "@e[tag=" + tag + ",limit=1]"
			get := "data get entity " + sel + " "
			base := get + `attributes[{id:"minecraft:max_health"}].base`
			relReplies(t, d, "summon wolf 4.5 -60 8.5 {Tags:["+tag+"],NoAI:1b,NoGravity:1b"+tc.fields+"}", "commands.summon.success")
			d.waitPlayerFrames(clock, 2)
			relData(t, d, base, "8.0d")
			relData(t, d, get+"Health", fmt.Sprintf("%d.0f", tc.wild))
			trace.tame(t, d, clock, "RelPilot", tag, tc.health, tc.mod, tc.delta)
			relData(t, d, get+"Owner", relPlayerUUID("RelPilot"))
			relData(t, d, get+"Sitting", "1b")
			check := func(wantBase string, hp int) {
				t.Helper()
				relData(t, d, base, wantBase)
				relData(t, d, get+"Health", fmt.Sprintf("%d.0f", hp))
				if tc.mod != "" {
					relData(t, d, get+`attributes[{id:"minecraft:max_health"}].modifiers[0].amount`, fmt.Sprintf("%d.0d", tc.delta))
				}
			}
			check("40.0d", tc.health)
			d.advance(3)
			check("40.0d", tc.health)
			relReplies(t, d, "data merge entity "+sel+" {Silent:1b}", "commands.data.entity.modified")
			check("40.0d", tc.health)
			relReplies(t, d, "data remove entity "+sel+" Owner", "commands.data.entity.modified")
			check("8.0d", tc.health)
			d.advance(1)
			check("8.0d", 8+tc.delta)
		}
	})
}
