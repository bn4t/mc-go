package blackbox

import (
	"fmt"
	"maps"
	"testing"

	"mc-go/internal/server"
)

func TestEquipmentDropDataParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "creative", "view-distance": "4", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("P")}, func(s *server.Server) { s.ViewDistance = 4; s.GameMode = server.GameModeCreative })
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			peer := openChatTestPeer(t, host.addr, "P")
			c := &combatClock{t: t, peer: peer}
			c.freeze()
			c.command("tp @s 0.5 -58 0.5", "commands.teleport.success.location.single")
			c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			c.command("gamerule minecraft:mob_griefing false", "commands.gamerule.set")
			c.command("difficulty normal", "")

			type values map[string]any
			tests := []struct {
				kind, raw string
				before    values
				edit      string
				after     values
			}{
				{"zombie", `drop_chances:{}`, nil, `{head:2.0f}`, values{"head": 2.0}},
				{"zombie", `drop_chances:{mainhand:1.0f}`, values{"mainhand": 1.0}, `{mainhand:0.085f}`, nil},
				{"sulfur_cube", `drop_chances:{body:2.0f}`, values{"body": 2.0}, `{body:0.25f}`, values{"body": 0.25}},
				{"zombie", `drop_chances:{chest:0.085f}`, nil, `{feet:3f}`, values{"feet": 3.0}},
				{"zombie", `drop_chances:{head:0.085d,feet:0.25f,offhand:2.0d,saddle:0b}`, values{"feet": 0.25, "offhand": 2.0, "saddle": 0.0}, `{chest:0.085f,feet:-2f,mainhand:1f}`, values{"mainhand": 1.0}},
				{"zombie", `drop_chances:{legs:-0.5f,head:2.0f}`, values{"head": 2.0}, `{head:1f}`, values{"head": 1.0}},
				{"zombie", `drop_chances:{head:0.75f,nonsense:1.0f}`, values{"head": 0.75}, `{head:5f,unknown:1f}`, values{"head": 5.0}},
				{"zombie", `drop_chances:{feet:"0.4",chest:1f}`, values{"chest": 1.0}, `{saddle:1f}`, values{"saddle": 1.0}},
				{"zombie", `drop_chances:{head:9.0f,body:1.000000001d}`, values{"head": 9.0, "body": 1.0}, `{body:0.085f}`, nil},
				{"zombie", `drop_chances:{mainhand:-0.0f}`, values{"mainhand": 0.0}, `{legs:2f}`, values{"legs": 2.0}},
				{"pillager", `PatrolLeader:1b,drop_chances:{head:2.0f}`, values{"head": 2.0}, `{head:0.085f}`, nil},
				{"pillager", `PatrolLeader:1b,drop_chances:{head:0.085f}`, nil, `{head:0.3f}`, values{"head": 0.3}},
				{"pillager", `PatrolLeader:1b,drop_chances:{head:0.05d}`, values{"head": 0.05}, `{}`, nil},
				{"pillager", `PatrolLeader:1b,drop_chances:{head:-1.0d}`, nil, `{head:0.4f}`, values{"head": 0.4}},
				{"zombie", `drop_chances:{offhand:0.0000001d}`, values{"offhand": 1e-7}, ``, nil},
				{"zombie", `drop_chances:{mainhand:1.5d,offhand:257,body:2000L}`, values{"mainhand": 1.5, "offhand": 257.0, "body": 2000.0}, ``, nil},
			}
			sel := func(i int) string { return fmt.Sprintf("@e[tag=equip%d,limit=1]", i) }
			check := func(i int, want values) {
				t.Helper()
				args := c.command("data get entity "+sel(i), "commands.data.entity.query")
				if len(args) != 2 {
					t.Fatalf("missing equipment data %v", args)
				}
				r := snbtReader{s: mobKBComponentTextBB(args[1])}
				raw, _ := r.value().(map[string]any)
				if r.truncated || raw == nil {
					t.Fatalf("bad data %d", i)
				}
				got, exists := raw["drop_chances"].(map[string]any)
				if exists != (want != nil) || !maps.Equal(got, want) || !exists && raw["drop_chances"] != nil {
					t.Fatalf("case %d at %d drop_chances=%v want %v", i, c.age, raw["drop_chances"], want)
				}
				if tests[i].kind == "pillager" && raw["PatrolLeader"] != float64(1) {
					t.Fatalf("lost leader flag at %d", i)
				}
			}
			for i, q := range tests {
				c.command(fmt.Sprintf("summon %s %d -50 %d {Tags:[\"equip%d\"],NoAI:1b,NoGravity:1b,%s}", q.kind, -16+i%5*8, 5+i/5*8, i, q.raw), "commands.summon.success")
				check(i, q.before)
			}
			c.advance(1)
			for i, q := range tests {
				check(i, q.before)
				if q.edit == "" {
					continue
				}
				c.command("data modify entity "+sel(i)+" drop_chances set value "+q.edit, "commands.data.entity.modified")
				check(i, q.after)
				if q.after != nil {
					c.command("data remove entity "+sel(i)+" drop_chances", "commands.data.entity.modified")
					check(i, nil)
				}
			}
		})
	}
}

func TestEquipmentDropChanceNativeHandoff(t *testing.T) {
	h := mobHandoff{name: "DropKeeper", kind: "pig", tag: "cold_chances"}
	h.create = func(p *entityReachProbe) int32 {
		if err := p.client.Command(`summon pig 8.5 -59 9.5 {Tags:["cold_chances"],NoAI:1b,NoGravity:1b,PersistenceRequired:1b,drop_chances:{mainhand:2f,head:0.25f,feet:0f,chest:0.085f}}`); err != nil {
			t.Fatal(err)
		}
		return waitEntityAtBB(t, p.client, h.kind, 8.5, -59, 9.5)
	}
	h.check = func(m map[string]any) {
		t.Helper()
		got, _ := m["drop_chances"].(map[string]any)
		if !maps.Equal(got, map[string]any{"mainhand": float32(2), "head": float32(.25), "feet": float32(0)}) {
			t.Fatalf("%s saved drop chances %+v", h.kind, got)
		}
	}
	h.resume = func(p *entityReachProbe, id int32, phase string) {
		h.check(p.query(id, nil))
		p.step(p.age(), 2)
		t.Logf("%s retained equipment chances for %d", phase, id)
	}
	h.run(t)
}
