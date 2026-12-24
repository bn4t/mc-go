//go:build blackbox

package blackbox

import (
	"encoding/binary"
	"fmt"
	"math"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// An injured, stationary equine can heal even with NoAI and
// Invulnerable. The roll is random, so compare qualifying bodies,
// signed timer state and one-point updates, never exact RNG streams.
func TestEquinePassiveRecoveryParity(t *testing.T) {
	runMobAirProbe(t, "EquineProbe", func(p *mobAirProbe) {
		t, c := p.t, p.client
		kinds := []string{"camel", "horse", "llama", "cow", "camel_husk", "skeleton_horse", "zombie_horse", "donkey", "trader_llama", "mule"}
		lanes := []struct {
			value string
			death int16
		}{
			{"1s", 1}, {"-1.2d", -2}, {"65537", 1}, {"65536", 0}, {"0s", 0}, {"'wrong'", 0}, {"0b", 0}, {"0.8d", 0},
		}
		type body struct {
			kind   string
			death  int16
			health float32
		}
		bodies := map[int32]*body{}
		p.command("tick rate 180")
		for i, kind := range kinds {
			for j, lane := range lanes {
				tag := fmt.Sprintf("h%d_%d", i, j)
				x, z := 3*float64(j)-1.5, 3*float64(i)+.5
				if err := c.Command(fmt.Sprintf("summon %s %g -60 %g {Tags:[%q],NoAI:1b,NoGravity:1b,Silent:1b,PersistenceRequired:1b,Health:4f,Invulnerable:1b,Age:5000,DeathTime:%s}", kind, x, z, tag, lane.value)); err != nil {
					t.Fatal(err)
				}
				id := waitEntityAtBB(t, c, kind, x, -60, z)
				p.ids[tag] = id
				bodies[id] = &body{kind, lane.death, 4}
			}
		}
		healed := map[string]bool{}
		updates := 0
		observe := func(q conformance.Packet) {
			if q.ID != server.IDPlayEntityMetadata {
				return
			}
			r := protocol.NewPacketReader(q.Data)
			id, err := r.VarInt()
			if err != nil {
				t.Fatal(err)
			}
			b := bodies[id]
			if b == nil || r.Remaining() != 7 {
				return
			}
			fields := q.Data[len(q.Data)-7:]
			if fields[0] != 9 || fields[1] != 3 || fields[6] != 255 {
				return
			}
			hp := math.Float32frombits(binary.BigEndian.Uint32(fields[2:6]))
			if hp <= 4 {
				return
			}
			if b.kind == "cow" || b.death != 0 || hp != float32(int(hp)) {
				t.Fatalf("unexpected health metadata %s %d DeathTime %d: %g", b.kind, id, b.death, hp)
			}
			updates++
		}
		// Five independent eligible bodies per species. Even 4,200 ticks
		// without a single successful roll is below 1e-10 per species.
		for {
			for id, b := range bodies {
				data := p.query(id, observe)
				hp, ok := data["Health"].(float32)
				var age any = int32(5000 - p.tick)
				if b.kind == "camel_husk" {
					// The adult-only camel husk omits Age from its live save.
					age = nil
				}
				if !ok || hp != float32(int(hp)) || hp < b.health || data["DeathTime"] != b.death || data["Age"] != age {
					t.Fatalf("%s %d tick %d expected death %d and health >= %g, got health %v death %v age %v", b.kind, id, p.tick, b.death, b.health, hp, data["DeathTime"], data["Age"])
				}
				if hp > 4 {
					if p.tick == 0 || b.death != 0 || b.kind == "cow" {
						t.Fatalf("unexpected recovery %s %d DeathTime %d hp %g", b.kind, id, b.death, hp)
					}
					healed[b.kind] = true
				}
				b.health = hp
			}
			if len(healed) == len(kinds)-1 && updates > 0 {
				break
			}
			if p.tick >= 4200 {
				t.Fatalf("after %d ticks healed %v, health updates %d", p.tick, healed, updates)
			}
			p.stepWatching(350, observe)
		}
		t.Logf("all nine equine types healed within %d ticks; %d health updates", p.tick, updates)
		const target = "@e[tag=h0_0,limit=1]"
		p.command("data merge entity " + target + " {DeathTime:56s,Health:32f,Invulnerable:0b,Fire:40s}")
		p.at(p.tick + 42)
		d := p.query(p.ids["h0_0"], nil)
		if d["Health"] != float32(30) || d["DeathTime"] != int16(56) || d["Fire"] != int16(0) || d["Age"] != int32(5000-p.tick) {
			t.Fatalf("live camel after burn: health %v death %v fire %v age %v", d["Health"], d["DeathTime"], d["Fire"], d["Age"])
		}
		p.command("data remove entity " + target + " DeathTime")
		if d := p.query(p.ids["h0_0"], nil); d["DeathTime"] != int16(0) || d["Health"] != float32(30) {
			t.Fatalf("after remove: death %v health %v", d["DeathTime"], d["Health"])
		}
	})
}
