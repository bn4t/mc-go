//go:build blackbox

package blackbox

// TestLootParity pins vanilla 26.2's entity-loot context gating
// (measured from the datapack tables + javap): drops roll whenever
// shouldDropLoot allows them, even without a player. XP
// orbs additionally require the lastHurtByPlayer window live.
// killed_by_player pools (spider_eye, zombie rares) only open inside
// that window; furnace_smelt converts to the cooked variant when the
// victim burned OR the killer's mainhand carries #smelts_loot
// (fire_aspect); enchanted_count_increase adds round(uniform[0,1]·l).
//
// Reset all loot tables to the same seed, then check their independent
// progression through each death, even when no item is created.
import (
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/data"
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
	orbIDs  map[int32]int
	values  []int32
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
			if w.orbIDs == nil {
				w.orbIDs = map[int32]int{}
			}
			if _, duplicate := w.orbIDs[spawn.eid]; duplicate || spawn.eid <= 0 {
				w.t.Fatalf("invalid XP orb ID %d", spawn.eid)
			}
			w.orbIDs[spawn.eid] = len(w.values)
			w.values = append(w.values, 0)
			w.orbs++
		}
	case server.IDPlayEntityMetadata:
		id, err := r.VarInt()
		if err != nil {
			w.t.Fatal(err)
		}
		n, orb := w.orbIDs[id]
		if !w.pending[id] && !orb {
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
			if idx == 8 && orb {
				v, err := r.VarInt()
				if ty != 1 || err != nil || v < 1 || w.values[n] != 0 && w.values[n] != v {
					w.t.Fatalf("invalid XP value for orb %d: %x", id, p.Data)
				}
				w.values[n] = v
				return
			}
			if idx == 8 && ty == 7 {
				st, err := readSlotBB(r)
				name, ok := world.ItemName(st.ID)
				if err != nil || !ok || st.Count <= 0 {
					w.t.Fatalf("invalid drop stack %x: %v", p.Data, err)
				}
				if st.Potion != "" {
					var effect string
					for key, id := range data.PotionIDs {
						if st.Potion == fmt.Sprintf("h%d", id) {
							effect = key
							break
						}
					}
					if effect == "" {
						w.t.Fatalf("unknown potion on %s: %q", name, st.Potion)
					}
					name += "/" + effect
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

// Follow one victim through death and removal, even if items arrive
// before the command reply. The caller owns the random sequence check.
func observeLootDeath(p *mobAirProbe, serial int, kind, extra string, hits int, damage string, rejected ...string) *lootWitness {
	p.t.Helper()
	return observeLootDeathBeforeSteps(p, serial, kind, extra, hits, damage, nil, rejected...)
}

// The callback sees drops before any physics, collection or aging.
func observeLootDeathBeforeSteps(p *mobAirProbe, serial int, kind, extra string, hits int, damage string, before func(*lootWitness), rejected ...string) *lootWitness {
	t, c := p.t, p.client
	t.Helper()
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
	for _, attempt := range rejected {
		if attempt == "" {
			continue
		}
		before := p.query(w.victim, w.observe)["Health"]
		notePowerCommand(t, p.ctx, c, "damage @e[tag="+tag+",limit=1] "+attempt, "commands.damage.invulnerable", "reject-"+tag, w.observe)
		if after := p.query(w.victim, w.observe)["Health"]; before == nil || after != before {
			t.Fatalf("%s rejected damage changed health from %v to %v", tag, before, after)
		}
	}
	if damage != "" {
		notePowerCommand(t, p.ctx, c, "damage @e[tag="+tag+",limit=1] "+damage, "commands.damage.success", "damage-"+tag, w.observe)
	} else if hits == 0 {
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
	if before != nil {
		before(w)
	}
	p.stepWatching(22, w.observe)
	if !w.removed || len(w.pending) != 0 {
		t.Fatalf("%s %s id %d removed=%t missing item metadata=%v drops=%v orbs=%d", tag, kind, w.victim, w.removed, w.pending, w.items, w.orbs)
	}

	return w
}

func (w *lootWitness) clear(p *mobAirProbe) {
	w.t.Helper()
	if len(w.items) > 0 {
		p.command("kill @e[type=item]")
	}
	if w.orbs > 0 {
		p.command("kill @e[type=experience_orb]")
	}

}

func prepareLootWeapon(p *mobAirProbe) func(string) {
	t, c := p.t, p.client
	t.Helper()
	movingBorderReply(t, p.command("scoreboard objectives add CargoAttackTicks minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
	// An objective created mid-frame has no score until the first player tick.
	for ready := false; !ready; {
		for _, packet := range p.command(`execute if score @s CargoAttackTicks matches 0.. run tellraw @s "attack-clock-ready"`) {
			if compactSaveLiteralToken(packet, "attack-clock-ready") {
				ready = true
			}
		}
	}
	return func(item string) {
		t.Helper()
		movingBorderReply(t, p.command("item replace entity @s weapon.mainhand with minecraft:"+item), "commands.item.entity.set.success.single")
		waitNamedLootAttackCharge(t, c)
	}
}

func TestLootParity(t *testing.T) {
	runMobAirProbe(t, "LootWitness", func(p *mobAirProbe) {
		t, c := p.t, p.client
		movingBorderReply(t, p.command("gamemode survival"), "commands.gamemode.success.self")
		equip := prepareLootWeapon(p)
		movingBorderReply(t, p.command("random reset * -17 false false"), "commands.random.reset.all.success")
		expected := [...]struct {
			kind, item  string
			count, next int32
		}{
			{"pig", "porkchop", 1, 773369},
			{"pig", "porkchop", 3, 844966},
			{"pig", "", 0, 799312},
			{"pig", "cooked_porkchop", 1, 412649},
			{"zombie", "", 0, 773369},
			{"zombie", "rotten_flesh", 2, 844966},
			{"zombie", "rotten_flesh", 2, 305450},
			{"zombie", "rotten_flesh", 1, 817064},
			{"zombie", "rotten_flesh", 2, 594850},
			{"zombie", "rotten_flesh", 2, 417551},
			{"spider", "", 0, 773369},
			{"spider", "string", 2, 844966},
			{"spider", "string", 2, 305450},
			{"spider", "string", 1, 817064},
			{"pig", "porkchop", 3, 594850},
			{"pig", "porkchop", 4, 722458},
			{"pig", "porkchop", 6, 678601},
			{"pig", "porkchop", 4, 808486},
			{"pig", "porkchop", 2, 215793},
			{"pig", "porkchop", 5, 870472},
			{"pig", "porkchop", 5, 41379},
			{"pig", "porkchop", 2, 612186},
			{"pig", "porkchop", 6, 792613},
			{"pig", "porkchop", 4, 665625},
			{"pig", "", 0, 472965},
		}
		serial := 0
		kill := func(kind, extra string, hits int) *lootWitness {
			t.Helper()
			serial++
			tag := fmt.Sprintf("victim%d", serial)
			w := observeLootDeath(p, serial, kind, extra, hits, "")
			want := expected[serial-1]
			if kind != want.kind || len(w.items) > 1 || w.items[want.item] != want.count || (want.count == 0 && len(w.items) != 0) {
				t.Fatalf("%s %s dropped %v, expected %s %d on %s", tag, kind, w.items, want.item, want.count, want.kind)
			}
			checkRandomSequenceCommand(t, c, "random value 0..999999 minecraft:entities/"+kind, "commands.random.sample.success", want.next)
			t.Logf("%s %s hits=%d drops=%v orbs=%d next=%d", tag, kind, hits, w.items, w.orbs, want.next)
			w.clear(p)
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
		if serial != len(expected) {
			t.Fatalf("checked %d of %d victims", serial, len(expected))
		}
	})
}
