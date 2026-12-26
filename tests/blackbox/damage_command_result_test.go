//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/internal/server"
)

// Run the first two sequences inside one function. A frozen level still
// advances player invulnerability, so network round trips between hits
// would exercise different windows. Each successful command returns one.
func TestDamageCommandResultParity(t *testing.T) {
	const actor = "HurtReply"
	seq := []struct {
		target, kind string
		damage       []int
	}{
		{"@s", "generic", []int{2, 1, 2, 3, 0, 3, 5}},
		{"@e[tag=batch,limit=1]", "generic", []int{2, 1, 2, 3, 0, 3, 5}},
		{"@e[tag=light,limit=1]", "generic", []int{0, 0, 1, 1}},
		{"@e[tag=flame,limit=1]", "on_fire", []int{1, 1, 2}},
	}
	var cmd []string
	for _, set := range seq {
		for _, amount := range set.damage {
			// Keep success and numeric result on the same invocation.
			i := len(cmd)
			cmd = append(cmd, fmt.Sprintf("execute store success score s%d Verdict store result score r%d Verdict run damage %s %d %s", i, i, set.target, amount, set.kind))
		}
	}
	dir := t.TempDir()
	files := map[string]string{"ops.json": opsJSONFor(actor)}
	pack := map[string]string{"pack.mcmeta": `{"pack":{"description":"damage replies","min_format":107,"max_format":107}}`, "data/hurt/function/combo.mcfunction": strings.Join(cmd, "\n") + "\n"}
	for key, data := range pack {
		path := "datapacks/hurt/" + key
		files["world/"+path] = data
		file := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	hosts := requireBlackboxFiles(t, map[string]string{"command-spam-threshold-seconds": "0", "view-distance": "3"}, files, func(s *server.Server) { s.WorldDir = dir; s.ViewDistance = 3 })
	defer hosts.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", hosts.vanilla}, {"mc-go", hosts.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 150*time.Second)
			defer cancel()
			p := joinBoatViewer(t, ctx, host.addr, actor, 8.5)
			c := p.client
			movingBorderReply(t, p.command("tick freeze"), "commands.tick.status.frozen")
			age := p.age()
			p.command("gamemode survival")
			p.command("difficulty normal")
			p.command("gamerule minecraft:natural_health_regeneration false")
			p.command("scoreboard objectives add Verdict dummy")
			batch := p.spawnAt("cow", 6.5, -60, `["batch"]`)
			light := p.spawnAt("cow", 5.5, -60, `["light"]`)
			flame := p.spawnAt("blaze", 4.5, -60, `["flame"]`)
			check := func(id int32, want float32) {
				t.Helper()
				if got := p.query(id, nil)["Health"]; got != want {
					t.Fatalf("entity %d health %v, want %v", id, got, want)
				}
			}
			enableInventoryClock(p)
			clock := combatClock{t: t, peer: c, age: age}
			clock.waitPlayerFrames("ShopClock", 22)
			var hits [][]byte
			var replies []string
			for _, q := range capturePlayCommand(t, c, "function hurt:combo", server.IDPlayDamageEvent) {
				if q.ID == server.IDPlayDamageEvent {
					hits = append(hits, q.Data)
				} else if k, _, ok := componentArgs(fmt.Sprintf("%x:%s", q.ID, q.Data)); ok {
					replies = append(replies, k)
				}
			}
			// Stronger repeats succeed without emitting a second event.
			var events [][]byte
			for _, id := range []int32{c.EntityID, batch, light} {
				events = append(events, damageBodyBB(id, 18, -1, -1, nil))
			}
			if !slices.EqualFunc(hits, events, bytes.Equal) || !slices.Equal(replies, []string{"commands.function.scheduled.single"}) {
				t.Fatalf("combo events %x, want %x, replies %q", hits, events, replies)
			}
			check(c.EntityID, 15)
			check(batch, 5)
			check(light, 9)
			check(flame, 20)
			const expected = "1001001" + "1001001" + "1010" + "000"
			if len(cmd) != len(expected) {
				t.Fatal("missing damage result expectations")
			}
			for i, v := range expected {
				if !p.witness(fmt.Sprintf("if score s%d Verdict matches %c if score r%d Verdict matches %c", i, v, i, v)) {
					t.Fatalf("hit %d expected success and result %c for %s", i, v, cmd[i])
				}
			}
			const rejected = "commands.damage.invulnerable"
			clock.waitPlayerFrames("ShopClock", 22)
			expectDamageCommandBB(t, c, "damage @s 0 generic", nil, rejected)
			check(c.EntityID, 15)
			clock.waitPlayerFrames("ShopClock", 22)
			expectDamageCommandBB(t, c, "effect give @s fire_resistance 30 0 true", nil, "commands.effect.give.success.single")
			expectDamageCommandBB(t, c, "damage @s 2 on_fire", nil, rejected)
			expectDamageCommandBB(t, c, "difficulty peaceful", nil, "commands.difficulty.success")
			expectDamageCommandBB(t, c, "damage @s 2 explosion", nil, rejected)
			expectDamageCommandBB(t, c, "difficulty normal", nil, "commands.difficulty.success")
			expectDamageCommandBB(t, c, "effect give @s absorption 30 0 true", nil, "commands.effect.give.success.single")
			expectDamageCommandBB(t, c, "damage @s 2 generic", events[0], "")
			check(c.EntityID, 15)
			// The frozen cow is still inside the original cooldown.
			const target = "damage @e[tag=batch,limit=1] "
			expectDamageCommandBB(t, c, target+"1 generic", nil, rejected)
			expectDamageCommandBB(t, c, target+"6 generic", nil, "")
			expectDamageCommandBB(t, c, target+"6 generic", nil, rejected)
			check(batch, 4)
			p.expectAge(age)
		})
	}
}
