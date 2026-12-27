//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Follow both entities through the step after contact. A second
// reversal on leaving the same box changes the position, the velocity
// and the number of motion packets.
func TestProjectileReboundParity(t *testing.T) {
	withContactClockBB(t, func(t *testing.T, c *combatClock) {
		const shot = "@e[tag=Rebound,limit=1]"
		const target = "@e[tag=Redirect,limit=1]"
		type vec = [3]float64
		field := reboundFieldBB(t, c)
		c.command("tp @s 4.5 132 4.5 77 -24", "commands.teleport.success.location.single")
		uuid := field("@s", "UUID")
		for _, kind := range []string{"arrow", "spectral_arrow", "trident"} {
			for _, owner := range []string{"player", "villager", "minecart", "unresolved", "absent"} {
				id := uuid
				look := vec{-.8900875449180603, .4067308008670807, .2054455280303955}
				motion := "49389a4b6818"
				switch owner {
				case "minecart", "villager":
					c.command("summon "+owner+" 4.5 134 12.5 {Tags:[Aim],Rotation:[77f,-24f],NoGravity:1b,NoAI:1b,Silent:1b}", "commands.summon.success")
					id = field("@e[tag=Aim,limit=1]", "UUID")
					if owner == "minecart" {
						look = vec{-.9743609428405762, 0, .2248970866203308}
						motion = "210d9cc6fffc"
					}
				case "unresolved", "absent":
					id = ""
					if owner == "unresolved" {
						id = "[I;123,-188,77,1045]"
					}
					look = vec{}
					motion = ""
				}
				tail := ""
				if id != "" {
					tail = ",Owner:" + id
				}
				var shooter, ball int32
				var emitted, redirected []string
				var power []float64
				shotType, ballType := mustEType(t, kind), mustEType(t, "fireball")
				c.extra = []int32{server.IDPlayEntityMotion, 0x87}
				c.observe = func(q conformance.Packet) {
					r := protocol.NewPacketReader(q.Data)
					switch q.ID {
					case server.IDPlaySpawnEntity:
						sp, ok := dfDecodeSpawn(q.Data)
						if !ok {
							t.Fatal("spawn", q.Data)
						}
						switch sp.typ {
						case shotType:
							shooter = sp.eid
						case ballType:
							ball = sp.eid
						}
					case server.IDPlayEntityMotion, 0x87:
						who, err := r.VarInt()
						if err != nil {
							t.Fatal(err)
						}
						if q.ID == 0x87 {
							value, err := r.Double()
							if err != nil || r.Remaining() != 0 {
								t.Fatal("power", q.Data)
							}
							if who == ball {
								power = append(power, value)
							}
							return
						}
						raw := fmt.Sprintf("%x", q.Data[len(q.Data)-r.Remaining():])
						if _, _, _, err := r.ReadLpVec3(); err != nil || r.Remaining() != 0 {
							t.Fatal("motion", q.Data)
						}
						if who == shooter {
							emitted = append(emitted, raw)
						}
						if who == ball {
							redirected = append(redirected, raw)
						}
					}
				}
				c.command("summon fireball 8.5 136 8.5 {Tags:[Redirect],NoGravity:1b,Silent:1b,acceleration_power:0d}", "commands.summon.success")
				c.command("summon "+kind+" 8.5 136.3 5.5 {Tags:[Rebound],Motion:[0d,0d,2d]"+tail+"}", "commands.summon.success")
				c.advance(2)
				check := func(sel, key string, want vec) {
					t.Helper()
					got := parseMotionBB(t, field(sel, key))
					if want != got {
						t.Fatalf("%s %s %s %s = %v want %v", kind, owner, sel, key, got, want)
					}
				}
				hit := vec{8.5, 136.2873737374954, 8}
				turn := vec{0, -.04504999995231629, -.19602000377655032}
				wire := "f9ff66e8f475"
				if kind == "trident" {
					turn[2] = -.01960200037765503
					wire = "f9ff7d7cf475"
				}
				check(shot, "Pos", hit)
				check(shot, "Motion", turn)
				check(target, "Motion", look)
				if id == "" {
					c.command("execute unless data entity "+target+" Owner", "commands.execute.conditional.pass")
				} else if got := field(target, "Owner"); got != id {
					t.Fatal(kind, owner, "owner", got, id)
				}
				c.advance(1)
				check(shot, "Pos", vec{hit[0], hit[1] + turn[1], hit[2] + turn[2]})
				c.now()
				if shooter == 0 || ball == 0 || !slices.Equal(emitted, []string{wire}) {
					t.Fatal(kind, owner, "ids", shooter, ball, "rebound", emitted, "want", wire)
				}
				if motion == "" {
					if len(redirected)+len(power) != 0 {
						t.Fatal(kind, owner, redirected, power)
					}
				} else if !slices.Equal(redirected, []string{motion}) || !slices.Equal(power, []float64{.1}) {
					t.Fatal(kind, owner, redirected, power, "want", motion, .1)
				}
				c.observe = nil
				c.capture("kill @e[type=!player,distance=..64]")
			}
		}
	})
}

func TestWindChargeReboundParity(t *testing.T) {
	withContactClockBB(t, func(t *testing.T, c *combatClock) {
		const shot = "@e[tag=Rebound,limit=1]"
		const target = "@e[tag=Redirect,limit=1]"
		type vec = [3]float64
		field := reboundFieldBB(t, c)

		c.command("tp @s 4.5 132 4.5 0 0", "commands.teleport.success.location.single")
		uuid := field("@s", "UUID")
		c.extra = []int32{server.IDPlayEntityMotion, 0x87}
		for _, kind := range []string{"wind_charge", "breeze_wind_charge"} {
			for _, row := range []struct {
				delay  int64
				offset float64
				hit    bool
			}{
				{0, 0, true}, {1, 0, true}, {2, 0, true}, {3, 0, true}, {4, 0, true},
				{5, -.16, false}, {5, -.15, true}, {5, .16, true}, {5, .165, false},
			} {
				c.command("summon "+kind+" 8.5 136 8.5 {Tags:[Redirect],NoGravity:1b,Silent:1b,acceleration_power:0d}", "commands.summon.success")
				if row.delay > 0 {
					c.advance(row.delay)
				}
				c.command(fmt.Sprintf("summon arrow 8.5 %g 5.5 {Tags:[Rebound],Motion:[0d,0d,2d],NoGravity:1b,Owner:%s}", 136+row.offset, uuid), "commands.summon.success")
				c.advance(2)
				z, v := 9.480000019073486, 1.9602000377655031
				if row.hit {
					z, v = 8.34375, -.19602000377655032
				}
				check := func(sel, key string, want vec) {
					t.Helper()
					got := parseMotionBB(t, field(sel, key))
					if got != want {
						t.Fatalf("%s %+v %s %s = %v want %v", kind, row, sel, key, got, want)
					}
				}
				check(shot, "Pos", vec{8.5, 136 + row.offset, z})
				check(shot, "Motion", vec{0, 0, v})
				// The target has already ticked twice when the arrow arrives.
				aimed := row.hit && (kind == "breeze_wind_charge" || row.delay >= 3)
				if aimed {
					if got := field(target, "Owner"); got != uuid {
						t.Fatal(kind, row, got, uuid)
					}
					check(target, "Motion", vec{0, 0, 1})
				} else {
					c.command("execute unless data entity "+target+" Owner", "commands.execute.conditional.pass")
					check(target, "Motion", vec{})
				}
				c.advance(1)
				check(shot, "Pos", vec{8.5, 136 + row.offset, z + v})
				if aimed {
					check(target, "Pos", vec{8.5, 136, 9.6})
				} else {
					check(target, "Pos", vec{8.5, 136, 8.5})
				}
				c.capture("kill @e[type=!player,distance=..64]")
			}
		}
	})
}

func reboundFieldBB(t *testing.T, c *combatClock) func(string, string) string {
	field := func(sel, key string) string {
		t.Helper()
		args := c.command("data get entity "+sel+" "+key, "commands.data.entity.query")
		if len(args) != 2 {
			t.Fatal(sel, key, args)
		}
		return strings.ReplaceAll(mobKBComponentTextBB(args[1]), " ", "")
	}
	return field
}

// The exact box wins even on the seventh step. A shot that only
// reaches the expanded box gets a point on the true face. Ending
// exactly at a plane and leaving it on the next step misses.
func TestShaftEntryParity(t *testing.T) {
	withContactClockBB(t, func(t *testing.T, c *combatClock) {
		type vec = [3]float64
		field := reboundFieldBB(t, c)
		const sel = "@e[tag=Range,limit=1]"
		for _, row := range []struct {
			x, z  float64
			steps int64
			pos   vec
			speed float64
		}{
			{8.5, 7.51, 1, vec{8.5, 136.25, 8}, -.04950000047683716},
			{8.5, 7.5, 4, vec{8.5, 136.25, 9.470199528230191}, .480298023506985},
			{8.5, 8.2, 3, vec{8.5, 136.25, 9.685050014209747}, .4851495140204431},
			{8.5, 5.75, 5, vec{8.5, 136.25, 8}, -.04754950478523941},
			{8.5, 4.75, 7, vec{8.5, 136.25, 8}, -.046603270537878626},
			{8.75, 4.6, 7, vec{8.666666666666666, 136.33333333333334, 8}, -.046603270537878626},
			{9.25, 4.6, 7, vec{9, 136.33333333333334, 8}, -.046603270537878626},
			{9.251, 4.6, 7, vec{9.251, 136.25, 7.996732701498113}, .4660327053787862},
			{8.5, 2.75, 11, vec{8.5, 136.3437500023283, 8}, -.044766917456608823},
		} {
			c.command("summon fireball 8.5 136 8.5 {NoGravity:1b,acceleration_power:0d}", "commands.summon.success")
			cmd := fmt.Sprintf("summon arrow %.4f 136.25 %.4f {Tags:[Range],Motion:[0d,0d,0.5d],NoGravity:1b}", row.x, row.z)
			c.command(cmd, "commands.summon.success")
			c.advance(row.steps)
			if got := parseMotionBB(t, field(sel, "Pos")); got != row.pos {
				t.Fatal(cmd, "position", got, row.pos)
			}
			if got := parseMotionBB(t, field(sel, "Motion")); got != (vec{0, 0, row.speed}) {
				t.Fatal(cmd, "motion", got, row.speed)
			}
			c.capture("kill @e[type=!player,distance=..64]")
		}
	})
}
