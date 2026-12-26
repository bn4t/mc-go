//go:build blackbox

package blackbox

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// Advance only the requested world ticks. The client stays in the
// hive column and observes admissions before installing any nests.
func runHiveClock(t *testing.T, player string, run func(*combatClock)) {
	t.Helper()
	tg := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(player)}, nil)
	defer tg.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			c := &combatClock{t: t, peer: openChatTestPeer(t, target.addr, player)}
			c.freezeAt(4, 8.5, -59, 15, map[[2]int32]bool{{0, 0}: true})
			c.waitForEntityTicks([2]int32{0, 0})
			c.command("scoreboard objectives add FlushTicks minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			c.command("gamerule minecraft:random_tick_speed 0", "commands.gamerule.set")
			c.command("fill 2 -60 4 14 -60 11 minecraft:stone", "commands.fill.success")
			hiveClockStep(c)
			c.command("weather clear", "")
			c.command("time set 6000", "commands.time.set.absolute")
			run(c)
		})
	}
}

func hiveClockStep(c *combatClock) {
	c.t.Helper()
	c.advance(1)
	c.waitPlayerFrames("FlushTicks", 2)
}

func hiveOccupantsAt(c *combatClock, x, z int) string {
	c.t.Helper()
	args := c.command(fmt.Sprintf("data get block %d -59 %d bees", x, z), "commands.data.block.query")
	if len(args) == 0 {
		c.t.Fatal("missing occupant list")
	}
	return mobKBComponentTextBB(args[len(args)-1])
}

// Include the step in each row. Spawn order within a step can differ
// between independent chunks and hives.
type hiveObserver struct {
	ids       []int32
	positions []string
	changes   map[[3]int32]int32
	ticks     []int64
}

func observeHive(c *combatClock) *hiveObserver {
	t := c.t
	start := c.age
	h := &hiveObserver{changes: make(map[[3]int32]int32)}
	c.extra = []int32{server.IDPlayBlockUpdateCB, server.LatestVersion().IDs.PlaySectionBlocksUpdate}
	c.observe = func(pkt conformance.Packet) {
		switch pkt.ID {
		case server.IDPlayBlockUpdateCB, server.LatestVersion().IDs.PlaySectionBlocksUpdate:
			collectBlockUpdates(fmt.Sprintf("%#x:%s", pkt.ID, pkt.Data), h.changes)
		case server.IDPlaySpawnEntity:
			r := protocol.NewPacketReader(pkt.Data)
			id, e1 := r.VarInt()
			_, e2 := r.Read(16)
			typ, e3 := r.VarInt()
			if e1 != nil || e2 != nil || e3 != nil {
				t.Fatal("bad spawn")
			}
			if typ != 11 {
				return
			} // protocol 776 bee
			if slices.Contains(h.ids, id) {
				t.Fatalf("repeat bee spawn %d", id)
			}
			x, e4 := r.Double()
			y, e5 := r.Double()
			z, e6 := r.Double()
			if e4 != nil || e5 != nil || e6 != nil {
				t.Fatal("bad bee position")
			}
			h.ids = append(h.ids, id)
			h.ticks = append(h.ticks, c.age-start)
			h.positions = append(h.positions, fmt.Sprintf("%d %.14f %.14f %.14f", c.age-start, x, y, z))
		}
	}
	return h
}

func checkHiveRows(t *testing.T, label string, rows []string, digest string) {
	t.Helper()
	sum := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(rows, "\n")+"\n")))
	if sum != digest {
		t.Fatalf("%s got %s, want %s\n%s", label, sum, digest, strings.Join(rows, "\n"))
	}
	t.Logf("%s %d rows %s", label, len(rows), sum)
}

func TestHiveTickParity(t *testing.T) {
	runHiveClock(t, "HiveClock", func(c *combatClock) {
		t := c.t
		c.command("setblock 10 -59 10 stone strict", "commands.setblock.success")
		cases := []string{
			`beehive[facing=south,honey_level=0]{bees:[{entity_data:{id:"bee",NoAI:1b},ticks_in_hive:0,min_ticks_in_hive:0}]}`,
			`beehive[facing=south,honey_level=0]{bees:[{entity_data:{id:"bee",NoAI:1b,Age:-20,InLove:30},ticks_in_hive:8,min_ticks_in_hive:10}]}`,
			`beehive[facing=south,honey_level=0]{bees:[{entity_data:{id:"bee",NoAI:1b},ticks_in_hive:11,min_ticks_in_hive:10}]}`,
			`beehive[facing=south,honey_level=4]{bees:[{entity_data:{id:"bee",NoAI:1b,HasNectar:1b},ticks_in_hive:0,min_ticks_in_hive:1}]}`,
			`beehive[facing=south,honey_level=0]{bees:[{entity_data:{id:"cow",NoAI:1b},ticks_in_hive:10,min_ticks_in_hive:8}]}`,
			`beehive[facing=south,honey_level=0]{bees:[{entity_data:{id:"bee",NoAI:1b},ticks_in_hive:2147483647,min_ticks_in_hive:2147483647}]}`,
			`beehive[facing=south,honey_level=0]{bees:[{entity_data:{id:"bee",NoAI:1b},ticks_in_hive:1,min_ticks_in_hive:1},{entity_data:{id:"bee",NoAI:1b},ticks_in_hive:20,min_ticks_in_hive:30}]}`,
			`beehive[facing=south,honey_level=0]{bees:[{entity_data:{id:"bee",NoAI:1b},ticks_in_hive:2,min_ticks_in_hive:1}]}`,
			`beehive[facing=south,honey_level=0]{bees:[{entity_data:{id:"bee",NoAI:1b},ticks_in_hive:-1,min_ticks_in_hive:-1}]}`,
		}
		for i, input := range cases {
			c.command(fmt.Sprintf("setblock %d -59 9 %s strict", 3+i, input), "commands.setblock.success")
		}
		h := observeHive(c)
		var rows []string
		for step := 0; step <= 5; step++ {
			if step > 0 {
				hiveClockStep(c)
			}
			for i := range cases {
				rows = append(rows, fmt.Sprintf("%d %d %s", step, i, hiveOccupantsAt(c, 3+i, 9)))
			}
			if step == 2 {
				c.command("setblock 10 -59 10 air strict", "commands.setblock.success")
			}
		}
		checkHiveRows(t, "occupants", rows, "985948b698979776005ffe0fb5a245ced710a70f4a132b1ff3335c6541f7721c")
		if !slices.Equal(h.ticks, []int64{1, 2, 2, 2, 3, 3, 4}) {
			t.Fatalf("release steps %v", h.ticks)
		}
		pos := [3]int32{6, -59, 9}
		state, ok := world.BlockStateOf("beehive", map[string]string{"facing": "south", "honey_level": "5"})
		if !ok || h.changes[pos] != int32(state) {
			t.Fatalf("wanted full hive update at %v, got %v", pos, h.changes)
		}
	})
}

func hiveBeeRows(c *combatClock, h *hiveObserver, step int) []string {
	t := c.t
	var rows []string
	tx := int32(step * 100)
	for _, id := range h.ids {
		tx++
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		requestEntityDataBB(t, c.peer, tx, id)
		fields := readEntityDataBB(t, ctx, c.peer, tx, c.observe)
		cancel()
		tags, ok := fields["Tags"].(nbt.List)
		if !ok || len(tags.Items) != 1 {
			t.Fatalf("bee tags %#v", fields)
		}
		out := map[string]any{}
		for _, key := range []string{"Age", "AgeLocked", "InLove", "NoAI", "NoGravity", "HasNectar", "HasStung", "Pos", "Health", "CannotEnterHiveTicks", "hive_pos", "flower_pos", "CropsGrownSincePollination", "TicksSincePollination", "CustomName", "CustomNameVisible", "Invulnerable", "Silent", "PersistenceRequired", "Motion", "Rotation", "Fire", "Air"} {
			if v, ok := fields[key]; ok {
				out[key] = v
			}
		}
		rows = append(rows, fmt.Sprintf("%d %s %v", step, tags.Items[0], out))
	}
	return rows
}

func TestHiveFireReleaseParity(t *testing.T) {
	runHiveClock(t, "FireHives", func(c *combatClock) {
		t := c.t
		c.command("time set 14000", "commands.time.set.absolute")
		c.command("setblock 4 -59 8 stone strict", "commands.setblock.success")
		for i := 0; i < 3; i++ {
			c.command(fmt.Sprintf(`setblock %d -59 7 beehive[facing=south,honey_level=4]{bees:[{entity_data:{id:"cow"},ticks_in_hive:1,min_ticks_in_hive:900},{entity_data:{id:"bee",Age:-17,InLove:12,Silent:1b,Tags:["E%d"],Health:6.5f,NoAI:1b,HasNectar:1b,HasStung:1b},ticks_in_hive:8,min_ticks_in_hive:300},{entity_data:{id:"pig"},ticks_in_hive:3,min_ticks_in_hive:8}]} strict`, 4+i*3, i), "commands.setblock.success")
		}

		h := observeHive(c)
		for i := 0; i < 3; i++ {
			x := 4 + i*3
			c.command(fmt.Sprintf("setblock %d -59 6 fire", x), "commands.setblock.success")
			if got := hiveOccupantsAt(c, x, 7); got != `[{ticks_in_hive: 1, entity_data: {id: "minecraft:cow"}, min_ticks_in_hive: 900}, {ticks_in_hive: 3, entity_data: {id: "minecraft:pig"}, min_ticks_in_hive: 8}]` {
				t.Fatalf("hive at %d after fire %s", x, got)
			}
		}
		rows := hiveBeeRows(c, h, 0)
		hiveClockStep(c)
		rows = append(rows, hiveBeeRows(c, h, 1)...)
		slices.Sort(rows)
		slices.Sort(h.positions)
		checkHiveRows(t, "fire spawns", h.positions, "574203c171cc66f3779e2ca441093e7b56952df24197c18c4f5f8454e894911f")
		checkHiveRows(t, "fire bee fields", rows, "963b5236114d21a80269a75c0ff13c6b6d9794afff10d53fafe7cd8379f46d28")
	})
}

func TestHiveReleaseFieldsParity(t *testing.T) {
	runHiveClock(t, "BeesLive", func(c *combatClock) {
		t := c.t
		cases := []string{
			`beehive[facing=north,honey_level=1]{bees:[{entity_data:{id:"bee",NoAI:1b,Tags:["P0"],Age:-20,InLove:50,Silent:1b,NoGravity:1b,Health:7.5f,CustomName:"Little",CustomNameVisible:1b},ticks_in_hive:1,min_ticks_in_hive:0}]}`,
			`bee_nest[facing=east,honey_level=4]{bees:[{entity_data:{id:"bee",NoAI:1b,Tags:["P1"],Age:20,InLove:9,HasStung:1b,HasNectar:1b,CannotEnterHiveTicks:300,TicksSincePollination:120,PollinationTicks:40,crops_grown_since_pollination:2,NoGravity:1b},ticks_in_hive:14,min_ticks_in_hive:3}]}`,
			`beehive[facing=south,honey_level=3]{bees:[{entity_data:{id:"bee",NoAI:1b,Tags:["P2"],Age:3,InLove:70,TagsX:["x"],CustomName:{text:"Jane",color:"gold"},NoGravity:1b},ticks_in_hive:37,min_ticks_in_hive:3}]}`,
			`bee_nest[facing=west,honey_level=5]{bees:[{entity_data:{id:"bee",NoAI:1b,Tags:["P3"],Age:-3,InLove:8,HasNectar:1b},ticks_in_hive:7,min_ticks_in_hive:0}]}`,
			`beehive[facing=north,honey_level=4]{bees:[{entity_data:{id:"bee",NoAI:1b,Tags:["P4"],Age:0,InLove:16,HasNectar:1b,HasStung:0b,CannotEnterHiveTicks:499,FlowerPos:[I;2,-58,7],HivePos:[I;1,1,1],Motion:[1d,2d,3d],Rotation:[15f,10f],Fire:8s,Air:100s},ticks_in_hive:11,min_ticks_in_hive:0}]}`,
			`bee_nest[facing=east,honey_level=4]{bees:[{entity_data:{id:"bee",NoAI:1b,Tags:["P5"],Age:-9,InLove:10,HasNectar:1b,HasStung:1b,Silent:1b,Invulnerable:1b,PersistenceRequired:1b},ticks_in_hive:5,min_ticks_in_hive:0}]}`,
			`beehive[facing=south,honey_level=4]{bees:[{entity_data:{id:"bee",NoAI:1b,Tags:["P6"],Age:1,InLove:2,HasNectar:1b,HasStung:1b},ticks_in_hive:0,min_ticks_in_hive:-1}]}`,
			`bee_nest[facing=west,honey_level=4]{bees:[{entity_data:{id:"bee",NoAI:1b,Tags:["P7"],Age:-12,InLove:9},ticks_in_hive:-2,min_ticks_in_hive:-4}]}`,
			`beehive[facing=north,honey_level=4]{bees:[{entity_data:{id:"bee",NoAI:1b,Tags:["P8"],Age:22,HasNectar:1b,HasStung:1b,NoGravity:1b},ticks_in_hive:16,min_ticks_in_hive:2}]}`,
		}
		for i, input := range cases {
			c.command(fmt.Sprintf("setblock %d -59 %d %s strict", 4+i%3*3, 5+i/3*3, input), "commands.setblock.success")
		}
		h := observeHive(c)
		var rows []string
		for step := 1; step <= 2; step++ {
			hiveClockStep(c)
			if len(h.ids) != len(cases) {
				t.Fatalf("step %d spawned %d bees, want %d", step, len(h.ids), len(cases))
			}
			rows = append(rows, hiveBeeRows(c, h, step)...)

		}
		slices.Sort(rows)
		slices.Sort(h.positions)
		checkHiveRows(t, "bee spawns", h.positions, "02f2f2932571fb77a4d1853031b6a974b025700b32265a96120e225e0463d70f")
		checkHiveRows(t, "released bee fields", rows, "d1a2b0a5e1130b636ed5e3d6399ac67f4e60148543c2a54082ee48a8e4bbb268")
	})
}

func TestHiveExitConditionsParity(t *testing.T) {
	runHiveClock(t, "HiveExit", func(c *combatClock) {
		t := c.t
		c.command("time set 13000", "commands.time.set.absolute")
		front := []string{"air", "stone", "water", "short_grass", "torch", "oak_fence_gate[open=true]", "oak_fence_gate[open=false]", "oak_sign", "light", "oak_slab[type=bottom]", "snow[layers=1]", "powder_snow"}
		for i, blk := range front {
			if i > 0 {
				c.command(fmt.Sprintf("setblock %d -59 10 %s strict", 3+i, blk), "commands.setblock.success")
			}
			c.command(fmt.Sprintf(`setblock %d -59 9 beehive[facing=south,honey_level=2]{bees:[{entity_data:{id:"bee",NoAI:1b},ticks_in_hive:5,min_ticks_in_hive:4}]} strict`, 3+i), "commands.setblock.success")
		}
		c.command(`setblock 3 -59 6 bee_nest[facing=north,honey_level=1]{bees:[{entity_data:{id:"bee",NoAI:1b,HasNectar:1b},ticks_in_hive:5,min_ticks_in_hive:4},{entity_data:{id:"bee",NoAI:1b,HasNectar:1b},ticks_in_hive:5,min_ticks_in_hive:4},{entity_data:{id:"bee",NoAI:1b,HasNectar:1b},ticks_in_hive:5,min_ticks_in_hive:4}]} strict`, "commands.setblock.success")
		c.command(`setblock 4 -59 6 bee_nest[facing=north,honey_level=0]{bees:[{entity_data:{id:"bee",NoAI:1b},ticks_in_hive:5,min_ticks_in_hive:4},{entity_data:{id:"cow"},ticks_in_hive:8,min_ticks_in_hive:1},{entity_data:{id:"bee",NoAI:1b},ticks_in_hive:5,min_ticks_in_hive:4}]} strict`, "commands.setblock.success")
		c.command(`setblock 5 -59 6 bee_nest[facing=north,honey_level=2]{bees:[{entity_data:{id:"bee",Age:-19,AgeLocked:1b,InLove:22,NoAI:1b,Tags:["Lock"]},ticks_in_hive:25,min_ticks_in_hive:1}]} strict`, "commands.setblock.success")

		h := observeHive(c)
		var rows []string
		for step := 0; step <= 6; step++ {
			switch step {
			case 2:
				c.command("weather rain", "")
			case 3:
				c.command("time set 6000", "commands.time.set.absolute")
			case 4:
				c.command("weather clear", "")
			case 6:
				for i := 1; i < len(front); i++ {
					c.command(fmt.Sprintf("setblock %d -59 10 air strict", 3+i), "")
				}
			}
			if step > 0 {
				hiveClockStep(c)
			}
			for i := 0; i < len(front)+3; i++ {
				x, z := 3+i, 9
				if i >= len(front) {
					x -= len(front)
					z = 6
				}

				rows = append(rows, fmt.Sprintf("%d %d %s", step, i, hiveOccupantsAt(c, x, z)))
			}
		}
		checkHiveRows(t, "exit gates", rows, "7567dc5e1ac73c82902ff4db731049cc13cab4664a56f61a162a836e6f9f01f5")
		if len(h.ticks) != 18 {
			t.Fatalf("release steps %v", h.ticks)
		}
		for i, step := range h.ticks {
			if i < 15 && step != 5 || i >= 15 && step != 6 {
				t.Fatalf("release steps %v", h.ticks)
			}
		}
		// Age locking survives release and subsequent entity ticks.
		args := c.command("data get entity @e[type=bee,tag=Lock,limit=1]", "commands.data.entity.query")
		if len(args) == 0 {
			t.Fatal("missing age-locked bee")
		}
		got := mobKBComponentTextBB(args[len(args)-1])
		if !strings.Contains(got, "AgeLocked: 1b") || !strings.Contains(got, "Age: -19,") {
			t.Fatalf("age-locked bee %s", got)
		}
	})
}

func TestHiveWeatherParity(t *testing.T) {
	runHiveClock(t, "HiveWeather", func(c *combatClock) {
		t := c.t
		// An immediately eligible bee checks the environment on the next
		// level tick. A weather command alone is not a release receipt.
		released := func() bool {
			c.command("setblock 5 -59 9 air strict", "")
			c.command(`setblock 5 -59 9 beehive[facing=south]{bees:[{entity_data:{id:"bee",NoAI:1b},ticks_in_hive:1,min_ticks_in_hive:0}]} strict`, "commands.setblock.success")
			c.advance(1)
			return hiveOccupantsAt(c, 5, 9) == "[]"
		}
		for _, entry := range []struct {
			rain         string
			ticks, clear int
		}{
			{"rain", 1, 1}, {"rain", 2, 2}, {"rain", 3, 3}, {"rain", 12, 12}, {"rain", 25, 25},
			{"thunder", 4, 4}, {"thunder", 13, 13},
			// The float32 level can take an extra step to reach zero once
			// the storm has built up. The maximum level also caps the wait.
			{"rain", 56, 57}, {"thunder", 101, 101}, {"rain", 125, 101},
		} {
			c.command("weather clear", "")
			c.advance(2)
			if !released() {
				t.Fatalf("dry control before %v", entry)
			}
			c.command("weather "+entry.rain, "")
			if released() {
				t.Fatalf("left in %v", entry)
			}
			if entry.ticks > 1 {
				c.advance(int64(entry.ticks - 1))
			}
			c.command("weather clear", "")
			skip := max(entry.clear-3, 0)
			if skip > 0 {
				c.advance(int64(skip))
			}
			for j := skip + 1; j <= entry.clear; j++ {
				c.advance(1)
				left := hiveOccupantsAt(c, 5, 9) == "[]"
				if left != (j == entry.clear) {
					t.Fatalf("%v clear step %d release %v", entry, j, left)
				}
			}
			c.advance(2)
		}
		for _, entry := range []struct {
			at    int
			leave bool
		}{
			{12539, true}, {12540, true}, {12541, false}, {12542, false}, {12543, false},
			{23457, false}, {23458, false}, {23459, true}, {23460, true}, {23461, true},
			{23999, true}, {0, true}, {12000, true},
		} {
			c.command(fmt.Sprintf("time set %d", entry.at), "commands.time.set.absolute")
			if released() != entry.leave {
				t.Fatalf("release after time %d, want %v", entry.at, entry.leave)
			}
		}
	})
}

func TestHiveDimensionParity(t *testing.T) {
	runHiveClock(t, "HiveWorlds", func(c *combatClock) {
		dims := []string{"overworld", "the_nether", "the_end"}
		for _, name := range dims[1:] {
			c.command("execute in minecraft:"+name+" run forceload add 4 7", "")
		}
		c.advance(12)
		for _, name := range dims {
			c.command("execute in minecraft:"+name+" run fill 4 80 7 12 80 8 air strict", "")
		}
		// Loading a forced column does not prove its block entities are ticking.
		for _, name := range dims[1:] {
			c.command(fmt.Sprintf(`execute in minecraft:%s run setblock 15 80 7 beehive{bees:[{entity_data:{id:"cow"},ticks_in_hive:0,min_ticks_in_hive:300}]} strict`, name), "commands.setblock.success")
			for attempt := 1; ; attempt++ {
				hiveClockStep(c)
				args := c.command("execute in minecraft:"+name+" run data get block 15 80 7 bees[0].ticks_in_hive", "commands.data.block.query")
				value := mobKBComponentTextBB(args[len(args)-1])
				if value == "1" {
					break
				}
				if value != "0" || attempt >= 150 {
					t.Fatalf("hive clock in %s after %d ticks is %q", name, attempt, value)
				}
			}
		}
		for i, mode := range []string{"time set 18000", "time set 6000", "weather rain", "weather thunder", "weather clear", "time set 12541", "time set 23459", "time set 12901", "time set 18004"} {
			c.command(mode, "")
			if i == 4 {
				c.advance(9)
			}
			x := 4 + i
			for _, name := range dims {
				c.command(fmt.Sprintf(`execute in minecraft:%s run setblock %d 80 7 beehive[facing=south]{bees:[{entity_data:{id:"bee",NoAI:1b},ticks_in_hive:3,min_ticks_in_hive:1}]} strict`, name, x), "commands.setblock.success")
			}
			hiveClockStep(c)
			for _, name := range dims {
				data := c.command(fmt.Sprintf("execute in minecraft:%s run data get block %d 80 7 bees", name, x), "commands.data.block.query")
				want := "[]"
				if name == "overworld" && i != 1 && i != 4 && i != 6 {
					want = `[{ticks_in_hive: 4, entity_data: {id: "minecraft:bee", NoAI: 1b}, min_ticks_in_hive: 1}]`
				}
				if got := mobKBComponentTextBB(data[len(data)-1]); got != want {
					t.Fatalf("%s %s got %s want %s", mode, name, got, want)
				}
			}
		}
	})
}
