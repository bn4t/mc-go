//go:build blackbox

package blackbox

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
)

const dryBodyBB = "@e[tag=DryTest,limit=1]"

func dryFieldBB(t *testing.T, c *combatClock, name string) string {
	t.Helper()
	args := c.command("data get entity "+dryBodyBB+" "+name, "commands.data.entity.query")
	if len(args) != 2 {
		t.Fatal(name, args)
	}
	return strings.ReplaceAll(playerRotationTextBB(args[1]), " ", "")
}

func dryFieldsBB(t *testing.T, c *combatClock, label string, pos, vel [3]float64, dist float64, ground bool) {
	t.Helper()
	for _, row := range []struct {
		key  string
		want [3]float64
	}{{"Pos", pos}, {"Motion", vel}} {
		got := parseMotionBB(t, dryFieldBB(t, c, row.key))
		if got != row.want {
			t.Fatalf("%s %s %v want %v", label, row.key, got, row.want)
		}
	}
	f, err := strconv.ParseFloat(strings.TrimSuffix(dryFieldBB(t, c, "fall_distance"), "d"), 64)
	if err != nil || f != dist {
		t.Fatal(label, "fall", f, err, "want", dist)
	}
	bit := "0b"
	if ground {
		bit = "1b"
	}
	relData(t, c, "data get entity "+dryBodyBB+" OnGround", bit)
}

// Keep all five steps at full precision. The yaw samples are the
// measured outcomes on each step, including the initial flip when
// the first movement is nearly opposite the original heading.
func TestVehicleDryFlightParity(t *testing.T) {
	withContactClockBB(t, func(t *testing.T, c *combatClock) {
		type vec = [3]float64
		for _, kind := range []string{"minecart", "oak_boat", "bamboo_raft", "oak_chest_boat"} {
			for i, tc := range []struct {
				v         vec
				noGravity bool
				yaw       [5]float32
			}{
				{vec{0, 0, 0}, false, [5]float32{37, 37, 37, 37, 37}},
				{vec{0.125, -0.0625, 0.25}, true, [5]float32{-116.56503, -116.56504, -116.564896, -116.5649, -116.56505}},
				{vec{0.125, -0.0625, 0.25}, false, [5]float32{-116.56503, -116.56504, -116.564896, -116.5649, -116.56505}},
				{vec{-0.4, 0.3, 0.075}, false, [5]float32{-10.619586, -10.619593, -10.619622, -10.619636, -10.6196}},
				{vec{0.8, 0.3, -1.1}, true, [5]float32{135, 135, 135, 135.00002, 135}},
				{vec{0.001, -0.001, 0}, true, [5]float32{37, 37, 37, 37, 37}},
				{vec{-0.25, 0, 0.25}, true, [5]float32{-45, -44.999992, -44.99999, -44.999992, -45.000004}},
				{vec{0.25, 0, 0.25}, true, [5]float32{45, 45, 44.999985, 44.999985, 45}},
			} {
				if (kind == "bamboo_raft" || kind == "oak_chest_boat") && i > 2 {
					break
				}
				p, v, fall := vec{4.5, 136, 14.5}, tc.v, 4.5
				grav := "0b"
				if tc.noGravity {
					grav = "1b"
				}
				c.command(fmt.Sprintf("summon %s 4.5 136 14.5 {Tags:[DryTest],Rotation:[37f,15f],fall_distance:4.5d,Motion:[%gd,%gd,%gd],NoGravity:%s}", kind, v[0], v[1], v[2], grav), "commands.summon.success")
				label := fmt.Sprintf("%s case %d", kind, i)
				dryFieldsBB(t, c, label, p, v, fall, false)
				for j, heading := range tc.yaw {
					c.advance(1)
					if !tc.noGravity {
						v[1] -= .04
					}
					for _, axis := range []int{0, 2} {
						if kind == "minecart" {
							v[axis] = min(.4, max(-.4, v[axis]))
						} else {
							v[axis] *= float64(float32(.9))
						}
					}
					fall -= float64(float32(min(0, v[1])))
					for k := range p {
						p[k] += v[k]
						if kind == "minecart" {
							v[k] *= float64(float32(.95))
						}
					}
					dryFieldsBB(t, c, fmt.Sprintf("%s tick %d", label, j+1), p, v, fall, false)
					rot := "[37.0f,15.0f]"
					if kind == "minecart" {
						yaw := strconv.FormatFloat(float64(heading), 'f', -1, 32)
						if !strings.Contains(yaw, ".") {
							yaw += ".0"
						}
						rot = "[" + yaw + "f,0.0f]"
					}
					relData(t, c, "data get entity "+dryBodyBB+" Rotation", rot)
				}
				c.command("kill "+dryBodyBB, "commands.kill.success.single")
			}
		}
	})
}

// The ground under a sliding hull changes its drag even if gravity
// is off. A wall only cancels the velocity on its contact axis.
// Expected states are samples from the stepped 26.2 server.
func TestVehicleDryContactParity(t *testing.T) {
	withContactClockBB(t, func(t *testing.T, c *combatClock) {
		c.command("fill -1 134 4 11 134 18 stone", "commands.fill.success")
		c.command("fill 7 135 6 7 141 12 stone", "commands.fill.success")
		type vec = [3]float64
		for _, row := range []struct {
			kind, pos, tail string
			steps           int64
			at, motion      vec
			ground          bool
		}{
			{"minecart", "4.5 135 14.5", "", 1, vec{4.5, 135, 14.5}, vec{0, 0, 0}, true},
			{"minecart", "4.5 135 14.5", "Motion:[0.125d,0d,0.25d]", 2, vec{4.6875, 135, 14.875}, vec{0.0625, 0, 0.125}, true},
			{"minecart", "4.5 135 14.5", "NoGravity:1b,Motion:[0.125d,0d,0.25d]", 1, vec{4.625, 135, 14.75}, vec{0.11874999850988388, 0, 0.23749999701976776}, false},
			{"minecart", "4.5 135.25 14.5", "Motion:[0.1d,-0.2d,0.1d]", 2, vec{4.694999998807907, 135, 14.694999998807907}, vec{0.0949999988079071, 0, 0.0949999988079071}, true},
			{"minecart", "4.5 136 14.5", "Motion:[0d,-1d,0d]", 1, vec{4.5, 135, 14.5}, vec{0, 0, 0}, true},
			{"minecart", "6.125 136.5 8.5", "NoGravity:1b,Motion:[0.8d,0.1d,0.15d]", 1, vec{6.509999990463257, 136.6, 8.65}, vec{0, 0.0949999988079071, 0.14249999821186066}, false},
			{"minecart", "6.125 135 8.5", "Motion:[0.8d,0.1d,0.15d]", 1, vec{6.509999990463257, 135.06, 8.65}, vec{0, 0.056999999284744265, 0.14249999821186066}, false},
			{"minecart", "7.5 135.625 8.5", "Motion:[0d,-0.25d,0d]", 3, vec{7.5, 135, 8.5}, vec{0, 0, 0}, true},
			{"oak_boat", "4.5 135 14.5", "", 1, vec{4.5, 135, 14.5}, vec{0, 0, 0}, true},
			{"oak_boat", "4.5 135 14.5", "Motion:[0.125d,0d,0.25d]", 2, vec{4.619999990165233, 135, 14.739999980330467}, vec{0.04499999463558213, 0, 0.08999998927116426}, true},
			{"oak_boat", "4.5 135 14.5", "NoGravity:1b,Motion:[0.125d,0d,0.25d]", 1, vec{4.574999995529652, 135, 14.649999991059303}, vec{0.07499999552965164, 0, 0.14999999105930328}, false},
			{"oak_boat", "4.5 135.25 14.5", "Motion:[0.1d,-0.2d,0.1d]", 2, vec{4.67099999332428, 135, 14.67099999332428}, vec{0.08099999570846564, 0, 0.08099999570846564}, true},
			{"oak_boat", "4.5 136 14.5", "Motion:[0d,-1d,0d]", 1, vec{4.5, 135, 14.5}, vec{0, 0, 0}, true},
			{"oak_boat", "6.125 136.5 8.5", "NoGravity:1b,Motion:[0.8d,0.1d,0.15d]", 1, vec{6.3125, 136.6, 8.634999996423721}, vec{0, 0.1, 0.13499999642372132}, false},
			{"oak_boat", "6.125 135 8.5", "Motion:[0.8d,0.1d,0.15d]", 1, vec{6.3125, 135.06, 8.589999994635582}, vec{0, 0.060000000000000005, 0.08999999463558196}, false},
			{"oak_boat", "7.5 135.625 8.5", "Motion:[0d,-0.25d,0d]", 3, vec{7.5, 135, 8.5}, vec{0, 0, 0}, true},
		} {
			arg := "summon " + row.kind + " " + row.pos + " {Tags:[DryTest],Rotation:[37f,15f]," + row.tail + "}"
			c.command(arg, "commands.summon.success")
			c.advance(row.steps)
			dryFieldsBB(t, c, arg, row.at, row.motion, 0, row.ground)
			c.command("kill "+dryBodyBB, "commands.kill.success.single")
		}
	})
}

// A small bounce loses horizontal speed twice. A larger one retains
// that speed. The fifth step also distinguishes a discarded remainder
// at a collision from ordinary motion at very low speed.
func TestVehicleContactMaterialParity(t *testing.T) {
	withContactClockBB(t, func(t *testing.T, c *combatClock) {
		type vec = [3]float64
		last := ""
		for _, tc := range []struct {
			block, kind string
			y, vy       float64
			steps       int64
			pos, motion vec
			ground      bool
		}{
			{"slime_block", "minecart", 135, 0, 1, vec{4.7, 135, 12.6}, vec{0.03303219201550294, 0.03200000047683716, 0.01651609600775147}, true},
			{"slime_block", "oak_boat", 135, 0, 1, vec{4.660000014305115, 135, 12.580000007152558}, vec{0.02642575597504884, 0.03200000047683716, 0.01321287798752442}, true},
			{"slime_block", "minecart", 135, 0, 5, vec{4.717837383688371, 135, 12.608918691844186}, vec{0.000001352998584955001, 0, 6.764992924775005e-7}, true},
			{"slime_block", "oak_boat", 135, 0, 5, vec{4.684204159071292, 135, 12.592102079535644}, vec{0.000007558616067641131, 0.03200000047683716, 0.0000037793080338205655}, true},
			{"slime_block", "minecart", 135, -0.1, 1, vec{4.7, 135, 12.6}, vec{0.2, 0.11200000166893007, 0.1}, true},
			{"slime_block", "oak_boat", 135, -0.1, 1, vec{4.660000014305115, 135, 12.580000007152558}, vec{0.16000001430511476, 0.11200000166893007, 0.08000000715255738}, true},
			{"slime_block", "minecart", 135, -1.2, 2, vec{4.8, 135.47600000739098, 12.65}, vec{0.0949999988079071, 0.45220000134706484, 0.04749999940395355}, false},
			{"slime_block", "oak_boat", 135, -1.2, 2, vec{4.788000037193299, 135.95200001478196, 12.64400001859665}, vec{0.12800002288818463, 0.9520000147819518, 0.06400001144409231}, false},
			{"slime_block", "minecart", 135.5, -0.7, 1, vec{4.7, 135, 12.6}, vec{0.2, 0.5928911653239417, 0.1}, true},
			{"slime_block", "oak_boat", 135.5, -0.7, 1, vec{4.679999995231628, 135, 12.589999997615815}, vec{0.17999999523162843, 0.6136216307652963, 0.08999999761581422}, true},
			{"soul_sand", "minecart", 134.875, -0.1, 1, vec{4.7, 134.875, 12.6}, vec{0.0800000011920929, 0, 0.04000000059604645}, true},
			{"soul_sand", "oak_boat", 134.875, -0.1, 1, vec{4.6199999928474424, 134.875, 12.559999996423722}, vec{0.04799999785423275, 0, 0.023999998927116375}, true},
			{"honey_block", "minecart", 134.9375, -0.1, 1, vec{4.7, 134.9375, 12.6}, vec{0.0800000011920929, 0, 0.04000000059604645}, true},
			{"honey_block", "oak_boat", 134.9375, -0.1, 1, vec{4.6199999928474424, 134.9375, 12.559999996423722}, vec{0.04799999785423275, 0, 0.023999998927116375}, true},
			{"white_bed", "minecart", 134.5625, -0.1, 1, vec{4.7, 134.5625, 12.6}, vec{0.2, 0.08400000333786012, 0.1}, true},
			{"white_bed", "oak_boat", 134.5625, -0.1, 1, vec{4.6199999928474424, 134.5625, 12.559999996423722}, vec{0.11999999284744263, 0.08400000333786012, 0.059999996423721315}, true},
			{"blue_ice", "minecart", 135, 0, 2, vec{4.8, 135, 12.65}, vec{0.1, 0, 0.05}, true},
			{"blue_ice", "oak_boat", 135, 0, 2, vec{4.893424213348198, 135, 12.696712106674099}, vec{0.19562420886592877, 0, 0.09781210443296438}, true},
		} {
			if last != tc.block {
				c.command("fill 0 134 4 13 134 19 "+tc.block, "commands.fill.success")
				last = tc.block
			}
			cmd := fmt.Sprintf("summon %s 4.5 %g 12.5 {Tags:[DryTest],Rotation:[37f,15f],Motion:[0.2d,%gd,0.1d]}", tc.kind, tc.y, tc.vy)
			c.command(cmd, "commands.summon.success")
			c.advance(tc.steps)
			dryFieldsBB(t, c, tc.block+" "+cmd, tc.pos, tc.motion, 0, tc.ground)
			c.command("kill "+dryBodyBB, "commands.kill.success.single")
		}
	})
}
