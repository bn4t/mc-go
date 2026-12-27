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

// Freeze during load so a connecting player cannot advance the shot
// before its restored state is checked.
func TestWindChargeNativeHandoff(t *testing.T) {
	jar := blackboxJar(t)
	name := "WindKeeper"
	pack := map[string]string{
		"world/datapacks/windcold/pack.mcmeta":                            `{"pack":{"description":"Wind restart test","min_format":107,"max_format":107}}`,
		"world/datapacks/windcold/data/minecraft/tags/function/load.json": `{"values":["windcold:load"]}`,
		"world/datapacks/windcold/data/windcold/function/load.mcfunction": "tick freeze\nscoreboard objectives add coldBoot dummy\nscoreboard players add #boots coldBoot 1\n"}
	start := func(t *testing.T, kind, dir string) (string, func(), *server.Server) {
		if kind == "native" {
			port, ok := freePort()
			if !ok {
				t.Fatal("loopback unavailable")
			}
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
		addr := startMcGoCfg(t, 0, func(s *server.Server) {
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

	type shot struct {
		name              string
		x, y, z, v, power float64
		owner             bool
		left, fired       bool
	}
	bodies := []shot{
		{"wind_charge", 5.5, -52, 9.5, .125, 0, false, false, false},
		{"breeze_wind_charge", 8.5, -52, 10.5, .25, .125, true, false, false},
		{"wind_charge", 11.5, -52, 11.5, -.5, -.0625, true, true, true},
	}
	const owner = "[I;31,-2,3,8]"
	sel := func(i int) string { return fmt.Sprintf("@e[tag=ColdWind%d,limit=1]", i) }
	number := func(x float64) string {
		if x == float64(int(x)) {
			return fmt.Sprintf("%.1fd", x)
		}
		return fmt.Sprintf("%gd", x)
	}
	verifyLive := func(d *combatClock) {
		t.Helper()
		for i, c := range bodies {
			get := "data get entity " + sel(i) + " "
			relData(t, d, get+"UUID", fmt.Sprintf("[I;225,27,12,%d]", i+1))
			relData(t, d, get+"Pos", fmt.Sprintf("[%s,%s,%s]", number(c.x), number(c.y), number(c.z)))
			relData(t, d, get+"Motion", fmt.Sprintf("[%s,0.0d,0.0d]", number(c.v)))
			if c.owner {
				relData(t, d, get+"Owner", owner)
			} else {
				d.command("execute unless data entity "+sel(i)+" Owner", "commands.execute.conditional.pass")
			}
			if c.left {
				relData(t, d, get+"LeftOwner", "1b")
			} else {
				d.command("execute unless data entity "+sel(i)+" LeftOwner", "commands.execute.conditional.pass")
			}
			if c.fired {
				relData(t, d, get+"HasBeenShot", "1b")
			} else {
				relData(t, d, get+"HasBeenShot", "0b")
			}
			relData(t, d, get+"acceleration_power", number(c.power))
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
				if row["id"] != "minecraft:wind_charge" && row["id"] != "minecraft:breeze_wind_charge" {
					continue
				}
				id, ok := row["UUID"].([]int32)
				if !ok || len(id) != 4 || chunk != [2]int32{} || id[0] != 225 || id[1] != 27 || id[2] != 12 || id[3] < 1 || int(id[3]) > len(bodies) {
					t.Fatalf("unexpected charge %v in %v", row, chunk)
				}
				index := int(id[3]) - 1
				counts[index]++
				c := bodies[index]
				pos, vel := entityVectorBB(t, row, "Pos"), entityVectorBB(t, row, "Motion")
				checkOwner := row["Owner"] == nil
				if c.owner {
					checkOwner = reflect.DeepEqual(row["Owner"], []int32{31, -2, 3, 8})
				}
				if pos != [3]float64{c.x, c.y, c.z} || vel != [3]float64{c.v, 0, 0} || row["id"] != "minecraft:"+c.name || row["acceleration_power"] != c.power || !checkOwner || row["LeftOwner"] != int8(1) || row["HasBeenShot"] != int8(1) {
					t.Errorf("step %d body %d want %+v got %#v", step, index, c, row)
				}
			}
		}
		for i, n := range counts {
			if n != 1 {
				t.Fatalf("step %d charge %d copies %d", step, i, n)
			}
		}
	}
	var prev string
	for pass, kind := range []string{"native", "mc-go", "mc-go", "native"} {
		dir := t.TempDir()
		root := filepath.Join(dir, "world")
		if pass > 0 {
			copyVerifiedNormalColdWorld(t, prev, root, fmt.Sprintf("wind pass %d", pass))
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

				for i, c := range bodies {
					extra := ""
					if c.owner {
						extra += ",Owner:" + owner
					}
					if c.left {
						extra += ",LeftOwner:1b,HasBeenShot:1b"
					}
					d.command(fmt.Sprintf("summon %s %g %g %g {Tags:[ColdWind%d],UUID:[I;225,27,12,%d],Motion:[%gd,0d,0d],acceleration_power:%gd%s}", c.name, c.x, c.y, c.z, i, i+1, c.v, c.power, extra), "commands.summon.success")
				}
			}
			verifyLive(d)
			if pass == 1 {
				d.command("data merge entity "+sel(1)+" {acceleration_power:0.25d}", "commands.data.entity.modified")
				bodies[1].power = .25
				d.command("summon breeze_wind_charge 13.5 -52 12.5 {Tags:[ColdWind3],UUID:[I;225,27,12,4],Motion:[-0.125d,0d,0d],acceleration_power:0d}", "commands.summon.success")
				bodies = append(bodies, shot{"breeze_wind_charge", 13.5, -52, 12.5, -.125, 0, false, false, false})
				verifyLive(d)
			}
			d.advance(1)
			for i := range bodies {
				c := &bodies[i]
				if c.v < 0 {
					c.v -= c.power
				} else {
					c.v += c.power
				}
				c.x += c.v
				c.left, c.fired = true, true
			}
			if pass == 2 {
				d.command("kill "+sel(3), "commands.kill.success.single")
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
