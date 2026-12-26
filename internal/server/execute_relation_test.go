package server

import (
	"slices"
	"testing"
)

func TestExecuteVehicleRelationSources(t *testing.T) {
	s := simulationTestServer(t)
	rider := entityViewer(t, s, 776, "RelPilot")
	guest := entityViewer(t, s, 776, "RelGuest")
	rid, gid := rider.entityID.Load(), guest.entityID.Load()
	root := s.entities.Spawn(&Entity{Type: mustEntityType("oak_boat"), X: 12.5, Y: -60, Z: 3.5})
	mount := s.entities.Spawn(&Entity{Type: mustEntityType("pig"), Living: true, Health: 10, X: 12.5, Y: -60, Z: 3.5})
	root.Passengers = []int32{mount.ID, gid}
	mount.Passengers = []int32{rid}
	mount.Riding = root.ID
	rider.riding.Store(mount.ID)
	guest.riding.Store(root.ID)
	check := func(source *dataEntity, relation string, ids ...int32) {
		t.Helper()
		got := s.executeRelated(source, relation)
		if len(got) != len(ids) {
			t.Fatalf("%s got %d want %v", relation, len(got), ids)
		}
		for i, d := range got {
			if entityIDOf(d) != ids[i] || ((ids[i] == rid || ids[i] == gid) != (d.sess != nil)) {
				t.Fatalf("%s index %d got %+v want %d", relation, i, d, ids[i])
			}
		}
	}
	boat := &dataEntity{mob: root}
	pig := &dataEntity{mob: mount}
	check(nil, "vehicle")
	check(&dataEntity{sess: rider}, "vehicle", mount.ID)
	check(pig, "vehicle", root.ID)
	check(boat, "passengers", mount.ID, gid)
	check(boat, "controller", mount.ID)
	check(pig, "passengers", rid)
	check(pig, "controller")
	check(boat, "vehicle")
	old := s.entities.Spawn(&Entity{Type: mustEntityType("cow"), Dormant: true})
	root.Passengers = append(root.Passengers, old.ID)
	check(boat, "passengers", mount.ID, gid)
	s.entities.Remove(old.ID)
	check(boat, "passengers", mount.ID, gid)
	root.Passengers = root.Passengers[1:]
	check(boat, "controller", gid)
	check(boat, "passengers", gid)
}

func TestExecuteRelationFork(t *testing.T) {
	s, _ := randSim(t)
	root := s.entities.Spawn(&Entity{Type: mustEntityType("oak_boat"), X: 12.5, Y: -60, Z: 3.5})
	for _, kind := range []string{"cow", "pig"} {
		rider := s.entities.Spawn(&Entity{Type: mustEntityType(kind), Living: true, Health: 10, Riding: root.ID})
		root.Passengers = append(root.Passengers, rider.ID)
	}
	executor := &dataEntity{mob: root}
	source := &commandSourceFrame{actor: neutralCommandActor, dim: s.dimOf(neutralCommandActor), pos: [3]float64{8.5, -58, 8.5}, level: 4, display: literal("Server"), executor: executor, results: &commandExecutionResults{}}
	invoke := func(text string) reply {
		t.Helper()
		fields := splitCommandArgs(text)
		r := s.withCommandFrame(source, func() reply {
			out, ok := s.runCommandAt(neutralCommandActor, 4, fields[0], fields[1:])
			if !ok {
				t.Fatal(text)
			}
			return out
		})
		if s.activeCommandSource != nil || s.functionExecution != nil || source.executor != executor {
			t.Fatal("executor or command budget escaped the fork")
		}
		return r
	}
	invoke("scoreboard objectives add seats dummy")
	for _, test := range []struct {
		name  string
		count int
	}{
		{"on passengers", 2}, {"on controller", 1}, {"on vehicle", 0},
		{"on passengers on vehicle", 2}, {"on passengers on passengers", 0},
		{"on passengers if entity @s[type=cow]", 1}, {"on passengers on vehicle if entity @s[type=oak_boat]", 2},
		{"on passengers if entity @s[distance=..1]", 0}, {"on passengers at @s if entity @s[distance=..1]", 2},
		{"on passengers on vehicle on passengers", 4},
	} {
		invoke("scoreboard players set x seats 0")
		r := invoke("execute " + test.name + " run scoreboard players add x seats 1")
		score := invoke("scoreboard players get x seats")
		if r.fail != nil || !score.hasResult || score.result != test.count {
			t.Fatalf("%s got %d want %d, failure %v", test.name, score.result, test.count, r.fail)
		}
	}
	for _, cmd := range []string{"execute on", "execute on vehicle", "execute on bogus run list", "execute on vehicle run not_a_command", "execute on passengers run scoreboard players set x seats nope"} {
		if r := invoke(cmd); r.fail == nil {
			t.Fatalf("accepted %s", cmd)
		}
	}
	before := slices.Clone(root.Passengers)
	invoke("gamerule minecraft:max_command_forks 2")
	invoke("scoreboard players set x seats 0")
	invoke("execute on passengers run scoreboard players add x seats 1")
	if got := invoke("scoreboard players get x seats"); !got.hasResult || got.result != 0 || !slices.Equal(before, root.Passengers) {
		t.Fatal("fork limit admitted a partial list")
	}
}
