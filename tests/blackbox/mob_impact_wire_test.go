//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const impactDamage int32 = -1

type impactLane struct {
	kind   string
	hp     float32
	events []int32
}

// Observe each entity independently. A landing, the block underfoot,
// damage and the hurt voice can occur in different orders by species.
func (p *mobAirProbe) impacts(lanes []impactLane, silent uint32, preload []string) {
	p.t.Helper()
	t := p.t
	ids := map[int32]int{}
	byX := map[int32]int{}
	var tags []string
	initialDeath := make([]int16, len(lanes))
	for i, lane := range lanes {
		tag := fmt.Sprintf("land%d", i)
		tags = append(tags, tag)
		x := float64(i*3) - 2.5
		// Prevent a one-in-900 recovery from masking a point of
		// damage during the three sampled steps. A live body with
		// positive health keeps its saved timer until actual death.
		extra := ""
		switch lane.kind {
		case "horse", "mule", "donkey", "llama", "trader_llama", "skeleton_horse", "zombie_horse", "camel", "camel_husk":
			if slices.Contains(lane.events, impactDamage) {
				extra = "DeathTime:1s"
				initialDeath[i] = 1
			}
		}
		if preload == nil {
			p.spawn(tag, lane.kind, x, -52, extra)
		} else {
			// A forced final eighth of a block isolates the distance
			// threshold from the trajectory used in the free-fall case.
			if extra != "" {
				extra += ","
			}
			p.spawn(tag, lane.kind, x, -59.875, extra+"Motion:[0d,-1d,0d],"+preload[i])
		}
		ids[p.ids[tag]] = i
		byX[int32(x*8)] = i
		if silent&(1<<i) == 0 {
			movingBorderReply(t, p.command("data remove entity @e[tag="+tag+",limit=1] Silent"), "commands.data.entity.modified")
		}
	}
	if preload == nil {
		p.at(15)
	}
	seen := make([][]int32, len(lanes))
	seeds := map[int64]bool{}
	observe := func(packet conformance.Packet) {
		r := protocol.NewPacketReader(packet.Data)
		switch packet.ID {
		case server.IDPlayDamageEvent:
			id, a := r.VarInt()
			source, b := r.VarInt()
			cause, c := r.VarInt()
			direct, d := r.VarInt()
			pos, e := r.Bool()
			i, ok := ids[id]
			if a != nil || b != nil || c != nil || d != nil || e != nil || !ok || source != 10 || cause != 0 || direct != 0 || pos || r.Remaining() != 0 {
				t.Fatalf("unexpected damage event %x", packet.Data)
			}
			seen[i] = append(seen[i], impactDamage)
		case server.LatestVersion().IDs.PlaySound:
			code, a := r.VarInt()
			source, b := r.VarInt()
			x, c := r.Int()
			y, d := r.Int()
			z, e := r.Int()
			volume, f := r.Float()
			pitch, g := r.Float()
			seed, h := r.Long()
			if a != nil || b != nil || c != nil || d != nil || e != nil || f != nil || g != nil || h != nil || code < 1 || r.Remaining() != 0 {
				t.Fatalf("malformed sound %x", packet.Data)
			}
			id := code - 1
			wantVol, wantPitch := float32(1), float32(1)
			switch id {
			case 82, 694, 702, 871, 874: // armor stand, neutral and hostile fall
			case 865: // horse land
				wantVol = .4
			case 756: // grass fall
				wantVol, wantPitch = .5, .75
			case 1269, 1881: // pig and zombie hurt
				wantPitch = 0
			case 254, 265, 534, 862, 944, 1025, 1484, 1880, // equine hurt
				252, 263, 532, 857, 942, 1023, 1483, 1878: // equine death
				wantPitch, wantVol = 0, .8
			default:
				return // ignore independent ambient events
			}
			i, ok := byX[x]
			if !ok || y != -480 || z != 52 {
				t.Fatalf("sound %d outside the impact positions: %d %d %d", id, x, y, z)
			}
			wantSource := int32(6)
			if lanes[i].kind == "zombie" {
				wantSource = 5
			}
			pitchOK := pitch == wantPitch
			if wantPitch == 0 {
				pitchOK = pitch >= .8 && pitch <= 1.2
			}
			if source != wantSource || volume != wantVol || !pitchOK || seeds[seed] {
				t.Errorf("%s sound %d source=%d volume=%g pitch=%g repeated seed=%t", tags[i], id, source, volume, pitch, seeds[seed])
			}
			seeds[seed] = true
			seen[i] = append(seen[i], id)
		}
	}
	// Keep the observer installed through the impact itself and all of
	// the health receipts. A post-step query alone misses earlier events.
	if err := p.client.Command("tick step 3"); err != nil {
		t.Fatal(err)
	}
	p.tick += 3
	for deadline := time.Now().Add(15 * time.Second); ; {
		age := readNotePlaybackAge(t, p.ctx, p.client, observe)
		if age == p.start+int64(p.tick) {
			break
		}
		if time.Now().After(deadline) || age > p.start+int64(p.tick) {
			t.Fatalf("landing step ended at %d, expected %d", age, p.start+int64(p.tick))
		}
		time.Sleep(10 * time.Millisecond)
	}
	for i, tag := range tags {
		data := p.query(p.ids[tag], observe)
		checkMobFallFrame(t, tag, data, mobFallFrame{-60, -.0784000015258789, 0, true, lanes[i].hp})
		hurt := int16(0)
		if slices.Contains(lanes[i].events, impactDamage) {
			hurt = 8
		}
		death := initialDeath[i]
		if lanes[i].hp == 0 {
			death += 2
		}
		if data["DeathTime"] != death {
			t.Errorf("%s death time=%v, want %d", tag, data["DeathTime"], death)
		}
		quiet, present := data["Silent"]
		if data["HurtTime"] != hurt || present != (silent&(1<<i) != 0) || present && quiet != int8(1) {
			t.Errorf("%s hurt time=%v silent=%v", tag, data["HurtTime"], quiet)
		}
	}
	for i, lane := range lanes {
		want := lane.events
		if silent&(1<<i) != 0 {
			want = nil
			if slices.Contains(lane.events, impactDamage) {
				want = []int32{impactDamage}
			}
		}
		if !slices.Equal(seen[i], want) {
			t.Errorf("%s %s impact events %v, expected %v", tags[i], lane.kind, seen[i], want)
		}
	}
}

func TestMobImpactEventParity(t *testing.T) {
	runMobAirProbe(t, "ImpactLane", func(p *mobAirProbe) {
		var lanes []impactLane
		for _, lane := range []impactLane{
			{"armor_stand", 20, []int32{82, 756}},
			{"zombie", 15, []int32{871, 756, impactDamage, 1881}},
			{"pig", 5, []int32{694, 756, impactDamage, 1269}},
			{"camel", 31, []int32{865, impactDamage, 265, 756}},
		} {
			lanes = append(lanes, lane, lane)
		}
		p.impacts(lanes, 0xaa, nil)
	})
}

func TestEquineImpactEventParity(t *testing.T) {
	runMobAirProbe(t, "EquineImpact", func(p *mobAirProbe) {
		p.impacts([]impactLane{
			{"horse", 52, []int32{865, impactDamage, 862, 756}},
			{"mule", 52, []int32{865, impactDamage, 1025, 756}},
			{"donkey", 52, []int32{865, impactDamage, 534, 756}},
			{"llama", 52, []int32{impactDamage, 944, 756}},
			{"trader_llama", 52, []int32{impactDamage, 944, 756}},
			{"skeleton_horse", 14, []int32{865, impactDamage, 1484, 756}},
			{"zombie_horse", 24, []int32{865, impactDamage, 1880, 756}},
			{"camel_husk", 31, []int32{865, impactDamage, 254, 756}},
		}, 0, nil)
	})
}

func TestMobImpactThresholdParity(t *testing.T) {
	runMobAirProbe(t, "ShortImpact", func(p *mobAirProbe) {
		// Give the llamas positive calculated damage below six blocks.
		// Both varieties still play the block sound at four.
		const adjusted = `,attributes:[{id:"minecraft:fall_damage_multiplier",base:1d},{id:"minecraft:safe_fall_distance",base:0d}]`
		p.impacts([]impactLane{
			{"horse", 53, nil},
			{"horse", 53, []int32{865}},
			{"llama", 53, []int32{756}},
			{"trader_llama", 53, []int32{756}},
			{"llama", 47, []int32{impactDamage, 944, 756}},
			{"trader_llama", 47, []int32{impactDamage, 944, 756}},
			{"pig", 9, []int32{702, 756, impactDamage, 1269}},
			{"zombie", 19, []int32{874, 756, impactDamage, 1881}},
		}, 0, []string{
			"fall_distance:.875d", "fall_distance:1d",
			"fall_distance:3.875d" + adjusted, "fall_distance:3.875d" + adjusted,
			"fall_distance:5.875d" + adjusted, "fall_distance:5.875d" + adjusted,
			"fall_distance:3.875d", "fall_distance:3.875d",
		})
	})
}

func TestEquineLethalImpactEventParity(t *testing.T) {
	runMobAirProbe(t, "LethalImpact", func(p *mobAirProbe) {
		lanes := []impactLane{
			{"horse", 0, []int32{865, impactDamage, 857, 756}},
			{"camel", 0, []int32{865, impactDamage, 263, 756}},
			{"llama", 0, []int32{impactDamage, 942, 756}},
			{"donkey", 0, []int32{865, impactDamage, 532, 756}},
			{"mule", 0, []int32{865, impactDamage, 1023, 756}},
			{"trader_llama", 0, []int32{impactDamage, 942, 756}},
			{"skeleton_horse", 0, []int32{865, impactDamage, 1483, 756}},
			{"zombie_horse", 0, []int32{865, impactDamage, 1878, 756}},
			{"camel_husk", 0, []int32{865, impactDamage, 252, 756}},
		}
		setup := make([]string, len(lanes))
		for i := range setup {
			setup[i] = "fall_distance:7.875d,Health:1f"
		}
		p.impacts(lanes, 0, setup)
	})
}
