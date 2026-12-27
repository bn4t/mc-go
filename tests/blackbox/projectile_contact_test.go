//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"math"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

var contactTypesBB = []string{
	"snowball", "egg", "ender_pearl", "experience_bottle", "splash_potion", "lingering_potion",
	"llama_spit", "small_fireball", "fireball", "wither_skull", "dragon_fireball", "shulker_bullet",
}

type contactVecBB = [3]float64

type contactLaneBB struct {
	from, velocity contactVecBB
	// A zero step is an unobstructed control. A nonzero component of
	// limit specifies the struck plane, including both planes at corners.
	step          int
	limit, normal contactVecBB
}

// Keep impact order across command replies. Group adjacent spawns of
// the same kind because hatch and experience counts are random.
type contactTraceBB struct {
	label, kind             string
	id                      int32
	sequence                []string
	births                  []dfSpawn
	level, particles, sound []byte
	blast                   contactVecBB
	radius                  float32
}

func (o *contactTraceBB) observe(t *testing.T, p conformance.Packet) {
	t.Helper()
	record := func(event string) { o.sequence = append(o.sequence, event) }
	r := protocol.NewPacketReader(p.Data)
	switch p.ID {
	case server.IDPlaySpawnEntity:
		sp, ok := dfDecodeSpawn(p.Data)
		if !ok {
			t.Fatal(o.label, "short add_entity")
		}
		if sp.typ == mustEType(t, o.kind) {
			if o.id != 0 || sp.eid <= 0 {
				t.Fatal(o.label, "duplicate or invalid pairing", sp)
			}
			o.id = sp.eid
			return
		}
		switch sp.typ {
		case mustEType(t, "experience_orb"), mustEType(t, "area_effect_cloud"), mustEType(t, "chicken"):
			if len(o.births) == 0 || o.births[len(o.births)-1].typ != sp.typ || o.sequence[len(o.sequence)-1] != "spawn" {
				record("spawn")
			}
			o.births = append(o.births, sp)
		}
	case server.IDPlayEntityEvent:
		n, err := r.Int()
		if err != nil || r.Remaining() != 1 {
			t.Fatal(o.label, "invalid entity_event")
		}
		if n == o.id {
			record(fmt.Sprintf("event%d", p.Data[4]))
		}
	case server.IDPlayLevelEvent:
		o.level = p.Data
		record("level")
	case 0x24:
		b := decodeExplode(t, p.Data)
		o.blast = contactVecBB{b.x, b.y, b.z}
		o.radius = b.radius
		record("explode")
	case 0x2f:
		if o.kind == "shulker_bullet" {
			o.particles = p.Data
			record("particles")
		}
	case 0x75:
		if id, err := r.VarInt(); err == nil && id == 1467 {
			o.sound = p.Data
			record("sound")
		}
	case server.IDPlayRemoveEntity:
		n, err := r.VarInt()
		if err != nil || n < 0 {
			t.Fatal(o.label, "bad remove count")
		}
		for range n {
			id, err := r.VarInt()
			if err != nil {
				t.Fatal(err)
			}
			if id == o.id {
				record("remove")
			}
		}
		if r.Remaining() != 0 {
			t.Fatal(o.label, "trailing remove data")
		}
	}
}

func (o *contactTraceBB) checkImpact(t *testing.T, hit, end, normal contactVecBB) {
	t.Helper()
	want := "remove"
	var level protocol.Buffer
	switch o.kind {
	case "egg", "snowball":
		want = "event3 remove"
		if o.kind == "egg" && len(o.births) > 0 {
			if n := len(o.births); n != 1 && n != 4 {
				t.Fatal(o.label, "chick count", n)
			}
			for _, sp := range o.births {
				if sp.typ != mustEType(t, "chicken") {
					t.Fatal(o.label, "unexpected egg spawn", sp)
				}
			}
			want = "spawn " + want
		}
	case "fireball", "wither_skull":
		if o.blast != hit {
			t.Fatal(o.label, "explosion", o.blast, "want", hit)
		}
		want = "explode remove"
	case "experience_bottle", "splash_potion", "lingering_potion", "dragon_fireball":
		event, data := int32(2002), int32(-13083194)
		want = "level remove"
		if o.kind == "dragon_fireball" {
			event, data = 2006, 1
		}
		level.Int(event)
		level.Position(int32(math.Floor(hit[0])), int32(math.Floor(hit[1])), int32(math.Floor(hit[2])))
		level.Int(data)
		level.Bool(false)
		if !bytes.Equal(o.level, level.Bytes()) {
			t.Fatalf("%s level_event %x want %x", o.label, o.level, level.Bytes())
		}
		if o.kind == "experience_bottle" || o.kind == "dragon_fireball" {
			want = "level spawn remove"
			typ, pos := "area_effect_cloud", hit
			if o.kind == "experience_bottle" {
				typ = "experience_orb"
				for i, n := range normal {
					pos[i] += .25 * n
				}
			} else if len(o.births) != 1 {
				t.Fatal(o.label, "cloud count", len(o.births))
			}
			for _, sp := range o.births {
				if sp.typ != mustEType(t, typ) || (contactVecBB{sp.x, sp.y, sp.z}) != pos {
					t.Fatal(o.label, "spawn", sp, "want", typ, pos)
				}
			}
		}
	case "shulker_bullet":
		want = "particles sound remove"
		var particles, sound protocol.Buffer
		particles.Bool(false)
		particles.Bool(false)
		sound.VarInt(1467)
		sound.VarInt(5)
		for _, v := range end {
			particles.Double(v)
			sound.Int(int32(v * 8))
		}
		for range 3 {
			particles.Float(.2)
		}
		particles.Float(0)
		particles.Int(2)
		particles.VarInt(30)
		sound.Float(1)
		sound.Float(1)
		if !bytes.Equal(o.particles, particles.Bytes()) || len(o.sound) != sound.Len()+8 || !bytes.HasPrefix(o.sound, sound.Bytes()) {
			t.Fatalf("%s hit effects %x %x want %x %x", o.label, o.particles, o.sound, particles.Bytes(), sound.Bytes())
		}
	}
	if got := strings.Join(o.sequence, " "); got != want {
		t.Fatal(o.label, "impact", got, "want", want)
	}
}

// The first flight step depends on the launch family. Read both vectors
// from the server on every surviving step, including re-entry from outside.
func checkContactLaneBB(t *testing.T, c *combatClock, kind, label string, l contactLaneBB, flat bool) {
	t.Helper()
	const shot = "@e[tag=ContactProbe,limit=1]"
	o := contactTraceBB{label: label, kind: kind}
	c.observe = func(p conformance.Packet) { o.observe(t, p) }
	noGravity := 0
	if flat {
		noGravity = 1
	}
	pos, v := l.from, l.velocity
	c.command(fmt.Sprintf("summon %s %.8f %.8f %.8f {Tags:[ContactProbe],Motion:[%gd,%gd,%gd],NoGravity:%db,acceleration_power:0d,ExplosionPower:0b}", kind, pos[0], pos[1], pos[2], v[0], v[1], v[2], noGravity), "commands.summon.success")
	steps := l.step
	if steps == 0 {
		steps = 2
	}
	for tick := 1; tick <= steps; tick++ {
		c.advance(1)
		if o.id == 0 {
			t.Fatal(label, "missing pairing")
		}
		drag, gravity := float64(float32(.99)), .03
		switch kind {
		case "llama_spit":
			gravity = .06
		case "shulker_bullet":
			drag, gravity = 1, .04
		case "splash_potion", "lingering_potion":
			gravity = .05
		case "experience_bottle":
			gravity = .07
		case "fireball", "wither_skull", "small_fireball", "dragon_fireball":
			drag, gravity = float64(float32(.95)), 0
		}
		if flat {
			gravity = 0
		}
		for i := range v {
			if kind == "llama_spit" {
				pos[i] += v[i]
				v[i] *= drag
				if i == 1 {
					v[i] -= gravity
				}
				continue
			}
			if i == 1 {
				v[i] -= gravity
			}
			v[i] *= drag
			pos[i] += v[i]
		}
		if tick == l.step {
			c.command("execute unless entity "+shot, "commands.execute.conditional.pass")
			hit := pos
			for i, q := range l.limit {
				if q != 0 {
					hit[i] = q
				}
			}
			o.checkImpact(t, hit, pos, l.normal)
			break
		}
		for _, field := range []struct {
			name string
			want contactVecBB
		}{{"Pos", pos}, {"Motion", v}} {
			args := c.command("data get entity "+shot+" "+field.name, "commands.data.entity.query")
			if len(args) != 2 {
				t.Fatal(label, "query", args)
			}
			if got := parseMotionBB(t, playerRotationTextBB(args[1])); got != field.want {
				t.Fatalf("%s tick %d %s %v want %v", label, tick, field.name, got, field.want)
			}
		}
		if len(o.sequence) != 0 {
			t.Fatal(label, "premature impact", o.sequence)
		}
	}
	c.observe = nil
	if l.step == 0 {
		c.command("kill "+shot, "commands.kill.success.single")
	}
	if len(o.births) > 0 {
		for _, typ := range []string{"chicken", "experience_orb", "area_effect_cloud"} {
			if o.births[0].typ == mustEType(t, typ) {
				c.capture("kill @e[type=" + typ + ",distance=..24]")
			}
		}
	}
}

func withContactClockBB(t *testing.T, run func(*testing.T, *combatClock)) {
	withWindCoverServers(t, func(t *testing.T, d *respawnBlockDriver) {
		d.require("tp @s 4.5 132 4.5", "commands.teleport.success.location.single")
		c := &combatClock{t: t, peer: d.client, age: d.frozenAge, extra: []int32{0x24, 0x2f}}
		c.advance(10)
		c.command("worldborder center 8.0 8.0", "commands.worldborder.center.success")
		run(t, c)
	})
}

func TestProjectileEdgeContactParity(t *testing.T) {
	withContactClockBB(t, func(t *testing.T, c *combatClock) {
		type vec = contactVecBB
		for _, width := range []float64{10, 10.5} {
			c.command(fmt.Sprintf("worldborder set %g", width), "commands.worldborder.set.immediate")
			lo, edge := 8-width/2, 8+width/2
			hi := edge - 0.000009999999747378752
			for _, kind := range contactTypesBB {
				slowStep := 2
				if width == 10 && (kind == "llama_spit" || kind == "shulker_bullet") {
					slowStep = 1
				}
				for i, l := range []contactLaneBB{
					{vec{6, 136.5, 8}, vec{4, 0, 0}, 2, vec{hi, 0, 0}, vec{1, 0, 0}},
					{vec{12.5, 136.5, 7}, vec{.5, 0, 0}, slowStep, vec{hi, 0, 0}, vec{1, 0, 0}},
					{vec{12.5, 136.5, 8}, vec{2, .5, 1}, 1, vec{hi, 0, 0}, vec{1, 0, 0}},
					{vec{edge, 136.5, 8}, vec{2, 0, 0}, 0, vec{}, vec{}},
					{vec{13.5, 136.5, 8}, vec{2, 0, 0}, 0, vec{}, vec{}},
					{vec{13.5, 136.5, 8}, vec{-2, 0, 0}, 0, vec{}, vec{}},
					{vec{4, 136.5, 8}, vec{-3, 0, 0}, 1, vec{lo, 0, 0}, vec{-1, 0, 0}},
					{vec{8, 136.5, 12}, vec{0, 0, 2}, 1, vec{0, 0, hi}, vec{0, 0, 1}},
					{vec{11, 136.5, 11}, vec{3, 0, 3}, 1, vec{hi, 0, hi}, vec{0, 0, 1}},
					{vec{4, 136.5, 4}, vec{-2, 0, -3}, 1, vec{lo, 0, lo}, vec{0, 0, -1}},
				} {
					checkContactLaneBB(t, c, kind, fmt.Sprintf("%s width %g path %d", kind, width, i), l, false)
				}
			}
		}
	})
}

func TestProjectileShapeContactParity(t *testing.T) {
	withContactClockBB(t, func(t *testing.T, c *combatClock) {
		c.command("worldborder set 32", "commands.worldborder.set.immediate")
		type vec = contactVecBB
		for _, kind := range contactTypesBB {
			for i, l := range []struct {
				block   string
				y, z, x float64
			}{
				{"obsidian", 136.5, 8.5, 8},
				{"stone_slab", 136.25, 8.5, 8},
				{"stone_slab", 136.75, 8.5, 0},
				{"oak_fence", 136.5, 8.05, 0},
				{"oak_fence", 136.5, 8.5, 8.375},
				{"iron_bars", 136.5, 8.5, 8.4375},
				{"oak_trapdoor", 136.15, 8.5, 8},
				{"oak_trapdoor", 136.26, 8.5, 0},
				{"cobweb", 136.5, 8.5, 0},
				{"water", 136.5, 8.5, 0},
				{"powder_snow", 136.5, 8.5, 0},
				{"end_rod[facing=up]", 136.5, 8.5, 8.375},
			} {
				c.command("setblock 8 136 8 "+l.block, "commands.setblock.success")
				step := 0
				if l.x != 0 {
					step = 1
				}
				lane := contactLaneBB{vec{6.5, l.y, l.z}, vec{4, 0, 0}, step, vec{l.x, 0, 0}, vec{-1, 0, 0}}
				checkContactLaneBB(t, c, kind, fmt.Sprintf("%s shape %d %s", kind, i, l.block), lane, true)
				c.capture("fill 6 135 7 10 137 9 air")
			}
		}
	})
}
