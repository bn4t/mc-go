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

// Repeated uses are silent through tick 39. A successful use resets
// the age on both transitions. NBT does not retain the use delay.
func TestGoldenDandelionTimerParity(t *testing.T) {
	runMobAirProbe(t, "GoldFlower", func(p *mobAirProbe) {
		t := p.t
		p.command("gamemode survival")
		p.command("gamerule minecraft:spawn_mobs false")
		p.command("clear @s")
		for i, tc := range []struct {
			name       string
			age, reset int32
			locked     bool
		}{
			{"goat", -200, -24000, false}, {"sniffer", -200, -48000, false},
			{"cow", -200, -24000, true}, {"tadpole", 300, 0, false},
		} {
			tag := fmt.Sprintf("delay%d", i)
			p.command("item replace entity @s weapon.mainhand with golden_dandelion 3")
			cmd := fmt.Sprintf(`summon %s 10.875 -60 .625 {Age:%d,AgeLocked:%t,ForcedAge:31,NoAI:1b,Silent:1b,NoGravity:1b,Tags:["%s"]}`, tc.name, tc.age, tc.locked, tag)
			if err := p.client.Command(cmd); err != nil {
				t.Fatal(err)
			}
			id := waitEntityAtBB(t, p.client, tc.name, 10.875, -60, .625)
			p.stepWatching(1, func(conformance.Packet) {})
			age := tc.age
			locked, persistent := tc.locked, false
			flag := func(v bool) int8 {
				if v {
					return 1
				}
				return 0
			}
			state := func(d map[string]any) {
				t.Helper()
				var forced any = int32(31)
				if tc.name == "tadpole" {
					forced = nil
				}
				if d["Age"] != age || d["ForcedAge"] != forced || d["AgeLocked"] != flag(locked) || d["PersistenceRequired"] != flag(persistent) {
					t.Fatalf("%s tick %d age %v forced %v locked %v persistent %v want %d %v %t %t", tc.name, p.tick, d["Age"], d["ForcedAge"], d["AgeLocked"], d["PersistenceRequired"], age, forced, locked, persistent)
				}
			}
			if !locked {
				age++
			}
			state(p.query(id, nil))
			left := int32(3)
			var changes []string
			sounds := 0
			watch := func(pkt conformance.Packet) {
				switch pkt.ID {
				case server.LatestVersion().IDs.PlaySound:
					checkGoldenSound(t, pkt.Data, locked)
					sounds++
				case server.IDPlayEntityMetadata:
					r := protocol.NewPacketReader(pkt.Data)
					target, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if target == id {
						data, _ := r.Read(r.Remaining())
						// Air (VarInt at index 1) may precede the lock in the
						// same metadata packet or be the only entry in that update.
						if tc.name == "tadpole" && len(data) > 0 && data[0] == 1 {
							air := protocol.NewPacketReader(data[1:])
							kind, err := air.VarInt()
							if err != nil || kind != 1 {
								t.Fatalf("tadpole air %x", data)
							}
							if _, err := air.VarInt(); err != nil {
								t.Fatal(err)
							}
							data, _ = air.Read(air.Remaining())
							if len(data) == 1 && data[0] == 0xff {
								return
							}
						}
						changes = append(changes, fmt.Sprintf("%x", data))
					}
				case server.LatestVersion().IDs.PlayLevelParticles, server.IDPlayEntityAnimation:
					t.Fatalf("%s unexpected packet %x %x", tc.name, pkt.ID, pkt.Data)
				}
			}
			previous := 0
			for j, tick := range []int{0, 0, 1, 39, 40, 41, 79, 80} {
				if delta := tick - previous; delta > 0 {
					p.stepWatching(delta, watch)
					if !locked {
						age += int32(delta)
					}
				}
				previous = tick
				take := j == 0 || tick == 40 || tick == 80
				var want []string
				if take {
					left--
					locked = !locked
					persistent = persistent || locked
					age = tc.reset
					want = []string{fmt.Sprintf("1108%02xff", flag(locked))}
				}
				useGoldenFlower(t, p.entityReachProbe, id, 0, fmt.Sprintf("delay%dUse%d", i, j), watch)
				state(p.query(id, watch))
				if take && len(changes) == 0 {
					waitNoteUsePacket(t, p.ctx, p.client, tc.name+" lock change", func(pkt conformance.Packet) bool { watch(pkt); return len(changes) > 0 })
				}
				if !slices.Equal(changes, want) || sounds != len(want) {
					t.Fatalf("%s at %d changes %v sounds %d want %v", tc.name, tick, changes, sounds, want)
				}
				changes = nil
				sounds = 0
				var hands [2]noteUseStack
				if left > 0 {
					hands[0] = noteUseStack{"minecraft:golden_dandelion", left}
				}
				if got := queryNoteUseHands(t, p.ctx, p.client, 3000+int32(i*10+j)); got != hands {
					t.Fatalf("%s at %d hands %v want %v", tc.name, tick, got, hands)
				}
			}
			p.command("tp @e[tag=" + tag + ",limit=1] 30.5 -60 20.5")
		}
	})
}

func TestGoldenDandelionNativeHandoff(t *testing.T) {
	h := mobHandoff{name: "GoldHandoff", kind: "goat", tag: "cold_kid"}
	locked := int8(1)
	age := int32(-24000)
	h.check = func(d map[string]any) {
		if d["AgeLocked"] != locked || d["Age"] != age || d["ForcedAge"] != int32(31) || d["PersistenceRequired"] != int8(1) {
			t.Fatalf("age %v forced %v locked %v persistent %v, want %d 31 %d 1", d["Age"], d["ForcedAge"], d["AgeLocked"], d["PersistenceRequired"], age, locked)
		}
	}
	h.create = func(p *entityReachProbe) int32 {
		p.command("gamemode survival")
		holdBreedFood(t, p.client, "golden_dandelion")
		if err := p.client.Command(`summon goat 8.5 -60 9.5 {Tags:["cold_kid"],Age:-31,ForcedAge:31,Silent:1b,NoAI:1b,NoGravity:1b}`); err != nil {
			t.Fatal(err)
		}
		id := waitEntityAtBB(t, p.client, "goat", 8.5, -60, 9.5)
		interactEquine(t, p.client, id)
		return id
	}
	h.resume = func(p *entityReachProbe, id int32, phase string) {
		h.check(p.query(id, nil))
		holdBreedFood(t, p.client, "golden_dandelion")
		interactEquine(t, p.client, id)
		locked = 0
		h.check(p.query(id, nil))
		if phase == "Go" {
			p.step(p.age(), 40)
			age += 40
			h.check(p.query(id, nil))
			holdBreedFood(t, p.client, "golden_dandelion")
			interactEquine(t, p.client, id)
			locked, age = 1, -24000
		}
	}
	h.run(t)
}
