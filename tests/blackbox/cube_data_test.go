package blackbox

import (
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type cubeStateBB struct {
	size                      int
	hp                        float64
	ground, age, forced, lock int
}

type cubeSpawnBB struct {
	kind, extra string
	state       cubeStateBB
	// Initial raw bases. These are also read back from the saved
	// attribute list before the first /attribute call.
	maximum, speed, attack, armor float64
}

// Expect every actor in its assigned cell even if a pairing arrives
// after the next summon. A clock receipt alone cannot establish pairing.
func cubeFramesBB(c *combatClock, kinds []string) ([][]string, func()) {
	t := c.t
	// Record the full body following the assigned entity ID. Pairing and
	// the initial dirty resend are separate observations, even for Size 0.
	actors := map[int32]int{}
	spawned := make([]bool, len(kinds))
	got, want := make([][]string, len(kinds)), make([][]string, len(kinds))
	positions := map[[3]float64]int{}
	for i := range kinds {
		positions[[3]float64{float64(-16+i%5*8) + .5, -50, float64(5+i/5*8) + .5}] = i
	}
	c.observe = func(p conformance.Packet) {
		switch p.ID {
		case server.IDPlaySpawnEntity:
			add, ok := fwDecodeSpawn(fwPkt{id: p.ID, data: p.Data})
			current, known := positions[[3]float64{add.x, add.y, add.z}]
			if !ok || !known || spawned[current] || add.eid <= 0 {
				t.Fatalf("unexpected spawn %v", add)
			}
			ty, _ := server.EntityTypeID(kinds[current])
			if _, exists := actors[add.eid]; exists || add.typ != ty {
				t.Fatalf("cube %d unexpected spawn %v", current, add)
			}
			actors[add.eid] = current
			spawned[current] = true
		case server.IDPlayEntityMetadata:
			r := protocol.NewPacketReader(p.Data)
			id, err := r.VarInt()
			if err != nil {
				t.Fatal(err)
			}
			if i, ok := actors[id]; ok {
				got[i] = append(got[i], fmt.Sprintf("%x", p.Data[len(p.Data)-r.Remaining():]))
			}
		}
	}
	// A frozen tracking pass may follow the first time receipt. Keep
	// collecting until the expected frames are present before stepping.
	syncFrames := func() {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			if c.now() != c.age {
				t.Fatal("unexpected game time")
			}
			pending := false
			for i := range kinds {
				if !spawned[i] && time.Now().After(deadline) {
					t.Fatalf("no spawn for cube %d", i)
				}
				if (!spawned[i] || len(got[i]) < len(want[i])) && time.Now().Before(deadline) {
					pending = true
					continue
				}
				if !slices.Equal(got[i], want[i]) {
					t.Fatalf("cube %d at %d: metadata %v, want %v", i, c.age, got[i], want[i])
				}
			}
			if !pending {
				return
			}
		}
	}

	return want, syncFrames
}

func TestCubeDataParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "creative", "view-distance": "4", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("P")}, func(s *server.Server) { s.ViewDistance = 4; s.GameMode = server.GameModeCreative })
	defer tg.cleanup()
	const slow = .30000001192092896
	const walk = .4000000059604645
	const fast = .6000000238418579
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			peer := openChatTestPeer(t, host.addr, "P")
			c := &combatClock{t: t, peer: peer}
			c.freeze()
			c.command("tp @s 0.5 -58 0.5", "commands.teleport.success.location.single")
			c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			c.command("difficulty normal", "")
			cases := []cubeSpawnBB{
				{"slime", "", cubeStateBB{hp: 1}, 1, slow, 1, 0},
				{"slime", "Size:2,wasOnGround:1b", cubeStateBB{size: 2, hp: 9, ground: 1}, 9, .5, 3, 0},
				{"magma_cube", "Size:3,Health:15.5f,Age:-20", cubeStateBB{size: 3, hp: 15.5}, 16, fast, 4, 12},
				{"sulfur_cube", "", cubeStateBB{hp: 4}, 4, slow, 0, 0},
				{"sulfur_cube", "Size:1", cubeStateBB{size: 1, hp: 8}, 8, walk, 0, 0},
				{"sulfur_cube", "Age:-2,Size:3", cubeStateBB{size: 3, hp: 16, age: -2}, 16, fast, 0, 0},
				{"sulfur_cube", "Age:-2,Size:1,AgeLocked:1b,ForcedAge:4,Health:3.5f,wasOnGround:1b", cubeStateBB{1, 3.5, 1, -2, 4, 1}, 8, walk, 0, 0},
				{"sulfur_cube", "Age:2,Size:3,Health:12.0f", cubeStateBB{size: 3, hp: 12, age: 2}, 16, fast, 0, 0},
				{"slime", `Size:3,Health:36.0f,attributes:[{id:"max_health",base:12.0d},{id:"movement_speed",base:0.7d}]`, cubeStateBB{size: 3, hp: 12}, 12, .7, 4, 0},
				{"slime", "Size:-2,wasOnGround:1b,Age:-1", cubeStateBB{hp: 1, ground: 1}, 1, slow, 1, 0},
				{"slime", "Size:1.9f,Health:30f", cubeStateBB{size: 1, hp: 4}, 4, walk, 2, 0},
				{"sulfur_cube", "Age:-100,Size:0", cubeStateBB{hp: 4, age: -100}, 4, slow, 0, 0},
				{"magma_cube", "Size:1,Health:3.75f,wasOnGround:1b", cubeStateBB{size: 1, hp: 3.75, ground: 1}, 4, walk, 2, 6},
				{"slime", "Size:2147483647", cubeStateBB{hp: 1}, 1, slow, 1, 0},
			}
			sel := func(i int) string { return fmt.Sprintf("@e[tag=cube%d,limit=1]", i) }
			// Attribute reads materialize previously untouched instances. Check
			// the raw saved set first and query only those same bases below.
			check := func(i int, attributes bool) {
				t.Helper()
				tc := cases[i]
				args := c.command("data get entity "+sel(i), "commands.data.entity.query")
				if len(args) != 2 {
					t.Fatalf("cube %d arguments %v", i, args)
				}
				r := snbtReader{s: mobKBComponentTextBB(args[1])}
				raw, _ := r.value().(map[string]any)
				if r.truncated || raw == nil {
					t.Fatalf("cube %d missing compound", i)
				}
				w := tc.state
				for key, want := range map[string]float64{"Size": float64(w.size), "Health": w.hp, "wasOnGround": float64(w.ground), "Age": float64(w.age), "ForcedAge": float64(w.forced), "AgeLocked": float64(w.lock)} {
					v, has := raw[key]
					if tc.kind != "sulfur_cube" && (key == "Age" || key == "ForcedAge" || key == "AgeLocked") {
						if has {
							t.Fatalf("%d %s unexpected %s = %v", i, tc.kind, key, v)
						}
					} else if !has || v != want {
						t.Fatalf("at %d cube %d %s = %v, want %v", c.age, i, key, v, want)
					}
				}
				if !attributes {
					return
				}
				bases := map[string]float64{"minecraft:max_health": tc.maximum, "minecraft:movement_speed": tc.speed}
				if tc.kind != "sulfur_cube" {
					bases["minecraft:attack_damage"] = tc.attack
				}
				if tc.kind == "magma_cube" {
					bases["minecraft:armor"] = tc.armor
				}
				loaded, _ := raw["attributes"].([]any)
				got := map[string]float64{}
				for _, v := range loaded {
					row, _ := v.(map[string]any)
					key, _ := row["id"].(string)
					n, ok := row["base"].(float64)
					if !ok {
						t.Fatalf("bad attribute row %v", row)
					}
					got[key] = n
				}
				if len(loaded) != len(bases) || !maps.Equal(got, bases) {
					t.Fatalf("cube %d raw bases %v, want %v", i, loaded, bases)
				}
				for _, key := range slices.Sorted(maps.Keys(bases)) {
					args := c.command("attribute "+sel(i)+" "+key+" base get", "commands.attribute.base_value.get.success")
					if len(args) != 3 {
						t.Fatalf("cube %d base response %v", i, args)
					}
					component, _ := args[2].(map[string]any)
					if n, ok := hrNum(component[""]); !ok || n != bases[key] {
						t.Fatalf("cube %d live %s = %v, want %.17g", i, key, args[2], bases[key])
					}
				}
			}

			kinds := make([]string, len(cases))
			for i, tc := range cases {
				kinds[i] = tc.kind
			}
			want, syncFrames := cubeFramesBB(c, kinds)
			for i, tc := range cases {
				tag := tc.extra
				if tag != "" {
					tag = "," + tag
				}
				c.command(fmt.Sprintf("summon %s %d -50 %d {Tags:[\"cube%d\"],NoAI:1b,Silent:1b,NoGravity:1b,PersistenceRequired:1b%s}", tc.kind, -16+i%5*8, 5+i/5*8, i, tag), "commands.summon.success")
				check(i, true)
				for _, dirty := range []bool{false, true} {
					var b protocol.Buffer
					b.Raw([]byte{4, 8, 1, 5, 8, 1})
					if dirty || tc.state.hp != 1 {
						b.Raw([]byte{9, 3})
						b.Float(float32(tc.state.hp))
					}
					b.Raw([]byte{15, 0, 1})
					if tc.state.age < 0 {
						b.Raw([]byte{16, 8, 1})
					}
					if tc.state.lock != 0 {
						b.Raw([]byte{17, 8, 1})
					}
					if tc.state.size != 0 {
						b.Raw([]byte{18, 1, byte(tc.state.size + 1)})
					}
					b.Byte(255)
					want[i] = append(want[i], fmt.Sprintf("%x", b.Bytes()))
				}
			}
			syncFrames()
			c.advance(1)
			for i := range cases {
				cases[i].state.ground = 0
			}
			cases[5].state.age = -1
			cases[7].state.age = 1
			for _, i := range []int{1, 5, 6, 7, 9, 12} {
				check(i, false)
			}
			syncFrames()
			c.advance(1)
			adult := func(i int) {
				cases[i].state = cubeStateBB{size: 1, hp: 8}
				cases[i].maximum, cases[i].speed = 8, walk
				want[i] = append(want[i], "090341000000100800120102ff")
			}
			adult(5)
			cases[7].state.age = 0
			for _, i := range []int{5, 6, 7} {
				check(i, true)
			}
			syncFrames()
			// A merge reloads the old saved attribute list after size, while
			// a later change from baby to adult sets new bases and heals.
			edits := []struct {
				tag    string
				state  cubeStateBB
				packet string
			}{
				{"{Size:3}", cubeStateBB{size: 3, hp: 1}, "120104ff"},
				{"{Size:1,Health:9f,wasOnGround:1b}", cubeStateBB{size: 1, hp: 9, ground: 1}, "120102ff"},
				{"{Size:2}", cubeStateBB{size: 2, hp: 15.5}, "120103ff"},
				{"{Size:2,Age:-1}", cubeStateBB{size: 2, hp: 4, age: -1}, "100801120103ff"},
				{"{Age:-100}", cubeStateBB{size: 1, hp: 8, age: -100}, "100801ff"},
				{"{Size:5,Age:0}", cubeStateBB{size: 5, hp: 8}, "120106ff"},
			}
			for i, e := range edits {
				c.command("data merge entity "+sel(i)+" "+e.tag, "commands.data.entity.modified")
				cases[i].state = e.state
				want[i] = append(want[i], e.packet)
				check(i, true)
			}
			syncFrames()
			c.advance(1)
			adult(3)
			cases[1].state.ground = 0
			cases[4].state.age = -99
			for i := range edits {
				check(i, true)
			}
			syncFrames()
		})
	}
}
