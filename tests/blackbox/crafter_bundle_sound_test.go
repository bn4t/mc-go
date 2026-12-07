//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestCrafterBundleSoundWireParity(t *testing.T) {
	const actor = "BundleSound"
	const nearby = "BundleNear"
	const distant = "BundleFar"
	names := []string{actor, nearby, distant}
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "3", "simulation-distance": "3"},
		map[string]string{"ops.json": opsJSONFor(names...)}, func(s *server.Server) {
			for _, name := range names {
				s.SetOpLevel(name, 4)
			}
		})
	defer targets.cleanup()

	ids := server.LatestVersion().IDs
	sounds := make(map[int32]string)
	for _, name := range []string{"insert_fail", "remove_one", "insert"} {
		id, ok := server.SoundEventID("item.bundle." + name)
		if !ok {
			t.Fatalf("unknown bundle sound %q", name)
		}
		sounds[id+1] = name
	}

	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			const crafter = `minecraft:crafter{Items:[{Slot:0b,id:"minecraft:oak_planks",count:2},{Slot:3b,id:"minecraft:oak_planks",count:2}]}`
			const bundle = `minecraft:bundle[bundle_contents=[{id:"minecraft:quartz",count:3}]]`
			d := newClickDriverOn(t, target.addr, actor, crafter, 7, [][2]string{{"hotbar.0", bundle}}, nil)
			x := float64(d.stationX) - 1.5
			sendCommand(t, d.pw, fmt.Sprintf("tp @s %.1f -60 2.5", x))
			if !digSentinel(t, d.pw, d.sink, "BUNDLE_SOUND_POSITION", 10*time.Second) {
				t.Fatal("missing clicker position receipt")
			}
			openListener := func(name string, offset float64) *conformance.PlayClient {
				t.Helper()
				peer := openChatTestPeer(t, target.addr, name)
				at := x + offset
				movingBorderReply(t, capturePlayCommand(t, peer, fmt.Sprintf("tp @s %.1f -60 2.5", at)), "commands.teleport.success.location.single")
				if err := peer.Move(at, -60, 2.5, 0, 0, true); err != nil {
					t.Fatal(err)
				}
				return peer
			}
			near := openListener(nearby, 15.5)
			defer near.Close()
			far := openListener(distant, 16.5)
			defer far.Close()

			var disable protocol.Buffer
			disable.VarInt(1)
			disable.VarInt(d.win)
			disable.Bool(false)
			if err := d.pw.WritePacket(server.IDPlayContainerSlotStateChangedSB, disable.Bytes()); err != nil {
				t.Fatal(err)
			}
			d.awaitSnapshot("input 1 disabled", func(clickSnap) bool { return d.props[1] == 1 })
			origin := [3]int32{int32(x * 8), -480, 20}
			var ownerSounds []crafterBundleSound
			d.observe = func(p usePkt) {
				if sound, ok := readCrafterBundleSound(t, p.id, p.data, sounds); ok {
					ownerSounds = append(ownerSounds, sound)
				}
			}
			seeds := map[int64]bool{}
			for _, step := range []struct {
				label  string
				slot   int16
				button byte
				sound  string
			}{
				{"pick up bundle", 36, 0, ""},
				{"try to absorb preview", 45, 0, "insert_fail"},
				{"try to unpack into disabled input", 1, 1, ""},
				{"unpack into enabled input", 2, 1, "remove_one"},
				{"absorb real input", 2, 0, "insert"},
				{"place bundle in input", 2, 0, ""},
				{"extract quartz from stored bundle", 2, 1, "remove_one"},
				{"refill stored bundle", 2, 0, "insert"},
			} {
				ownerSounds = nil
				d.click(step.label, step.slot, step.button, 0, false, false)
				if len(ownerSounds) != 0 {
					t.Errorf("%s: clicker received server bundle sounds %v", step.label, ownerSounds)
				}
				for _, peer := range []*conformance.PlayClient{near, far} {
					var received []crafterBundleSound
					for _, p := range capturePlayCommand(t, peer, "version", ids.PlaySound, ids.PlaySoundEntity) {
						if sound, ok := readCrafterBundleSound(t, p.ID, p.Data, sounds); ok {
							received = append(received, sound)
						}
					}
					if peer == far || step.sound == "" {
						if len(received) != 0 {
							t.Errorf("%s: %s received unexpected bundle sounds %v", step.label, peer.Username(), received)
						}
						continue
					}
					if len(received) != 1 {
						t.Errorf("%s: nearby listener received %v, want one %s sound", step.label, received, step.sound)
						continue
					}
					got := received[0]
					if got.packet != ids.PlaySound || got.name != step.sound || got.source != 7 || got.pos != origin {
						t.Errorf("%s: nearby sound = %v, want positioned %s in Players at %v", step.label, got, step.sound, origin)
					}
					if step.sound == "insert_fail" {
						if got.volume != 1 || got.pitch != 1 {
							t.Errorf("%s: volume/pitch = %g/%g, want 1/1", step.label, got.volume, got.pitch)
						}
					} else if got.volume != 0.8 || !(got.pitch >= 0.8 && got.pitch <= 1.2) {
						t.Errorf("%s: volume/pitch = %g/%g, want 0.8 and pitch in [0.8, 1.2]", step.label, got.volume, got.pitch)
					}
					if got.seed == 0 || seeds[got.seed] {
						t.Errorf("%s: sound seed %d, want a fresh nonzero seed", step.label, got.seed)
					}
					seeds[got.seed] = true
				}
			}
		})
	}
}

type crafterBundleSound struct {
	packet        int32
	name          string
	source        int32
	pos           [3]int32
	volume, pitch float32
	seed          int64
}

func readCrafterBundleSound(t *testing.T, packet int32, data []byte, known map[int32]string) (crafterBundleSound, bool) {
	t.Helper()
	ids := server.LatestVersion().IDs
	if packet != ids.PlaySound && packet != ids.PlaySoundEntity {
		return crafterBundleSound{}, false
	}
	r := protocol.NewPacketReader(data)
	holder, err := r.VarInt()
	if err != nil {
		t.Fatalf("invalid sound holder: %x", data)
	}
	name, ok := known[holder]
	if !ok {
		return crafterBundleSound{}, false
	}
	source, a := r.VarInt()
	sound := crafterBundleSound{packet: packet, name: name, source: source}
	if packet == ids.PlaySound {
		for i := range sound.pos {
			pos, err := r.Int()
			if err != nil {
				t.Fatalf("invalid sound position: %x", data)
			}
			sound.pos[i] = pos
		}
	} else if _, err := r.VarInt(); err != nil {
		t.Fatalf("invalid sound entity: %x", data)
	}
	volume, b := r.Float()
	pitch, c := r.Float()
	seed, d := r.Long()
	if a != nil || b != nil || c != nil || d != nil || r.Remaining() != 0 {
		t.Fatalf("invalid bundle sound fields: %x", data)
	}
	sound.volume, sound.pitch, sound.seed = volume, pitch, seed
	return sound, true
}
