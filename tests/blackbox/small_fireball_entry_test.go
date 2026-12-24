//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// A ball can start inside a living body. Check who actually gets hit,
// the first impact frame and both source IDs, including the float-width
// boundary around the near villager's west face.
func TestSmallFireballEntryParity(t *testing.T) {
	runMobAirProbe(t, "OriginTest", func(p *mobAirProbe) {
		t, c := p.t, p.client
		movingBorderReply(t, p.command("gamemode survival"), "commands.gamemode.success.self")
		self := p.query(c.EntityID, nil)
		if pos := entityVectorBB(t, self, "Pos"); pos != [3]float64{8.5, -60, .5} || self["Health"] != float32(20) {
			t.Fatalf("shooter %v hp %v", pos, self["Health"])
		}
		type shot struct {
			x      float64
			victim int
			frame  int
			ids    [2]int32
			ball   int32
			seen   bool
		}
		lanes := []shot{
			{x: 8.5, victim: 1, frame: 5}, // player at the origin
			{x: 8.5, victim: 1, frame: 5},
			{x: 8.2, victim: 1, frame: 5},
			{x: 8.19, frame: 1},
			{x: 8, frame: 1},
			{x: 8.79, victim: 1, frame: 4},
			{x: 8.81, victim: 1, frame: 4},
			{x: 7.5, frame: 2},
			{x: 8.19999998, frame: 1},
			{x: 8.19999999, victim: 1, frame: 5},
			{x: 7.799999988079071, frame: 1},
		}
		byID := map[int32]*shot{}
		for i := range lanes {
			lane := &lanes[i]
			z := .5 + float64(2*i)
			for j, pos := range []float64{8.5, 11.5} {
				if i == 0 && j == 0 {
					lane.ids[j] = c.EntityID
				} else {
					if err := c.Command(fmt.Sprintf("summon villager %g -59.5 %g {NoAI:1b,NoGravity:1b,Silent:1b}", pos, z)); err != nil {
						t.Fatal(err)
					}
					lane.ids[j] = waitEntityAtBB(t, c, "villager", pos, -59.5, z)
				}
				byID[lane.ids[j]] = lane
			}
			// An integer coordinate would be centered by the command parser.
			if err := c.Command(fmt.Sprintf("summon small_fireball %.17f -58.4 %g {Motion:[0.4d,0d,0d]}", lane.x, z)); err != nil {
				t.Fatal(err)
			}
			lane.ball = waitEntityAtBB(t, c, "small_fireball", lane.x, -58.4, z)
		}
		watch := func(q conformance.Packet) {
			if q.ID != server.IDPlayDamageEvent {
				return
			}
			r := protocol.NewPacketReader(q.Data)
			id, a := r.VarInt()
			kind, b := r.VarInt()
			cause, d := r.VarInt()
			direct, e := r.VarInt()
			source, f := r.Bool()
			if a != nil || b != nil || d != nil || e != nil || f != nil || source || r.Remaining() != 0 {
				t.Fatalf("damage %x", q.Data)
			}
			shot := byID[id]
			if shot == nil || shot.seen || id != shot.ids[shot.victim] || kind != 47 || cause != shot.ball+1 || direct != cause || p.tick != shot.frame {
				t.Errorf("tick %d damage %x expected %+v", p.tick, q.Data, shot)
				return
			}
			shot.seen = true
		}
		for range 5 {
			p.stepWatching(1, watch)
			p.query(c.EntityID, watch)
		}
		p.stepWatching(5, watch)
		for i, lane := range lanes {
			if !lane.seen {
				t.Errorf("lane %d no hit on frame %d", i, lane.frame)
			}
			for j, id := range lane.ids {
				row := p.query(id, watch)
				hp, fire := row["Health"], row["Fire"]
				if j == lane.victim {
					if hp != float32(15) || fire != int16(90+lane.frame) {
						t.Errorf("lane %d target %d health %v fire %v, want 15 and %d", i, j, hp, fire, 90+lane.frame)
					}
				} else if ticks, ok := fire.(int16); !ok || ticks > 0 || hp != float32(20) {
					t.Errorf("lane %d other %d health %v fire %v", i, j, hp, fire)
				}
			}
		}
	})
}
