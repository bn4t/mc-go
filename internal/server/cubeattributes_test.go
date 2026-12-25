package server

import (
	"math"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

func TestCubeLoadOrder(t *testing.T) {
	for _, tc := range []struct {
		kind, tag            string
		size                 int32
		hp, maxHP            float32
		speed, attack, armor float64
	}{
		{"slime", `{}`, 1, 1, 1, .30000001192092896, 1, 0},
		{"magma_cube", `{Size:3,Health:15.5f}`, 4, 15.5, 16, .6000000238418579, 4, 12},
		{"slime", `{Size:3,Health:36f,attributes:[{id:"minecraft:max_health",base:12d},{id:"minecraft:movement_speed",base:0.7d}]}`, 4, 12, 12, .7, 4, 0},
		{"slime", `{Size:2147483647}`, 1, 1, 1, .30000001192092896, 1, 0},
		{"sulfur_cube", `{Size:3,Health:3.5f}`, 4, 3.5, 16, .6000000238418579, 0, 0},
	} {
		t.Run(tc.kind+tc.tag, func(t *testing.T) {
			tag, _, err := parseSNBTTag(tc.tag, 0)
			if err != nil {
				t.Fatal(err)
			}
			e := &Entity{Type: mustEntityType(tc.kind), Living: true}
			if !applyRawLivingSummonAttributes(e, tag) {
				t.Fatal("missing attribute load")
			}
			if e.CubeSize != tc.size || e.Health != tc.hp || e.MaxHealth != tc.maxHP ||
				e.AttrBase["movement_speed"] != tc.speed || e.AttrBase["attack_damage"] != tc.attack || e.AttrBase["armor"] != tc.armor {
				t.Fatalf("size=%d health=%v/%v attributes=%v", e.CubeSize, e.Health, e.MaxHealth, e.AttrBase)
			}
			if _, ok := e.AttrBase["attack_damage"]; ok != (tc.kind != "sulfur_cube") {
				t.Fatal("unexpected attack base presence")
			}
			if _, ok := e.AttrBase["armor"]; ok != (tc.kind == "magma_cube") {
				t.Fatal("unexpected armor base presence")
			}
			for k := range e.AttrBase {
				if !e.AttrTouched[k] {
					t.Fatalf("unsaved base %s", k)
				}
			}
		})
	}
}

func TestCubeSizeRange(t *testing.T) {
	for _, tc := range []struct {
		value any
		want  int32
	}{
		{nil, 1}, {"4", 1}, {int8(-1), 1}, {int64(2), 3}, {float32(1.9), 2}, {int32(126), 127}, {int32(127), 127}, {int32(math.MaxInt32), 1},
	} {
		e := &Entity{Type: mustEntityType("slime"), Living: true}
		loadCubeFields(e, "slime", tc.value, int8(1))
		if cubeSizeOf(e) != tc.want || !e.CubeWasGround {
			t.Fatalf("size input %v yielded %d, grounded %t", tc.value, e.CubeSize, e.CubeWasGround)
		}
		loadCubeFields(e, "slime", nil, nil)
		if cubeSizeOf(e) != 1 || e.CubeWasGround {
			t.Fatalf("missing fields left size %d ground %t", e.CubeSize, e.CubeWasGround)
		}
	}
}

func TestCubeBodyRoundTrip(t *testing.T) {
	s := nativeSaveTestServer(t)
	enforceSession(t, s, "P")
	s.runSummon("P", []string{"slime", "1", "2", "1", `{Size:2,Health:7f,wasOnGround:1b,NoGravity:1b,NoAI:1b,Passengers:[{id:"minecraft:magma_cube",Size:3,Health:15.5f,wasOnGround:1b,NoGravity:1b,NoAI:1b}]}`})
	var root, child [16]byte
	check := func(s *Server, cold bool) {
		t.Helper()
		var p, q *Entity
		for _, copy := range s.entities.All() {
			switch copy.Type {
			case mustEntityType("slime"):
				p, _ = s.entities.GetPtr(copy.ID)
			case mustEntityType("magma_cube"):
				q, _ = s.entities.GetPtr(copy.ID)
			}
		}
		if p == nil || q == nil || q.Riding != p.ID || !p.CubeWasGround || !q.CubeWasGround || p.CubeSize != 3 || q.CubeSize != 4 || p.Health != 7 || q.Health != 15.5 || q.AttrBase["armor"] != 12 {
			t.Fatalf("missing or incorrect cube pair, cold=%t", cold)
		}
		if cold && (root != p.UUID || child != q.UUID) {
			t.Fatal("identity changed")
		}
		if p.UUID == q.UUID {
			t.Fatal("rider identity equals root")
		}
		root, child = p.UUID, q.UUID
	}
	check(s, false)
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	chunks, err := world.LoadEntityRegionChunks(world.DimensionDir(s.WorldDir, dimOverworld))
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, r := range chunks[[2]int32{0, 0}] {
		if r["id"] != "minecraft:slime" {
			continue
		}
		found++
		ps, _ := r["Passengers"].(nbt.List)
		if r["Size"] != int32(2) || r["wasOnGround"] != int8(1) || r["Health"] != float32(7) || len(ps.Items) != 1 {
			t.Fatalf("root fields %v", r)
		}
		ch, _ := ps.Items[0].(map[string]any)
		if ch["id"] != "minecraft:magma_cube" || ch["Size"] != int32(3) || ch["wasOnGround"] != int8(1) || ch["Health"] != float32(15.5) {
			t.Fatalf("child fields %v", ch)
		}
	}
	if found != 1 {
		t.Fatalf("saved roots %d", found)
	}
	restored := nativeSaveTestServer(t)
	restored.WorldDir = s.WorldDir
	if err := restored.LoadWorld(); err != nil {
		t.Fatal(err)
	}
	enforceSession(t, restored, "P")
	check(restored, true)
}

func TestSulfurCubeAgeBoundary(t *testing.T) {
	e := &Entity{Type: mustEntityType("sulfur_cube"), Living: true, Baby: true, Age: -1, AgeLocked: true, Health: 3.5}
	setCubeSize(e, "sulfur_cube", 4)
	mobAgeFrame(e, "sulfur_cube")
	if e.Age != -1 || !e.Baby || e.CubeSize != 4 || e.Health != 3.5 {
		t.Fatal("locked age advanced")
	}
	e.AgeLocked = false
	mobAgeFrame(e, "sulfur_cube")
	if e.Age != 0 || e.Baby || e.CubeSize != 2 || e.Health != 8 || e.MaxHealth != 8 || e.AttrBase["movement_speed"] != .4000000059604645 {
		t.Fatalf("adult size %d, health %v/%v, attributes %v", e.CubeSize, e.Health, e.MaxHealth, e.AttrBase)
	}
	e.Age = 1
	e.Health = 2
	mobAgeFrame(e, "sulfur_cube")
	if e.Age != 0 || e.Health != 2 {
		t.Fatal("positive age expiration healed an adult")
	}
}
