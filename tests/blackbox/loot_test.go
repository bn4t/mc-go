package blackbox

// TestLootParity pins vanilla 26.2's entity-loot context gating
// (measured from the datapack tables + javap): drops roll whenever
// shouldDropLoot (!baby && mob_drops) — no player needed — while XP
// orbs additionally require the lastHurtByPlayer window live.
// killed_by_player pools (spider_eye, zombie rares) only open inside
// that window; furnace_smelt converts to the cooked variant when the
// victim burned OR the killer's mainhand carries #smelts_loot
// (fire_aspect); enchanted_count_increase adds round(uniform[0,1]·l).
//
// The legs report predicate outcomes, not raw counts — drop rolls are
// per-server RNG so only the invariants can be byte-compared.
import (
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// The player and command source share a connection. Observe the complete
// interval from a confirmed summon through removal of that exact victim,
// including the packets sent during command replies and tick steps.
type lootWitness struct {
	t       *testing.T
	victim  int32
	removed bool
	pending map[int32]bool
	items   map[string]int32
	orbs    int
}

func (w *lootWitness) observe(p conformance.Packet) {
	w.t.Helper()
	r := protocol.NewPacketReader(p.Data)
	switch p.ID {
	case server.IDPlaySpawnEntity:
		spawn, ok := dfDecodeSpawn(p.Data)
		if !ok {
			w.t.Fatalf("invalid loot spawn %x", p.Data)
		}
		item, _ := server.EntityTypeID("item")
		orb, _ := server.EntityTypeID("experience_orb")
		switch spawn.typ {
		case item:
			w.pending[spawn.eid] = true
		case orb:
			w.orbs++
		}
	case server.IDPlayEntityMetadata:
		id, err := r.VarInt()
		if err != nil {
			w.t.Fatal(err)
		}
		if !w.pending[id] {
			return
		}
		for {
			idx, err := r.Byte()
			if err != nil {
				w.t.Fatal(err)
			}
			if idx == 0xff {
				return
			}
			ty, err := r.VarInt()
			if err != nil {
				w.t.Fatal(err)
			}
			if idx == 8 && ty == 7 {
				st, err := readSlotBB(r)
				name, ok := world.ItemName(st.ID)
				if err != nil || !ok || st.Count <= 0 {
					w.t.Fatalf("invalid drop stack %x: %v", p.Data, err)
				}
				w.items[name] += st.Count
				delete(w.pending, id)
				return
			}
			if ty < 0 || ty > 255 || !skipMetaVal(r, byte(ty)) {
				w.t.Fatalf("unsupported item metadata %d in %x", ty, p.Data)
			}
		}
	case server.IDPlayRemoveEntity:
		n, err := r.VarInt()
		if err != nil || n < 0 {
			w.t.Fatalf("invalid entity removals %x", p.Data)
		}
		for range n {
			id, err := r.VarInt()
			if err != nil {
				w.t.Fatal(err)
			}
			if id == w.victim {
				w.removed = true
			}
		}
	}
}

func TestLootParity(t *testing.T) {
	runMobAirProbe(t, "LootWitness", func(p *mobAirProbe) {
		t, c := p.t, p.client
		movingBorderReply(t, p.command("gamemode survival"), "commands.gamemode.success.self")
		movingBorderReply(t, p.command("scoreboard objectives add CargoAttackTicks minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
		equip := func(item string) {
			t.Helper()
			movingBorderReply(t, p.command("item replace entity @s weapon.mainhand with minecraft:"+item), "commands.item.entity.set.success.single")
			waitNamedLootAttackCharge(t, c)
		}
		serial := 0
		kill := func(kind, extra string, hits int) *lootWitness {
			t.Helper()
			serial++
			tag := fmt.Sprintf("victim%d", serial)
			w := &lootWitness{t: t, pending: map[int32]bool{}, items: map[string]int32{}}
			ty, _ := server.EntityTypeID(kind)
			notePowerCommand(t, p.ctx, c, fmt.Sprintf(`summon minecraft:%s 8.5 -60 2.5 {Tags:["%s"],NoAI:1b,PersistenceRequired:1b%s}`, kind, tag, extra), "commands.summon.success", "spawn-"+tag, func(frame conformance.Packet) {
				if frame.ID != server.IDPlaySpawnEntity {
					return
				}
				s, ok := dfDecodeSpawn(frame.Data)
				if !ok {
					t.Fatalf("invalid summon %x", frame.Data)
				}
				if s.typ == ty && s.x == 8.5 && s.y == -60 && s.z == 2.5 {
					if w.victim != 0 || s.eid <= 0 {
						t.Fatalf("unexpected %s spawn %d after %d", tag, s.eid, w.victim)
					}
					w.victim = s.eid
				}
			})
			if w.victim == 0 {
				t.Fatalf("missing %s spawn for %s", kind, tag)
			}
			if hits == 0 {
				notePowerCommand(t, p.ctx, c, "kill @e[tag="+tag+",limit=1]", "commands.kill.success.single", "kill-"+tag, w.observe)
			} else {
				var attack protocol.Buffer
				attack.VarInt(w.victim)
				for hit := range hits {
					sendChatWirePacket(t, c, server.IDPlayAttackSB, attack.Bytes())
					if hit+1 < hits {
						p.stepWatching(16, w.observe)
						state := p.query(w.victim, w.observe)
						if health, ok := state["Health"].(float32); !ok || health <= 0 || health >= 10 {
							t.Fatalf("%s first strike health %v", tag, state["Health"])
						}
					}
				}
			}
			p.stepWatching(22, w.observe)
			if !w.removed || len(w.pending) != 0 {
				t.Fatalf("%s %s id %d removed=%t missing item metadata=%v drops=%v orbs=%d", tag, kind, w.victim, w.removed, w.pending, w.items, w.orbs)
			}
			t.Logf("%s %s hits=%d drops=%v orbs=%d", tag, kind, hits, w.items, w.orbs)
			if len(w.items) > 0 {
				p.command("kill @e[type=item]")
			}
			if w.orbs > 0 {
				p.command("kill @e[type=experience_orb]")
			}
			return w
		}
		assert := func(ok bool, w *lootWitness) {
			t.Helper()
			if !ok {
				t.Fatalf("victim%d drops=%v orbs=%d", serial, w.items, w.orbs)
			}
		}
		w := kill("pig", "", 0)
		assert(w.items["porkchop"] >= 1 && w.items["porkchop"] <= 3 && w.orbs == 0, w)
		equip("diamond_sword")
		// Keep a second hit in range even after the first hit's knockback.
		const fixed = `,attributes:[{id:"minecraft:knockback_resistance",base:1.0d}]`
		w = kill("pig", fixed, 2)
		assert(w.items["porkchop"] >= 1 && w.items["porkchop"] <= 3 && w.orbs >= 1, w)
		w = kill("pig", fixed+",Age:-24000", 2)
		assert(len(w.items) == 0 && w.orbs == 0, w)
		// Lethal in one hit so burning on a previous tick cannot cook the meat.
		equip("diamond_sword[enchantments={fire_aspect:2}]")
		w = kill("pig", ",Health:1f", 1)
		assert(w.items["cooked_porkchop"] >= 1 && w.items["porkchop"] == 0 && w.orbs >= 1, w)
		for range 6 {
			w = kill("zombie", "", 0)
			assert(w.items["iron_ingot"] == 0 && w.items["carrot"] == 0 && w.items["potato"] == 0 && w.orbs == 0, w)
		}
		for range 4 {
			w = kill("spider", "", 0)
			assert(w.items["spider_eye"] == 0 && w.orbs == 0, w)
		}
		equip("diamond_sword[enchantments={looting:3}]")
		var most int32
		for range 10 {
			w = kill("pig", ",Health:1f", 1)
			assert(w.items["porkchop"] >= 1 && w.items["porkchop"] <= 6 && w.orbs >= 1, w)
			most = max(most, w.items["porkchop"])
		}
		if most < 4 {
			t.Fatalf("looting III produced at most %d porkchops", most)
		}
		movingBorderReply(t, p.command("gamerule minecraft:mob_drops false"), "commands.gamerule.set")
		w = kill("pig", "", 0)
		assert(len(w.items) == 0 && w.orbs == 0, w)
		movingBorderReply(t, p.command("gamerule minecraft:mob_drops true"), "commands.gamerule.set")
	})
}

// skipMetaVal advances past one entity-data value for the serializer
// ids that can precede an item stack entry (0 byte, 1 VarInt, 3 float,
// 4 string, 8 bool); anything else stops the scan — unknown serializer
// on an item entity is a parse risk, not a silent miscount.
func skipMetaVal(r *protocol.PacketReader, typ byte) bool {
	var err error
	switch typ {
	case 0, 8: // byte, bool
		_, err = r.Byte()
	case 1, 2, 10, 11, 12, 14, 15, 16, 17, 19, 20, 21: // varint-ish
		_, err = r.VarInt()
	case 3: // float
		_, err = r.Read(4)
	case 4: // string
		var n int32
		n, err = r.VarInt()
		if err == nil && n >= 0 && n < 1<<20 {
			_, err = r.Read(int(n))
		}
	default:
		return false
	}
	return err == nil
}
