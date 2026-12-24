//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Exercise the first write and the already-instantiated case separately.
// A frozen stand does not acquire a movement-speed instance by itself.
// The watcher stays subscribed to server tick samples while game time stands
// still. Capture all its packets through each query and five more frames.
func TestAttributeWriteWireParity(t *testing.T) {
	runStandTracking(t, func(t *testing.T, op *movingBorderDriver, viewer *conformance.PlayClient) {
		start := op.age()
		sendChatWirePacket(t, viewer, server.IDPlayDebugSubscriptionRequestSB, []byte{1, 0})
		movingBorderReply(t, op.command("summon armor_stand 8.5 -60 8.5 {Marker:1b,NoGravity:1b}"), "commands.summon.success")
		id := waitEntityAtBB(t, viewer, "armor_stand", 8.5, -60, 8.5)

		var tx int32
		state := map[string]float64{}
		modifier := false
		check := func(cmd, reply string, registryID int32, base float64) {
			t.Helper()
			attr, _, _ := strings.Cut(cmd, " ")
			if cmd != "" {
				ps := op.command("attribute " + trackedStand + " minecraft:" + cmd)
				if !strings.HasSuffix(reply, ".success") {
					if !slices.ContainsFunc(ps, func(p conformance.Packet) bool {
						if p.ID != server.IDPlaySystemChatCB {
							return false
						}
						body, err := nbt.ReadUnnamed(bytes.NewReader(p.Data))
						return err == nil && containsCommandTranslation(body, reply)
					}) {
						t.Fatalf("%s missing %s", cmd, reply)
					}
				} else {
					args := movingBorderReply(t, ps, reply)
					if strings.Contains(reply, "base_value.") {
						if len(args) != 3 {
							t.Fatalf("%s: reply %v", cmd, args)
						}
						v, ok := unwrapComponentArgument(args[2]).(float64)
						if !ok || v != base || v == 0 && math.Signbit(v) {
							t.Fatalf("%s: base argument %#v", cmd, args[2])
						}
					}
				}
			}
			var want protocol.Buffer
			if registryID >= 0 {
				state[attr] = base
				want.VarInt(id)
				want.VarInt(1)
				want.VarInt(registryID)
				want.Double(base)
				if modifier && attr == "max_health" {
					want.VarInt(1)
					want.String("probe:edge")
					want.Double(0)
					want.Byte(0)
				} else {
					want.VarInt(0)
				}
			}
			var seen bool
			observe := func(p conformance.Packet) {
				if p.ID != server.IDPlayUpdateAttributes {
					return
				}
				target, err := protocol.NewPacketReader(p.Data).VarInt()
				if err != nil {
					t.Fatal(err)
				}
				if target != id {
					return
				}
				if seen || !bytes.Equal(p.Data, want.Bytes()) {
					t.Fatalf("%s: update %x, want %x, duplicate=%t", cmd, p.Data, want.Bytes(), seen)
				}
				seen = true
			}
			tx++
			requestEntityDataBB(t, viewer, tx, id)
			tag := readEntityDataBB(t, op.ctx, viewer, tx, observe)
			attrs, ok := tag["attributes"].(nbt.List)
			if !ok || len(attrs.Items) != len(state) || len(state) == 0 && attrs.Elem != nbt.TagEnd || len(state) > 0 && attrs.Elem != nbt.TagCompound {
				t.Fatalf("%s: attributes %#v, want %v", cmd, tag["attributes"], state)
			}
			seenNames := map[string]bool{}
			for _, item := range attrs.Items {
				row, _ := item.(map[string]any)
				name, _ := row["id"].(string)
				short := strings.TrimPrefix(name, "minecraft:")
				expected, present := state[short]
				v, numeric := row["base"].(float64)
				if seenNames[name] || !present || name != "minecraft:"+short || !numeric || v != expected || v == 0 && math.Signbit(v) {
					t.Fatalf("%s: bad attribute %v, want %v", cmd, row, state)
				}
				seenNames[name] = true
				if modifier && short == "max_health" {
					mods, ok := row["modifiers"].(nbt.List)
					if !ok || len(mods.Items) != 1 {
						t.Fatalf("%s: modifiers %v", cmd, row)
					}
					m, _ := mods.Items[0].(map[string]any)
					if m["id"] != "probe:edge" || m["amount"] != float64(0) || m["operation"] != "add_value" {
						t.Fatalf("%s: modifier %v", cmd, m)
					}
				} else if _, found := row["modifiers"]; found {
					t.Fatalf("%s: stray modifiers %v", cmd, row)
				}
			}
			frames := 0
			if _, err := viewer.WaitPacket(op.ctx, func(p conformance.Packet) bool {
				observe(p)
				if p.ID == server.LatestVersion().IDs.PlayDebugSample {
					frames++
				}
				return frames == 5
			}); err != nil {
				t.Fatalf("%s: %v", cmd, err)
			}
			if !seen && want.Len() != 0 {
				t.Fatalf("%s: missing update %x", cmd, want.Bytes())
			}
		}
		const (
			set     = "commands.attribute.base_value.set.success"
			get     = "commands.attribute.base_value.get.success"
			reset   = "commands.attribute.base_value.reset.success"
			missing = "commands.attribute.failed.no_modifier"
			invalid = "command.unknown.argument"
			quiet   = -1
		)
		check("", "", quiet, 0)
		const sep = "command.expected.separator"
		const expected = "parsing.double.expected"
		check("gravity modifier remove UP", sep, quiet, 0)
		check("gravity modifier remove pr:obe:t", "argument.id.invalid", quiet, 0)
		check("gravity modifier remove extra!", sep, quiet, 0)
		check("gravity modifier value get BAD", sep, quiet, 0)
		check("gravity modifier add BAD 1 add_value", sep, quiet, 0)
		check("gravity modifier add probe:edge 1e2 add_value", sep, quiet, 0)
		check("gravity modifier value get probe:absent NaN", expected, quiet, 0)
		check("gravity modifier value get probe:absent 3 0", invalid, quiet, 0)
		check("gravity base set NaN", expected, quiet, 0)
		check("gravity base set +1.0", expected, quiet, 0)
		check("gravity base set 1e2", sep, quiet, 0)
		check("gravity base set 1.2.3", "parsing.double.invalid", quiet, 0)
		check("gravity base get -", "parsing.double.invalid", quiet, 0)
		check("gravity get 1e2", sep, quiet, 0)
		check("gravity base reset", reset, quiet, .08)
		check("gravity base get", get, quiet, .08)
		check("gravity base set 0.08", set, 18, .08)
		check("gravity base set 0.08", set, quiet, .08)
		check("gravity base set 0.07", set, 18, .07)
		check("gravity base reset extra", invalid, quiet, 0)
		check("gravity base reset", reset, 18, .08)
		check("gravity base reset", reset, quiet, .08)
		check("armor modifier value get probe:missing", missing, quiet, 0)
		check("armor base reset", reset, quiet, 0)
		check("armor base set -0.0", set, 1, 0)
		check("armor base set -2.0", set, 1, -2)
		check("armor base reset", reset, 1, 0)
		check("max_absorption modifier remove probe:missing", missing, 22, 0)
		check("max_absorption base reset", reset, quiet, 0)
		check("scale modifier remove probe:missing junk", invalid, quiet, 0)
		check("scale base set 1", set, 30, 1)
		check("scale modifier remove probe:missing", missing, quiet, 0)
		check("movement_speed base set -0.0", set, 26, math.Copysign(0, -1))
		check("movement_speed base set 0.0", set, quiet, 0)
		check("movement_speed base get", get, quiet, 0)
		check("movement_speed base reset", reset, 26, .7)
		modifier = true
		check("max_health modifier add probe:edge 0 add_value", "commands.attribute.modifier.add.success", 23, 20)
		check("max_health base reset", reset, quiet, 20)
		check("max_health base set 20", set, quiet, 20)
		check("max_health modifier add probe:edge 0 add_value", "commands.attribute.failed.modifier_already_present", quiet, 0)
		check("max_health modifier remove probe:edge extra", invalid, quiet, 0)
		modifier = false
		check("max_health modifier remove probe:edge", "commands.attribute.modifier.remove.success", 23, 20)
		check("max_health modifier remove probe:edge", missing, quiet, 0)
		op.expectAge(start)
	})
}

// Supplying NBT skips spawn randomization. Compare an empty attribute list,
// an already-instantiated speed and a nonliving entity with no list at all.
func TestFrozenAttributeListsParity(t *testing.T) {
	const name = "AttrLists"
	tg := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
			defer cancel()
			d := joinBoatViewer(t, ctx, host.addr, name, 8.5)
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			d.command("time set midnight")
			start := d.age()
			kinds := []struct {
				kind  string
				speed float64
			}{
				{"pig", .25}, {"cow", float64(float32(.2))}, {"chicken", .25},
				{"camel", float64(float32(.09))}, {"donkey", float64(float32(.175))},
				{"sheep", float64(float32(.23))}, {"armor_stand", .7},
				{"oak_boat", 0}, {"zombie", float64(float32(.23))},
			}
			ids := make([]int32, len(kinds))
			for i, row := range kinds {
				x := float64(i*3) + .5
				if err := d.client.Command(fmt.Sprintf("summon %s %.1f -60 9.5 {NoAI:1b,PersistenceRequired:1b}", row.kind, x)); err != nil {
					t.Fatal(err)
				}
				ids[i] = waitEntityAtBB(t, d.client, row.kind, x, -60, 9.5)
			}
			check := func(stepped bool) {
				t.Helper()
				for i, row := range kinds {
					raw, present := d.query(ids[i], nil)["attributes"]
					if row.kind == "oak_boat" {
						if present {
							t.Fatalf("boat attributes %#v", raw)
						}
						continue
					}
					pack, ok := raw.(nbt.List)
					if !ok {
						t.Fatalf("%s attributes %#v", row.kind, raw)
					}
					if !stepped && row.kind != "zombie" {
						if pack.Elem != nbt.TagEnd || len(pack.Items) != 0 {
							t.Fatalf("%s frozen attributes %#v", row.kind, raw)
						}
						continue
					}
					if pack.Elem != nbt.TagCompound || len(pack.Items) != 1 {
						t.Fatalf("%s attributes %#v after step=%t", row.kind, raw, stepped)
					}
					entry, _ := pack.Items[0].(map[string]any)
					if len(entry) != 2 || entry["id"] != "minecraft:movement_speed" || entry["base"] != row.speed {
						t.Fatalf("%s attribute %#v, want speed %g", row.kind, entry, row.speed)
					}
				}
			}
			check(false)
			movingBorderReply(t, d.command("attribute @s gravity base set -0.0"), "commands.attribute.base_value.set.success")
			movingBorderReply(t, d.command("attribute @s gravity modifier add probe:minus -0.0 add_value"), "commands.attribute.modifier.add.success")
			attrs, _ := d.query(d.client.EntityID, nil)["attributes"].(nbt.List)
			found := false
			for _, v := range attrs.Items {
				row, _ := v.(map[string]any)
				if row["id"] != "minecraft:gravity" {
					continue
				}
				mods, _ := row["modifiers"].(nbt.List)
				if found || len(mods.Items) != 1 {
					t.Fatalf("player gravity %v", row)
				}
				m, _ := mods.Items[0].(map[string]any)
				for _, raw := range []any{row["base"], m["amount"]} {
					if n, ok := raw.(float64); !ok || math.Float64bits(n) != 0 {
						t.Fatalf("player zero attribute %v", row)
					}
				}
				found = true
			}
			if !found {
				t.Fatalf("missing player gravity %v", attrs)
			}
			d.expectAge(start)
			d.step(start, 1)
			check(true)
			d.expectAge(start + 1)
		})
	}
}
