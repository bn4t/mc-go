//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type entityReachProbe struct {
	*movingBorderDriver
	next int
	tx   int32
}

func runEntityReach(t *testing.T, name string, run func(*entityReachProbe)) {
	t.Helper()
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			c := compactSaveOpen(t, ctx, host.addr, 776, name)
			d := &movingBorderDriver{t: t, ctx: ctx, client: c}
			placeNoteUsePlayer(t, ctx, c, [3]float64{0.5, -60, 0.5})
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			age := d.age()
			run(&entityReachProbe{movingBorderDriver: d})
			d.expectAge(age)
		})
	}
}

func (m *entityReachProbe) target(kind string, x float64) (int32, string) {
	m.t.Helper()
	return m.targetAt(kind, x, -60)
}

func (m *entityReachProbe) targetAt(kind string, x, y float64) (int32, string) {
	t := m.t
	t.Helper()
	m.next++
	tag := fmt.Sprintf("reach%d", m.next)
	selector := "@e[tag=" + tag + ",limit=1]"
	entity := m.spawnAt(kind, x, y, fmt.Sprintf(`["%s"]`, tag))
	noteUseCondition(t, m.movingBorderDriver, "if entity "+selector)
	return entity, selector
}

func (m *entityReachProbe) spawnAt(kind string, x, y float64, tags string) int32 {
	t := m.t
	t.Helper()
	if err := m.client.Command(fmt.Sprintf(`summon minecraft:%s %.16f %g 0.5 {Tags:%s,NoAI:1b,NoGravity:1b,Silent:1b}`, kind, x, y, tags)); err != nil {
		t.Fatal(err)
	}
	typ, ok := server.EntityTypeID(kind)
	if !ok {
		t.Fatal(kind)
	}
	var entity int32
	waitNoteUsePacket(t, m.ctx, m.client, kind, func(p conformance.Packet) bool {
		if p.ID != server.IDPlaySpawnEntity {
			return false
		}
		r := protocol.NewPacketReader(p.Data)
		id, a := r.VarInt()
		_, b := r.UUID()
		got, c := r.VarInt()
		sx, d := r.Double()
		sy, e := r.Double()
		sz, f := r.Double()
		if a != nil || b != nil || c != nil || d != nil || e != nil || f != nil {
			t.Fatal("malformed entity spawn")
		}
		if typ != got {
			return false
		}
		if sx != x || sy != y || sz != 0.5 {
			t.Fatalf("%s appeared at %v/%v/%v want X=%v", kind, sx, sy, sz, x)
		}
		entity = id
		return true
	})
	return entity
}

// Command execution may overtake entity actions. Use a numbered
// request on the gameplay packet stream as the receipt for each one.
func (m *entityReachProbe) query(id int32, observe func(conformance.Packet)) map[string]any {
	m.t.Helper()
	return m.queryReply(m.requestQuery(id), observe)
}

func (m *entityReachProbe) requestQuery(id int32) int32 {
	m.t.Helper()
	m.tx++
	var q protocol.Buffer
	q.VarInt(m.tx)
	q.VarInt(id)
	sendChatWirePacket(m.t, m.client, server.IDPlayEntityTagQuerySB, q.Bytes())
	return m.tx
}

func (m *entityReachProbe) queryReply(expected int32, observe func(conformance.Packet)) map[string]any {
	m.t.Helper()
	p := waitNoteUsePacket(m.t, m.ctx, m.client, "entity query", func(p conformance.Packet) bool {
		if observe != nil {
			observe(p)
		}
		return p.ID == server.IDPlayTagQueryCB
	})
	r := bytes.NewReader(p.Data)
	tx, a := protocol.ReadVarInt(r)
	raw, b := nbt.ReadUnnamed(r)
	tag, ok := raw.(map[string]any)
	if a != nil || b != nil || tx != expected || r.Len() != 0 || !ok {
		m.t.Fatalf("entity query %d got %d %T errors %v/%v", expected, tx, raw, a, b)
	}
	return tag
}

func (m *entityReachProbe) witness(condition string) bool {
	marker := fmt.Sprintf("entity-check-%d", m.serial)
	packets := m.command(fmt.Sprintf("execute %s run tellraw @s %q", condition, marker))
	return slices.ContainsFunc(packets, func(p conformance.Packet) bool { return compactSaveLiteralToken(p, marker) })
}

type entityReachCase struct {
	mode, base string
	gap        float64
	border     bool
}

func (m *entityReachProbe) cases(run func(entityReachCase, float64)) {
	t := m.t
	t.Helper()
	for _, mode := range []string{"creative", "survival"} {
		if mode == "survival" {
			movingBorderReply(t, m.command("gamemode survival"), "commands.gamemode.success.self")
		}
		noteUseCondition(t, m.movingBorderDriver, "if entity @s[gamemode="+mode+"]")
		for _, tc := range []entityReachCase{
			{mode, "3", 2.5, false},
			{mode, "0", 3, false},
			{mode, "0", 5, false},
			{mode, "3", 6, false},
			{mode, "3", 6.0001, false},
			{mode, "3", 8, false},
			{mode, "3", 8.0001, false},
			{mode, "8", 9.5, false},
			{mode, "3", 2.5, true},
		} {
			movingBorderReply(t, m.command("attribute @s minecraft:entity_interaction_range base set "+tc.base), "commands.attribute.base_value.set.success")
			limit := 6.0
			if tc.base == "0" {
				limit = 3
			}
			if tc.base == "8" {
				limit = 11
			}
			if mode == "creative" {
				limit += 2
			}
			run(tc, limit)
			if tc.border {
				movingBorderReply(t, m.command("worldborder set 1000"), "commands.worldborder.set.immediate")
			}
		}
	}
}

func TestPickAndInteractEntityRangeWireParity(t *testing.T) {
	runEntityReach(t, "UseRange", func(m *entityReachProbe) {
		t := m.t
		movingBorderReply(t, m.command("item replace entity @s hotbar.8 with armor_stand"), "commands.item.entity.set.success.single")
		noteUseCondition(t, m.movingBorderDriver, "if items entity @s hotbar.8 armor_stand")
		m.cases(func(tc entityReachCase, limit float64) {
			// A full-sized stand is half a block wide and spans the standing eye.
			id, sel := m.target("armor_stand", 0.75+tc.gap)
			m.command("item replace entity @s weapon.offhand with iron_helmet")
			noteUseCondition(t, m.movingBorderDriver, "if items entity @s weapon.offhand iron_helmet")
			noteUseCondition(t, m.movingBorderDriver, "unless items entity "+sel+" armor.head iron_helmet")
			sendChatWirePacket(t, m.client, server.IDPlayHeldChangeSB, []byte{0, 0})
			if got := m.query(m.client.EntityID, nil)["SelectedItemSlot"]; got != int32(0) {
				t.Fatalf("selected %v before pick", got)
			}
			if tc.border {
				movingBorderReply(t, m.command("worldborder set 6"), "commands.worldborder.set.immediate")
			}
			var pick protocol.Buffer
			pick.VarInt(id)
			pick.Bool(false)
			sendChatWirePacket(t, m.client, server.IDPlayPickItemFromEntitySB, pick.Bytes())
			selections := 0
			owner := m.query(m.client.EntityID, func(p conformance.Packet) {
				switch p.ID {
				case server.IDPlaySetHeldItemCB:
					if !bytes.Equal(p.Data, []byte{8}) {
						t.Fatalf("unexpected selection %x", p.Data)
					}
					selections++
				case server.IDPlayContainerSlot:
					t.Fatalf("existing stack changed: %x", p.Data)
				}
			})
			slot := owner["SelectedItemSlot"]
			if slot != int32(0) && slot != int32(8) {
				t.Fatalf("unexpected selected slot %v", slot)
			}
			picked := slot == int32(8)
			var use protocol.Buffer
			use.VarInt(id)
			use.VarInt(1)
			use.Byte(0)
			use.Bool(false)
			sendChatWirePacket(t, m.client, server.IDPlayInteractSB, use.Bytes())
			gear, _ := m.query(id, nil)["equipment"].(map[string]any)
			head, _ := gear["head"].(map[string]any)
			equipped := head["id"] == "minecraft:iron_helmet"
			if equipped != m.witness("if items entity "+sel+" armor.head iron_helmet") {
				t.Errorf("target query disagrees with equipment condition: %v", gear)
			}
			retained := m.witness("if items entity @s weapon.offhand iron_helmet")
			t.Logf("%+v picked=%v selections=%d equipped=%v retained=%v", tc, picked, selections, equipped, retained)
			if picked != (tc.gap < limit) || selections > 1 || picked != (selections == 1) {
				t.Errorf("%+v pick mismatch", tc)
			}
			if equipped != (tc.gap < limit && !tc.border) || retained != (!equipped || tc.mode == "creative") {
				t.Errorf("%+v interact mismatch", tc)
			}
		})
	})
}
