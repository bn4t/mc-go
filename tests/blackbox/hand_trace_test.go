//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Follow inventory, hand use and timers on the same owner's score stream.
// The world stays frozen. A delayed slot update can never be consumed as
// part of the next command's setup.
type handTrace struct {
	*mobAirProbe
	frame, seq, ack, state int32
	packets                []handPacket
	inventory              [46]string
	inspect                func(conformance.Packet, *protocol.PacketReader)
	seeds                  map[int64]bool
}

type handPacket struct {
	at   int32
	kind string
}

func runHandTrace(t *testing.T, name string, exercise func(*handTrace)) {
	t.Helper()
	runMobAirProbe(t, name, func(p *mobAirProbe) {
		t := p.t
		movingBorderReply(t, p.command("scoreboard objectives add UseFrame minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
		movingBorderReply(t, p.command("scoreboard objectives setdisplay sidebar UseFrame"), "commands.scoreboard.objectives.display.set")
		u := &handTrace{mobAirProbe: p, seeds: map[int64]bool{}}
		for i := range u.inventory {
			u.inventory[i] = "00"
		}
		u.until("owner scores", func() bool { return u.frame > 0 })
		exercise(u)
	})
}

func (u *handTrace) add(kind string) { u.packets = append(u.packets, handPacket{u.frame, kind}) }

func (u *handTrace) watch(q conformance.Packet) {
	t := u.t
	r := protocol.NewPacketReader(q.Data)
	switch q.ID {
	case server.IDPlayUpdateScore:
		who, a := r.String()
		obj, b := r.String()
		value, d := r.VarInt()
		if a != nil || b != nil || d != nil {
			t.Fatalf("score %x", q.Data)
		}
		if obj == "UseFrame" && who == u.client.Username() {
			if u.frame != 0 && value != u.frame+1 {
				t.Fatalf("player score skipped %d to %d", u.frame, value)
			}
			u.frame = value
		}
	case server.IDPlayContainerSlot, server.IDPlayContainerContent:
		menu, a := r.VarInt()
		next, b := r.VarInt()
		if a != nil || b != nil || menu != 0 || next < 0 || next > 32767 || u.state != 0 && next != (u.state+1)&32767 {
			t.Fatalf("menu %d state %d after %d", menu, next, u.state)
		}
		u.state = next
		if q.ID == server.IDPlayContainerSlot {
			slot, e := r.Short()
			if e != nil || slot < 0 || int(slot) >= len(u.inventory) {
				t.Fatalf("slot %x", q.Data)
			}
			if got := fmt.Sprintf("%x", q.Data[len(q.Data)-r.Remaining():]); got != u.inventory[slot] {
				t.Fatalf("slot %d got %s want %s", slot, got, u.inventory[slot])
			}
			u.add(fmt.Sprintf("slot %d", slot))
		} else {
			want := "2e" + strings.Join(u.inventory[:], "") + "00"
			if got := fmt.Sprintf("%x", q.Data[len(q.Data)-r.Remaining():]); got != want {
				t.Fatalf("inventory %s want %s", got, want)
			}
			u.add("inventory")
		}
	case server.IDPlaySetPlayerInventory:
		t.Fatalf("unexpected correction %x", q.Data)
	case server.LatestVersion().IDs.PlayCooldown:
		key, a := r.String()
		ticks, b := r.VarInt()
		if a != nil || b != nil || r.Remaining() != 0 {
			t.Fatalf("timer %x", q.Data)
		}
		u.add(fmt.Sprintf("%s %d", key, ticks))
	case server.IDPlayBlockChangedAck:
		seq, err := r.VarInt()
		if err != nil || r.Remaining() != 0 || seq != u.seq || seq != u.ack+1 {
			t.Fatalf("ack %x want %d after %d", q.Data, u.seq, u.ack)
		}
		u.ack = seq
		u.add("ack")
	default:
		if u.inspect != nil {
			u.inspect(q, r)
		}
	}
}

func (u *handTrace) until(label string, complete func() bool) {
	u.t.Helper()
	if !complete() {
		waitNoteUsePacket(u.t, u.ctx, u.client, label, func(q conformance.Packet) bool { u.watch(q); return complete() })
	}
}

func (u *handTrace) equip(hand int, item, wire string) {
	u.t.Helper()
	slot := []int{36, 45}[hand]
	u.inventory[slot] = wire
	cmd := "item replace entity @s weapon." + []string{"mainhand", "offhand"}[hand] + " with " + item
	if err := u.client.Command(cmd); err != nil {
		u.t.Fatal(err)
	}
	u.until(item, func() bool { return len(u.packets) > 0 })
	if len(u.packets) != 1 || u.packets[0].kind != fmt.Sprintf("slot %d", slot) {
		u.t.Fatalf("install %s got %v", item, u.packets)
	}
	u.packets = nil
}

func (u *handTrace) use(hand int) int32 {
	u.t.Helper()
	u.seq++
	var b protocol.Buffer
	b.VarInt(int32(hand))
	b.VarInt(u.seq)
	b.Float(180)
	b.Float(-70)
	sendChatWirePacket(u.t, u.client, server.IDPlayUseItemSB, b.Bytes())
	u.until("use acknowledgment", func() bool { return u.ack == u.seq })
	return u.frame
}

func (u *handTrace) expect(label string, at int32, want ...handPacket) {
	u.t.Helper()
	noteUseFence(u.t, u.ctx, u.client, fmt.Sprintf("hand-use-%d", u.seq), u.watch)
	for i := range u.packets {
		u.packets[i].at -= at
	}
	if !slices.Equal(u.packets, want) {
		u.t.Fatalf("%s after score %d got %v want %v", label, at, u.packets, want)
	}
	u.packets = nil
}

const handTimer = "[use_cooldown={seconds:0.8f,cooldown_group:'probe:key'}]"
const timerSuffix = "01001a3f4ccccd010970726f62653a6b6579"

func (u *handTrace) soundTail(r *protocol.PacketReader, vol float32, variable bool) {
	v, a := r.Float()
	pitch, b := r.Float()
	seed, d := r.Long()
	pitchOK := pitch == 1
	if variable {
		pitchOK = pitch >= .3333333 && pitch <= .5
	}
	if a != nil || b != nil || d != nil || !pitchOK || v != vol || r.Remaining() != 0 || u.seeds[seed] {
		u.t.Fatalf("sound volume %g pitch %g seed %d repeated %t", v, pitch, seed, u.seeds[seed])
	}
	u.seeds[seed] = true
}
