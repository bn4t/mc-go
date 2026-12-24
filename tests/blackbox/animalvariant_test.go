package blackbox

// TestAnimalVariantParity pins the small-animal variant chain on the
// wire: AgeableMob's shared pair leads every ageable pack (baby at 16,
// age_locked at 17 — subtype data only ever rides 18+), then the
// per-family variant slots measured on 26.2's defineSynchedData chain:
// Axolotl's DATA_VARIANT int at 18 + DATA_FROM_BUCKET bool at 20,
// Parrot's DATA_VARIANT_ID int at 20 (after TamableAnimal's 18/19),
// Rabbit's DATA_TYPE_ID int at 18, TropicalFish's packed variant int
// at 17 (Fish, not AgeableMob), Fox's DATA_TYPE_ID int at 18 plus the
// DATA_FLAGS_ID pose byte at 19 (0x01 sitting, 0x04 crouching, 0x20
// sleeping). /data merge lands the same reads — attach packs and dirty
// packs compare verbatim with the leading VarInt entity id stripped.

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestAnimalVariantParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "3", "command-spam-threshold-seconds": "0"}, map[string]string{
		"ops.json": opsJSONFor("P"),
	}, func(s *server.Server) { s.ViewDistance = 3 })
	defer targets.cleanup()

	tag := fmt.Sprintf("av%d", time.Now().UnixNano()%1_000_000)
	sel := func(ty string) string {
		return fmt.Sprintf("@e[type=minecraft:%s,tag=%s,limit=1]", ty, tag)
	}
	cmds := []string{
		// Bucket-caught cyan axolotl — variant int at 18 + the
		// from_bucket bool at 20.
		"summon minecraft:axolotl 9.5 -59 10.5 {NoAI:1b,Tags:[\"" + tag + "\"],Variant:2,FromBucket:1b}",
		// Gray parrot — TamableAnimal's defaults stay unpacked; the
		// variant int rides 20.
		"summon minecraft:parrot 11.5 -59 10.5 {NoAI:1b,Tags:[\"" + tag + "\"],Variant:4}",
		// Packed tropical fish variant at 17.
		"summon minecraft:tropical_fish 13.5 -59 10.5 {NoAI:1b,Tags:[\"" + tag + "\"],Variant:655361}",
		// Killer bunny — RabbitType 99 lands at 18 and renames the
		// entity (optional-component name at 2).
		"summon minecraft:rabbit 15.5 -59 10.5 {NoAI:1b,Tags:[\"" + tag + "\"],RabbitType:99}",
		// Snow fox asleep — variant int at 18 + pose byte 0x20 at 19.
		"summon minecraft:fox 17.5 -59 10.5 {NoAI:1b,Tags:[\"" + tag + "\"],Type:\"snow\",Sleeping:1b}",
		// Age-locked baby cow — the shared pair at 16/17 leads the
		// pack behind the NoAI mob-flags byte at 15.
		"summon minecraft:cow 19.5 -59 10.5 {NoAI:1b,Tags:[\"" + tag + "\"],Age:-24000,AgeLocked:1b}",

		// Camel with a negative pose tick — sitting at spawn.
		"summon minecraft:camel 14.5 -59 8.5 {NoAI:1b,Tags:[\"" + tag + "\"],LastPoseTick:-100L}",
		// A bred horse — DATA_ID_FLAGS packs 0x08 at index 18 behind
		// the shared baby/agelock pair. EatingHaystack stays off:
		// its 50-tick aiStep decay is tick-driven ambient noise.
		"summon minecraft:horse 10.5 -59 8.5 {NoAI:1b,Tags:[\"" + tag + "\"],Bred:1b}",
		// Tamed llama with pinned inventory keys — flags 0x02, then
		// the llama family's strength/variant ints at 20/21.
		"summon minecraft:llama 12.5 -59 8.5 {NoAI:1b,Tags:[\"" + tag + "\"],Tame:1b,Strength:3,Variant:1}",
		// Diff merges: each emits only the touched slot.
		"data merge entity " + sel("axolotl") + " {Variant:4}",
		"data merge entity " + sel("parrot") + " {Variant:0}",
		"data merge entity " + sel("tropical_fish") + " {Variant:7}",
		"data merge entity " + sel("rabbit") + " {RabbitType:2}",
		"data merge entity " + sel("fox") + " {Sleeping:0b,Crouching:1b}",
		"data merge entity " + sel("fox") + " {Type:\"red\"}",
		// Trusted reads a list of [I;] uuids into slots 20/21 — a
		// third entry overwrites slot 1 (addTrustedEntity's
		// slot0-present branch), an empty list clears both.
		"data merge entity " + sel("fox") + " {Trusted:[[I;1,2,3,4],[I;5,6,7,8]]}",
		"data merge entity " + sel("fox") + " {Trusted:[[I;1,2,3,4],[I;5,6,7,8],[I;9,10,11,12]]}",
		"data merge entity " + sel("fox") + " {Trusted:[[I;13,14,15,16]]}",
		"data merge entity " + sel("fox") + " {Trusted:[]}",
		"data merge entity " + sel("cow") + " {AgeLocked:0b}",
		"data merge entity " + sel("cow") + " {AgeLocked:1b}",
		// Camel's LastPoseTick rides idx20 (long); a negative tick
		// poses the camel SITTING — pose@6 emits alongside.
		"data merge entity " + sel("camel") + " {LastPoseTick:400L}",
		"data merge entity " + sel("camel") + " {LastPoseTick:-20L}",
		// Equine flag churn: Temper rides no wire slot (reply only);
		// Tame/Bred flip the flags byte on each merge. The
		// EatingHaystack pair runs last and adjacent — its 50-tick
		// aiStep decay can't cross inside two windows.
		"data merge entity " + sel("horse") + " {Temper:5}",
		"data merge entity " + sel("horse") + " {Tame:1b}",
		"data merge entity " + sel("llama") + " {Bred:1b}",
		"data merge entity " + sel("horse") + " {EatingHaystack:1b}",
		"data merge entity " + sel("horse") + " {EatingHaystack:0b}",
	}

	run := func(addr string) [][]string {
		lane := joinThrowLane(t, addr, "P")
		defer lane.c.Close()
		sendCommand(t, lane.pw, "tick freeze")
		sendCommand(t, lane.pw, "gamerule minecraft:spawn_mobs false")
		sendCommand(t, lane.pw, "difficulty peaceful")
		sendCommand(t, lane.pw, "tp @s 10.5 -60 7.5")
		lane.after(6)
		if !lane.loaded[[2]int32{0, 0}] || !lane.loaded[[2]int32{1, 0}] {
			t.Fatal("missing variant columns")
		}
		ids := map[int32]string{}
		var out [][]string
		for _, cmd := range cmds {
			var evs []string
			var kind string
			summon := strings.HasPrefix(cmd, "summon ")
			if summon {
				kind = strings.TrimPrefix(strings.Fields(cmd)[1], "minecraft:")
			} else {
				_, suffix, ok := strings.Cut(cmd, "@e[type=minecraft:")
				if !ok {
					t.Fatalf("missing subject in %s", cmd)
				}
				kind, _, _ = strings.Cut(suffix, ",")
			}
			var spawned int32
			var x, z float64
			if summon {
				if n, err := fmt.Sscanf(cmd, "summon minecraft:"+kind+" %f -59 %f", &x, &z); err != nil || n != 2 {
					t.Fatal(cmd, err)
				}
			}
			replies := 0
			lane.observe = func(pkt protocol.Packet) {
				switch pkt.ID {
				case server.IDPlaySpawnEntity:
					if !summon {
						return
					}
					r := protocol.NewPacketReader(pkt.Data)
					id, a := r.VarInt()
					_, b := r.UUID()
					typ, c := r.VarInt()
					xx, d := r.Double()
					yy, e := r.Double()
					zz, f := r.Double()
					if a != nil || b != nil || c != nil || d != nil || e != nil || f != nil {
						t.Fatalf("malformed spawn %x", pkt.Data)
					}
					typeID, ok := server.EntityTypeID(kind)
					if ok && typ == typeID && xx == x && yy == -59 && zz == z {
						if spawned != 0 {
							t.Fatalf("duplicate spawn %s", cmd)
						}
						ids[id] = kind
						spawned = id
					}
				case server.IDPlayEntityMetadata:
					r := protocol.NewPacketReader(pkt.Data)
					id, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if ids[id] != kind {
						return
					}
					body, _ := r.Read(r.Remaining())
					evs = append(evs, "pkt 0x63 "+maskUUID(fmt.Sprintf("%q", string(body))))
				case server.IDPlaySystemChatCB:
					line := fmt.Sprintf("%#x:%s", pkt.ID, pkt.Data)
					if structureSaidBB([]string{line}, fmt.Sprintf("ShotReady%dX", lane.seq)) {
						return
					}
					if tree, ok := componentTree(line, true); ok {
						replies++
						evs = append(evs, "chat "+maskUUID(tree))
					}
				}
			}
			sendCommand(t, lane.pw, cmd)
			// The first tracker update after the command may arrive after
			// its chat reply. Observe consecutive frozen player frames too.
			lane.after(5)
			if summon && spawned == 0 || replies == 0 {
				t.Fatalf("%s %q missing spawn or command receipt: %v", addr, cmd, evs)
			}
			out = append(out, evs)
		}
		return out
	}

	want := run(targets.vanilla)
	got := run(targets.mcgo)
	for i, cmd := range cmds {
		if fmt.Sprintf("%v", want[i]) != fmt.Sprintf("%v", got[i]) {
			t.Errorf("cmd %q:\n  vanilla %v\n  mc-go   %v", cmd, want[i], got[i])
		}
	}
}

// stripAirEntry removes a leading index-1 air-supply entry from a
// stripped metadata body — the entry pairs into any packet the
// draining entity emits, so byte comparisons need it gone. Returns ""
// when nothing else remains.
func stripAirEntry(body string) string {
	if !strings.HasPrefix(body, "\x01\x01") || len(body) < 3 {
		return body
	}
	i := 2
	for i < len(body) && body[i]&0x80 != 0 {
		i++
	}
	i++ // past the varint's last byte
	if i >= len(body) {
		return ""
	}
	if body[i:] == "\xff" {
		return ""
	}
	return body[i:]
}
