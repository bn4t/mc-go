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

// A burning stand updates its fire bit and health together. It never
// sends a living damage event or starts the normal hurt cooldown.
func TestArmorStandBurnWireParity(t *testing.T) {
	runMobAirProbe(t, "StandFire", func(p *mobAirProbe) {
		t := p.t
		const lit = "000001ff"
		const clearFire = "000000ff"
		const normal = "040801050801090341a00000ff"
		cases := []struct {
			extra, pair, first, off string
			fire, hurt              int16
			invisible               int8
			initial, after          float32
		}{
			{"", normal, "000001090341800000ff", clearFire, 40, 3, 0, 20, 16},
			{",Marker:1b", "040801050801090341a000000f0010ff", lit, clearFire, 20, 0, 0, 20, 20},
			{",Invulnerable:1b", normal, lit, clearFire, 20, 0, 0, 20, 20},
			{",Invisible:1b", "000020040801050801090341a00000ff", "000021ff", "000020ff", 20, 0, 1, 20, 20},
			{",Small:1b", "040801050801090340c000000f0001ff", "000001090340000000ff", clearFire, 20, 0, 0, 6, 2},
			{"", "040801050801090340980000ff", "00000109033f400000ff", clearFire, 20, 0, 0, 4.75, .75},
		}
		ids := make([]int32, len(cases))
		seen := make([][]string, len(cases))
		var frame int32
		watch := func(q conformance.Packet) {
			r := protocol.NewPacketReader(q.Data)
			switch q.ID {
			case server.IDPlayUpdateScore:
				who, a := r.String()
				obj, b := r.String()
				n, c := r.VarInt()
				if a != nil || b != nil || c != nil {
					t.Fatal("malformed frame", q)
				}
				if who == p.client.Username() && obj == "FireClock" {
					if frame != 0 && n != frame+1 {
						t.Fatalf("player score gap %d to %d", frame, n)
					}
					frame = n
				}
			case server.IDPlayEntityMetadata, server.IDPlayDamageEvent:
				id, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				i := slices.Index(ids, id)
				if i < 0 {
					return
				}
				if q.ID == server.IDPlayDamageEvent {
					t.Fatalf("damage event for stand %d: %x", i, q.Data)
				}
				seen[i] = append(seen[i], fmt.Sprintf("%x", q.Data[len(q.Data)-r.Remaining():]))
			case server.IDPlayRemoveEntity:
				n, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				for range n {
					id, err := r.VarInt()
					if err != nil || slices.Contains(ids, id) {
						t.Fatalf("unexpected removal %x", q.Data)
					}
				}
			}
		}
		check := func(i int, want ...string) {
			t.Helper()
			if !slices.Equal(seen[i], want) {
				t.Fatalf("tick %d stand %d metadata %v want %v", p.tick, i, seen[i], want)
			}
			seen[i] = nil
		}
		state := func(i int, fire, hurt int16, hp float32, inv int8) {
			t.Helper()
			data := p.query(ids[i], watch)
			if data["Fire"] != fire || data["HurtTime"] != hurt || data["Health"] != hp || data["Invisible"] != inv || data["DeathTime"] != int16(0) {
				t.Fatalf("tick %d stand %d fire/hurt/HP/invisible/death %v/%v/%v/%v/%v want %v/%v/%v/%v/0", p.tick, i, data["Fire"], data["HurtTime"], data["Health"], data["Invisible"], data["DeathTime"], fire, hurt, hp, inv)
			}
		}
		for i, c := range cases {
			key := fmt.Sprintf("stand%d", i)
			extra := fmt.Sprintf("NoGravity:1b,Health:%gf,Fire:%ds,HurtTime:%ds%s", c.initial, c.fire, c.hurt, c.extra)
			p.spawn(key, "armor_stand", float64(i*3)-2.5, -60, extra)
			ids[i] = p.ids[key]
			state(i, c.fire, c.hurt, c.initial, c.invisible)
			if len(seen[i]) < 2 {
				waitNoteUsePacket(t, p.ctx, p.client, "initial stand flags", func(q conformance.Packet) bool { watch(q); return len(seen[i]) >= 2 })
			}
			check(i, c.pair, c.pair)
		}
		movingBorderReply(t, p.command("scoreboard objectives add FireClock minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
		movingBorderReply(t, p.command("scoreboard objectives setdisplay sidebar FireClock"), "commands.scoreboard.objectives.display.set")
		settle := func() {
			t.Helper()
			if frame == 0 {
				waitNoteUsePacket(t, p.ctx, p.client, "stand clock", func(q conformance.Packet) bool { watch(q); return frame > 0 })
			}
			end := frame + 4
			waitNoteUsePacket(t, p.ctx, p.client, "stand update", func(q conformance.Packet) bool { watch(q); return frame >= end })
		}
		for _, tick := range []int{1, 19, 20, 21, 39, 40, 41} {
			p.stepWatching(tick-p.tick, watch)
			settle()
			for i, c := range cases {
				hp := c.after
				var want []string
				switch {
				case tick == 1:
					want = []string{c.first}
				case tick == int(c.fire):
					want = []string{c.off}
				case i == 0 && tick == 21:
					want = []string{"090341400000ff"}
				}
				if i == 0 && tick >= 21 {
					hp = 12
				}
				state(i, max(0, c.fire-int16(tick)), max(0, c.hurt-int16(tick)), hp, c.invisible)
				check(i, want...)
			}
		}
		// An ignition source first sets the timer. Repeated contact takes
		// a small fixed amount even though both command replies report failure.
		const direct = 4
		for i, kind := range []string{"in_fire", "campfire"} {
			notePowerCommand(t, p.ctx, p.client, "damage @e[tag=stand4,limit=1] 1.25 minecraft:"+kind, "commands.damage.invulnerable", fmt.Sprintf("contact%d", i), watch)
			settle()
			if i == 0 {
				state(direct, 100, 0, 2, 0)
				check(direct)
			} else {
				state(direct, 100, 0, 1.85, 0)
				check(direct, "09033feccccdff")
			}
		}
		// Remove invisibility with the world frozen, then hit the same
		// entity. The command reports failure even when health changes.
		const hidden = 3
		notePowerCommand(t, p.ctx, p.client, "data remove entity @e[tag=stand3,limit=1] Invisible", "commands.data.entity.modified", "visible", watch)
		state(hidden, 0, 0, 20, 0)
		settle()
		check(hidden, clearFire)
		for i, hp := range []float32{16, 12} {
			label := fmt.Sprintf("burn%d", i)
			notePowerCommand(t, p.ctx, p.client, "damage @e[tag=stand3,limit=1] 1.25 minecraft:on_fire", "commands.damage.invulnerable", label, watch)
			state(hidden, 0, 0, hp, 0)
			settle()
			check(hidden, []string{"090341800000ff", "090341400000ff"}[i])
		}
	})
}
