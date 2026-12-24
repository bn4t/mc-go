//go:build blackbox

package blackbox

import (
	"fmt"
	"math"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Three separate pairs. Both brains run in the first, only one in the
// second, neither in the third. Derive the random birth ticks from the
// kids' ages, and check the cooldown of each parent against its own kid.
func TestGoatBreedingParity(t *testing.T) {
	runMobAirProbe(t, "GoatBreeding", func(p *mobAirProbe) {
		t := p.t
		p.command("difficulty normal")
		p.command("gamerule minecraft:spawn_mobs false")
		var parents [6]int32
		for i := range parents {
			x, z := 10.5+float64(i%2), -17.5+float64(i/2)*18
			ai := 0
			if i >= 3 {
				ai = 1
			}
			cmd := fmt.Sprintf("summon goat %g -60 %g {HasLeftHorn:0b,HasRightHorn:0b,IsScreamingGoat:1b,InLove:600,PersistenceRequired:1b,NoAI:%db}", x, z, ai)
			if err := p.client.Command(cmd); err != nil {
				t.Fatal(err)
			}
			parents[i] = waitEntityAtBB(t, p.client, "goat", x, -60, z)
			d := p.query(parents[i], nil)
			if d["Age"] != int32(0) || d["InLove"] != int32(600) || d["IsScreamingGoat"] != int8(1) || d["HasLeftHorn"] != int8(0) || d["HasRightHorn"] != int8(0) {
				t.Fatalf("parent %d initial state %v", i, d)
			}
		}
		var kids [2]int32
		orbs := 0
		watch := func(q conformance.Packet) {
			if q.ID != server.IDPlaySpawnEntity {
				return
			}
			r := protocol.NewPacketReader(q.Data)
			id, _ := r.VarInt()
			r.UUID()
			typ, err := r.VarInt()
			if err != nil {
				t.Fatal(err)
			}
			kind, _ := server.EntityTypeName(typ)
			switch kind {
			case "experience_orb":
				orbs++
			case "goat":
				r.Double()
				r.Double()
				z, err := r.Double()
				if err != nil {
					t.Fatal(err)
				}
				pair := int(math.Round((z + 17.5) / 18))
				if pair < 0 || pair >= len(kids) || kids[pair] != 0 {
					t.Fatalf("unexpected kid %d at z=%g, kids=%v", id, z, kids)
				}
				kids[pair] = id
			}
		}
		p.stepWatching(60, watch)
		if kids != [2]int32{} || orbs != 0 {
			t.Fatalf("premature births at tick 60, kids=%v orbs=%d", kids, orbs)
		}
		p.stepWatching(90, watch)
		if kids[0] == 0 || kids[1] == 0 || orbs != 2 {
			t.Fatalf("at tick 150, kids=%v orbs=%d", kids, orbs)
		}
		var elapsed [2]int32
		for i, id := range kids {
			d := p.query(id, watch)
			age, ok := d["Age"].(int32)
			elapsed[i] = age + 24000
			birth := 150 - elapsed[i]
			if !ok || birth < 61 || birth > 129 || d["InLove"] != int32(0) || d["IsScreamingGoat"] != int8(1) || d["HasLeftHorn"] != int8(1) || d["HasRightHorn"] != int8(1) || d["Health"] != float32(10) {
				t.Fatalf("pair %d birth tick %d kid %v", i, birth, d)
			}
		}
		for i, id := range parents {
			d := p.query(id, watch)
			age, ok := d["Age"].(int32)
			love, lo, hi := int32(450), int32(0), int32(0)
			if i < 4 {
				love = 0
				hi = 6000 - elapsed[i/2]
				lo = hi - 1
			}
			if !ok || age < lo || age > hi || d["InLove"] != love || d["HasLeftHorn"] != int8(0) || d["HasRightHorn"] != int8(0) {
				t.Fatalf("parent %d expected age %d..%d love %d got %v", i, lo, hi, love, d)
			}
		}
	})
}
