//go:build blackbox

package blackbox

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Observe reward functions, independently of whether an advancement is
// visible in a player's tree. The play_time score proves that at least
// one whole location check interval has passed while the world is frozen.
func TestLocationTriggerBiomeParity(t *testing.T) {
	const name = "WalkBiome"
	location := func(biome any) any {
		return map[string]any{"minecraft:location": map[string]any{"biomes": biome}}
	}
	self := func(v any) any {
		return map[string]any{"condition": "minecraft:entity_properties", "entity": "this", "predicate": v}
	}
	blank, dry := location("minecraft:the_void"), location("minecraft:desert")
	cases := []struct {
		id     string
		player any
		want   [4]bool
	}{
		{"free", nil, [4]bool{true, true, true, true}},
		{"blank", []any{self(blank)}, [4]bool{true, true, false, true}},
		{"dry", []any{self(dry)}, [4]bool{false, true, true, true}},
		{"direct", dry, [4]bool{false, true, true, true}},
		{"list", []any{self(location([]any{"minecraft:plains", "minecraft:desert"}))}, [4]bool{false, true, true, true}},
		{"combined", []any{self(blank), self(dry)}, [4]bool{}},
		{"wrong", map[string]any{"minecraft:location": map[string]any{"dimension": "minecraft:the_nether"}}, [4]bool{}},
	}
	files := map[string]string{"ops.json": opsJSONFor(name)}
	directory := t.TempDir()
	add := func(path, body string) {
		t.Helper()
		rel := "datapacks/walk/" + path
		files["world/"+rel] = body
		dst := filepath.Join(directory, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	add("pack.mcmeta", `{"pack":{"description":"walking awards","min_format":107,"max_format":107}}`)
	for _, c := range cases {
		criterion := map[string]any{"trigger": "minecraft:location"}
		if c.player != nil {
			criterion["conditions"] = map[string]any{"player": c.player}
		}
		raw, err := json.Marshal(map[string]any{"criteria": map[string]any{"land": criterion}, "rewards": map[string]any{"function": "walk:" + c.id}})
		if err != nil {
			t.Fatal(err)
		}
		add("data/walk/advancement/"+c.id+".json", string(raw))
		add("data/walk/function/"+c.id+".mcfunction", "tag @s add visited_"+c.id+"\n")
	}
	tg := requireBlackboxFiles(t, nil, files, func(s *server.Server) { s.WorldDir = directory })
	defer tg.cleanup()
	run := func(label, addr string) {
		t.Helper()
		d := newMenuLifecycleObserver(t, addr, name)
		score := int32(-1)
		serial := 0
		read := func() []string {
			var lines []string
			for _, p := range d.sink.take() {
				switch p.id {
				case server.IDPlayUpdateScore:
					r := protocol.NewPacketReader(p.data)
					who, e1 := r.String()
					obj, e2 := r.String()
					n, e3 := r.VarInt()
					if who == name && obj == "loc_clock" && e1 == nil && e2 == nil && e3 == nil {
						score = n
					}
				case server.LatestVersion().IDs.PlayDisguisedChat:
					lines = append(lines, fmt.Sprintf("0x%x:%s", p.id, p.data))
				}
			}
			return lines
		}
		cmd := func(s string) { sendCommand(t, d.pw, s) }
		barrier := func() []string {
			t.Helper()
			serial++
			marker := fmt.Sprintf("LAND_END_%d", serial)
			cmd("say " + marker)
			var lines []string
			until := time.Now().Add(15 * time.Second)
			for time.Now().Before(until) {
				lines = append(lines, read()...)
				if structureSaidBB(lines, marker) {
					return lines
				}
				time.Sleep(10 * time.Millisecond)
			}
			t.Fatalf("%s missing command marker %s", label, marker)
			return nil
		}
		waitPeriod := func() {
			t.Helper()
			read()
			before := max(score, 0)
			until := time.Now().Add(15 * time.Second)
			for time.Now().Before(until) {
				read()
				if score >= before+24 {
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
			t.Fatalf("%s play time stalled at %d from %d", label, score, before)
		}
		cmd("tick freeze")
		cmd("scoreboard objectives add loc_clock minecraft.custom:minecraft.play_time")
		cmd("scoreboard objectives setdisplay sidebar loc_clock")
		cmd("tp @s 0.5 -60 0.5")
		barrier()
		loaded := false
		until := time.Now().Add(20 * time.Second)
		for time.Now().Before(until) {
			cmd("execute if loaded -8 -60 -8 if loaded -8 -60 8 if loaded 8 -60 -8 if loaded 8 -60 8 run say LAND_LOADED")
			if structureSaidBB(barrier(), "LAND_LOADED") {
				loaded = true
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if !loaded {
			t.Fatalf("%s missing biome region", label)
		}
		for phase := range 4 {
			switch phase {
			case 1:
				cmd("fillbiome -8 -64 -8 8 -48 8 minecraft:desert")
			case 2:
				cmd("advancement revoke @s only walk:blank")
				cmd("tag @s remove visited_blank")
			case 3:
				cmd("fillbiome -8 -64 -8 8 -48 8 minecraft:the_void")
			}
			biome := []string{"the_void", "desert", "desert", "the_void"}[phase]
			cmd("execute if biome 0 -60 0 minecraft:" + biome + " run say LAND_BIOME")
			if !structureSaidBB(barrier(), "LAND_BIOME") {
				t.Fatalf("%s phase%d did not reach %s", label, phase, biome)
			}
			waitPeriod()
			for _, c := range cases {
				query := "unless"
				if c.want[phase] {
					query = "if"
				}
				cmd(fmt.Sprintf("execute %s entity @s[tag=visited_%s] run say LAND_PASS_%d_%s", query, c.id, phase, c.id))
			}
			lines := barrier()
			matched := 0
			for _, c := range cases {
				if !structureSaidBB(lines, fmt.Sprintf("LAND_PASS_%d_%s", phase, c.id)) {
					t.Errorf("%s phase%d %s want visited=%t", label, phase, c.id, c.want[phase])
				} else {
					matched++
				}
			}
			t.Logf("%s phase%d %s score%d matched %d/%d", label, phase, biome, score, matched, len(cases))
		}
		for _, id := range []string{"wrong", "combined"} {
			cmd("advancement grant @s only walk:" + id)
			cmd("execute if entity @s[tag=visited_" + id + "] run say LAND_GRANTED_" + id)
			if !structureSaidBB(barrier(), "LAND_GRANTED_"+id) {
				t.Errorf("%s missing reward control %s", label, id)
			}
		}
		cmd("scoreboard objectives setdisplay sidebar")
		barrier()
	}
	run("vanilla", tg.vanilla)
	run("mc-go", tg.mcgo)
}
