//go:build blackbox

package blackbox

import (
	"fmt"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"mc-go/internal/server"
	"mc-go/internal/world"
)

// The load function freezes the official reader before the first
// player enters. A normal login freeze alone can consume part of
// a short fuse. Each pass verifies the countdown before stepping.
func TestPrimedTNTNativeHandoff(t *testing.T) {
	jar := blackboxJar(t)
	name := "FuseKeeper"
	pack := map[string]string{
		"world/datapacks/fusecold/pack.mcmeta":                            `{"pack":{"description":"TNT restart test","min_format":107,"max_format":107}}`,
		"world/datapacks/fusecold/data/minecraft/tags/function/load.json": `{"values":["fusecold:load"]}`,
		"world/datapacks/fusecold/data/fusecold/function/load.mcfunction": "tick freeze\nscoreboard objectives add coldBoot dummy\nscoreboard players add #boots coldBoot 1\n"}
	start := func(t *testing.T, kind, dir string) (string, func(), *server.Server) {
		port, ok := freePort()
		if !ok {
			t.Fatal("loopback unavailable")
		}
		if kind == "native" {
			files := map[string]string{"ops.json": opsJSONFor(name)}
			for p, v := range pack {
				files[p] = v
			}
			addr, say, wait := vanillaConsole(t, jar, port, map[string]string{"view-distance": "2", "simulation-distance": "2", "function-permission-level": "4", "command-spam-threshold-seconds": "0"}, files, dir)
			var once sync.Once
			return addr, func() {
				once.Do(func() {
					say("stop")
					if code := wait(); code != 0 {
						t.Errorf("native stop exit%d", code)
					}
				})
			}, nil
		}
		var core *server.Server
		addr := startMcGoCfg(t, port, func(s *server.Server) {
			core = s
			s.WorldDir = filepath.Join(dir, "world")
			s.ServerDir = dir
			s.ViewDistance = 2
			s.SimulationDistance = 2
			s.SetOpLevel(name, 4)
			if err := s.LoadWorld(); err != nil {
				t.Fatal(err)
			}
			s.SetFrozen(true)
		})
		return addr, core.Stop, core
	}

	type charge struct {
		pos, motion    [3]float64
		fuse           int16
		power          float32
		block, axis    string
		owned, gravity bool
	}
	bodies := []charge{
		{pos: [3]float64{5.5, -52, 9.5}, fuse: 80, power: 4, block: "tnt"},
		{pos: [3]float64{8.5, -52, 9.5}, motion: [3]float64{.125, 0, .25}, fuse: 502, power: 3.75, block: "oak_log", axis: "x", owned: true},
		{pos: [3]float64{11.5, -52, 9.5}, fuse: 300, power: 0, block: "stone", gravity: true},
	}
	const owner = "[I;31,-2,3,8]"
	sel := func(i int) string { return fmt.Sprintf("@e[type=tnt,tag=Cold%d,limit=1]", i) }
	verifyLive := func(d *combatClock) {
		t.Helper()
		for i, c := range bodies {
			get := "data get entity " + sel(i) + " "
			relData(t, d, get+"UUID", fmt.Sprintf("[I;224,27,12,%d]", i+1))
			relData(t, d, get+"fuse", fmt.Sprintf("%ds", c.fuse))
			relData(t, d, get+"block_state.Name", fmt.Sprintf("%q", "minecraft:"+c.block))
			if c.axis != "" {
				relData(t, d, get+"block_state.Properties.axis", fmt.Sprintf("%q", c.axis))
			}
			if c.owned {
				relData(t, d, get+"owner", owner)
			}
			if c.power == 4 {
				d.command("execute unless data entity "+sel(i)+" explosion_power", "commands.execute.conditional.pass")
			} else {
				f := fmt.Sprintf("%gf", c.power)
				if c.power == 0 {
					f = "0.0f"
				}
				relData(t, d, get+"explosion_power", f)
			}
			if !c.gravity {
				relData(t, d, get+"NoGravity", "1b")
			}
		}
		if d.now() != d.age {
			t.Fatal("clock advanced")
		}
	}
	checkFile := func(root string, step int) {
		t.Helper()
		cols, err := world.LoadEntityRegionChunks(world.DimensionDir(root, "minecraft:overworld"))
		if err != nil {
			t.Fatal(err)
		}
		counts := make([]int, len(bodies))
		for chunk, rows := range cols {
			for _, row := range rows {
				if row["id"] != "minecraft:tnt" {
					continue
				}
				id, ok := row["UUID"].([]int32)
				if !ok || len(id) != 4 || chunk != [2]int32{} || id[0] != 224 || id[1] != 27 || id[2] != 12 || id[3] < 1 || int(id[3]) > len(bodies) {
					t.Fatalf("unexpected TNT %v in %v", row, chunk)
				}
				index := int(id[3]) - 1
				counts[index]++
				c := bodies[index]
				pos, vel := entityVectorBB(t, row, "Pos"), entityVectorBB(t, row, "Motion")
				state, _ := row["block_state"].(map[string]any)
				props, _ := state["Properties"].(map[string]any)
				checkOwner := row["owner"] == nil
				if c.owned {
					checkOwner = reflect.DeepEqual(row["owner"], []int32{31, -2, 3, 8})
				}
				power := any(c.power)
				if c.power == 4 {
					power = nil
				}
				if pos != c.pos || vel != c.motion || row["fuse"] != c.fuse || row["explosion_power"] != power || !checkOwner || state["Name"] != "minecraft:"+c.block || c.axis != "" && props["axis"] != c.axis || c.block == "tnt" && props["unstable"] != "false" || !c.gravity && row["NoGravity"] != int8(1) || c.gravity && row["NoGravity"] != nil {
					t.Errorf("step %d body %d want %+v got %#v", step, index, c, row)
				}
			}
		}
		for i, n := range counts {
			if n != 1 {
				t.Fatalf("step %d TNT %d copies %d", step, i, n)
			}
		}
	}
	var prev string
	for pass, kind := range []string{"native", "mc-go", "mc-go", "native"} {
		dir := t.TempDir()
		root := filepath.Join(dir, "world")
		if pass > 0 {
			copyVerifiedNormalColdWorld(t, prev, root, fmt.Sprintf("TNT pass %d", pass))
		}
		addr, stop, goServer := start(t, kind, dir)
		func() {
			defer stop()
			d := &combatClock{t: t, peer: openChatTestPeer(t, addr, name)}
			defer d.peer.Close()
			d.freezeAt(2, 8.5, -60, 6.5, map[[2]int32]bool{{0, 0}: true})
			if pass == 0 {
				d.waitForEntityTicks([2]int32{})
				d.command("gamerule minecraft:respawn_radius 0", "commands.gamerule.set")
				d.command("setworldspawn 8 -60 8", "commands.setworldspawn.success")
				d.command("gamerule tnt_explodes true", "commands.gamerule.set")
				for i, suffix := range []string{",NoGravity:1b", `,NoGravity:1b,Silent:1b,fuse:502,explosion_power:3.75f,block_state:{Name:"minecraft:oak_log",Properties:{axis:"x"}},owner:` + owner + ",Motion:[0.125d,0d,0.25d]", `,fuse:300,explosion_power:0f,block_state:{Name:"minecraft:stone"}`} {
					d.command(fmt.Sprintf("summon tnt %g -52 9.5 {Tags:[Cold%d],UUID:[I;224,27,12,%d]%s}", bodies[i].pos[0], i, i+1, suffix), "commands.summon.success")
				}
			}
			verifyLive(d)
			if pass == 1 {
				d.command("data merge entity "+sel(1)+" {fuse:202,explosion_power:2.5f,block_state:{Properties:{axis:z}}}", "commands.data.entity.modified")
				bodies[1].fuse, bodies[1].power, bodies[1].axis = 202, 2.5, "z"
				d.command("summon tnt 13.5 -52 9.5 {Tags:[Cold3],UUID:[I;224,27,12,4],NoGravity:1b,fuse:3,explosion_power:0f,block_state:{Name:air}}", "commands.summon.success")
				bodies = append(bodies, charge{pos: [3]float64{13.5, -52, 9.5}, fuse: 3, block: "air"})
				verifyLive(d)
			}
			d.advance(1)
			for i := range bodies {
				c := &bodies[i]
				c.fuse--
				if c.gravity {
					c.motion[1] -= .04
				}
				for axis, v := range c.motion {
					c.pos[axis] += v
					c.motion[axis] *= float64(float32(.98))
				}
			}
			if pass == 3 {
				d.command("execute unless entity "+sel(3), "commands.execute.conditional.pass")
				bodies = bodies[:3]
			}
			verifyLive(d)
			if goServer != nil {
				if err := goServer.SaveWorld(); err != nil {
					t.Fatal(err)
				}
			} else {
				d.command("save-all flush", "commands.save.success")
			}
			checkFile(root, pass)
		}()
		checkFile(root, pass)
		t.Logf("step %d %s complete %d charges", pass, kind, len(bodies))
		prev = root
	}
}
