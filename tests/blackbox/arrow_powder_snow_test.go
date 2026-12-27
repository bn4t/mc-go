//go:build blackbox

package blackbox

import (
	"fmt"
	"strings"
	"testing"

	"mc-go/internal/server"
)

// A shaft can clear the snow before the server reports its first
// frozen tick. Inspect the whole flight, including the first dry
// frame, and require every packed velocity before its metadata.
func TestArrowPowderSnowParity(t *testing.T) {
	withWindCoverServers(t, func(t *testing.T, d *respawnBlockDriver) {
		d.require("tp @s 4.5 132 4.5", "commands.teleport.success.location.single")
		c := &combatClock{t: t, peer: d.client, age: d.frozenAge, extra: []int32{server.IDPlayEntityMotion, server.IDPlayEntityMetadata}}
		c.advance(10)
		trials := []struct {
			x, y, z, speed              float64
			width, depth, first, second int
			motion1, motion2            string
			all                         bool
		}{
			{6.5, 136.5, 8.5, 4, 1, 1, 1, 1, "Md4fa7ffefccb01", "", true},
			{6.5, 136.5, 9.24, 4, 1, 1, 1, 1, "Md4fa7ffefccb01", "", false},
			{6.5, 136.5, 9.25, 4, 1, 1, 0, 0, "", "", true},
			{6.5, 136.5, 8.5, 2, 1, 1, 1, 2, "Md2fa7ffef997", "Mc2f57ffef343", true},
			{8.5, 136.5, 8.5, .125, 1, 1, 1, 2, "M513f7ffef332", "Mb13e7ffee686", true},
			{6.5, 136.5, 8.5, 1.25, 1, 1, 0, 1, "", "M9a397ffef343", false},
			{6.5, 136.5, 8.5, 1.26, 1, 1, 1, 2, "M4a3f7ffef997", "M1a3c7ffef343", false},
			{6.5, 136.5, 8.5, 1.5, 1, 1, 1, 2, "M1a7c7ffef997", "M52787ffef343", false},
			{6.5, 135.75, 8.5, 4, 1, 1, 1, 1, "Md4fa7ffefccb01", "", true},
			{6.5, 135.5, 8.5, 4, 1, 1, 0, 0, "", "", true},
			{6.5, 137, 8.5, 4, 1, 1, 0, 0, "", "", false},
			{6.5, 136.5, 8.5, 8, 1, 1, 1, 1, "Md4fa7ffefe6702", "", true},
			{6.5, 136.5, 9.249999, 4, 1, 1, 0, 0, "", "", false},
			{6.5, 136.5, 9.24999, 4, 1, 1, 1, 1, "Md4fa7ffefccb01", "", false},
			{6.5, 136.5, 9.24995, 4, 1, 1, 1, 1, "Md4fa7ffefccb01", "", false},
			{6.5, 136.5, 9.24999001, 4, 1, 1, 0, 0, "", "", false},
			{6.5, 136.5, 9.2499901, 4, 1, 1, 0, 0, "", "", false},
			{6.5, 136.5, 9.249991, 4, 1, 1, 0, 0, "", "", false},
			{6.5, 136.5, 7.75001, 4, 1, 1, 1, 1, "Md4fa7ffefccb01", "", false},
			{6.5, 136.5, 7.750009, 4, 1, 1, 0, 0, "", "", false},
			{6.5, 136.5, 7.750011, 4, 1, 1, 1, 1, "Md4fa7ffefccb01", "", false},
			{6.5, 136.5, 8.5, 1.25001, 1, 1, 1, 2, "Mc23c7ffef997", "M9a397ffef343", false},
			{6.5, 136.5, 8.5, 1.250009, 1, 1, 0, 1, "", "M9a397ffef343", false},
			{6.5, 136.5, 8.5, 1.250011, 1, 1, 1, 2, "Mc23c7ffef997", "M9a397ffef343", false},
			{6.5, 136.5, 8.5, 4, 5, 1, 3, 6, "Md4fa7ffefccb01", "Mc4f57ffef99f01", true},
			{6.5, 136.5, 8.5, 8, 5, 1, 5, 5, "Md4fa7ffefe6702", "", false},
			{6.5, 136.5, 8.5, 10, 5, 1, 5, 5, "Md6fa7ffefeb702", "", false},
			{8.5, 136.5, 8.5, 4, 5, 1, 5, 6, "Md4fa7ffefccb01", "Mc4f57ffef99f01", true},
			{8.5, 136.5, 8.5, 1, 5, 1, 2, 4, "Md1fa7ffef333", "Mc1f57ffee687", false},
			{8.5, 136.5, 8.5, 0, 5, 1, 1, 2, "Mf9ff7ffef331", "Mf9ff7ffee685", false},
			{6.5, 136.5, 9, 4, 5, 2, 3, 6, "Md4fa7ffefccb01", "Mc4f57ffef99f01", true},
			{6.5, 136.5, 9, 1.5, 5, 2, 1, 3, "M1a7c7ffef997", "M52787ffef343", false},
			{6.5, 136.5, 9, 2, 5, 2, 1, 4, "Md2fa7ffef997", "Mc2f57ffef343", false},
		}
		for _, kind := range []string{"arrow", "spectral_arrow", "trident"} {
			for i, l := range trials {
				if kind != "arrow" && !l.all {
					continue
				}
				label := fmt.Sprintf("%s through snow %d", kind, i)
				fill := fmt.Sprintf("fill 8 136 8 %d 136 %d ", 7+l.width, 7+l.depth)
				c.command(fill+"powder_snow", "commands.fill.success")
				pos, v := [3]float64{l.x, l.y, l.z}, [3]float64{l.speed, 0, 0}
				check := fireTestArrow(t, c, label, kind, pos, v, "")
				var updates []string
				for tick := 1; tick <= 3; tick++ {
					if tick == 3 {
						c.command(fill+"air", "commands.fill.success")
					}
					c.advance(1)
					m := readTestArrow(t, c)
					for j := range v {
						pos[j] += v[j]
						v[j] *= float64(float32(.99))
					}
					v[1] -= .05
					checkArrowTravel(t, label, tick, m, pos, v)
					count, motion := l.second, ""
					if tick == 1 {
						count, motion = l.first, l.motion1
					} else if tick == 2 {
						motion = l.motion2
					}
					var frozen any
					if count != 0 {
						frozen = float64(count)
					}
					if m["TicksFrozen"] != frozen || m["inGround"] != float64(0) || m["shake"] != float64(0) || m["inBlockState"] != nil {
						t.Fatalf("%s tick %d expected %d frozen ticks in flight, got %v", label, tick, count, m)
					}
					if motion != "" {
						updates = append(updates, motion, fmt.Sprintf("D0701%02xff", count))
					}
					check(tick, updates, tick == 3)
				}
				c.observe = nil
				c.command("kill "+edgeArrowSelector, "commands.kill.success.single")
			}
		}
	})
}

// Consider the two horizontal directions separately, include paths
// through three axes, and pin the shared update on a wall hit.
func TestArrowPowderPathParity(t *testing.T) {
	withWindCoverServers(t, func(t *testing.T, d *respawnBlockDriver) {
		d.require("tp @s 4.5 132 4.5", "commands.teleport.success.location.single")
		c := &combatClock{t: t, peer: d.client, age: d.frozenAge, extra: []int32{server.IDPlayEntityMotion, server.IDPlayEntityMetadata}}
		c.advance(10)
		// Let the downward shot clear the driver's landing platform.
		c.command("fill 8 120 8 8 131 8 air", "commands.fill.success")
		type vec = [3]float64
		trials := []struct {
			pos, v            vec
			start             int
			wall, wide        bool
			first, second     int
			pairing, one, two string
		}{
			{vec{6.5, 136.5, 8.5}, vec{4, 0, 0}, 139, false, false, 140, 140, "D07018b01ff D07018b01ff", "Md4fa7ffefccb01 D07018c01ff", ""},
			{vec{6.5, 136.5, 8.5}, vec{4, 0, 0}, 140, false, false, 140, 140, "D07018c01ff D07018c01ff", "", ""},
			{vec{6.5, 136.5, 8.5}, vec{4, 0, 0}, 150, false, false, 140, 140, "D07019601ff D07019601ff", "Md4fa7ffefccb01 D07018c01ff", ""},
			{vec{6.5, 136.5, 8.5}, vec{4, 0, 0}, -1, false, false, 2, 3, "D0701ffffffff0fff D0701ffffffff0fff", "Md4fa7ffefccb01 D070102ff", "Mc4f57ffef99f01 D070103ff"},
			{vec{6.5, 136.5, 8.5}, vec{4, 0, 0}, 0, true, false, 1, 2, "", "M00 D0701010a0801ff", "D070102ff"},
			{vec{6.5, 136.5, 8.5}, vec{2.75, 0, 0}, 0, true, false, 1, 2, "", "M00 D0701010a0801ff", "D070102ff"},
			{vec{8.5, 136.5, 8.5}, vec{4, 0, 0}, 0, true, false, 1, 2, "", "M00 D0701010a0801ff", "D070102ff"},
			{vec{6.5, 136.5, 6.5}, vec{4, 0, 4}, 0, false, false, 3, 4, "", "Md4fafeb4fccb01 D070103ff", "Mc4f5fd70f99f01 D070104ff"},
			{vec{6.5, 136.5, 6.75}, vec{4, 0, 4}, 0, false, false, 3, 4, "", "Md4fafeb4fccb01 D070103ff", "Mc4f5fd70f99f01 D070104ff"},
			{vec{6.5, 136.5, 6}, vec{4, 0, 4}, 0, false, false, 5, 6, "", "Md4fafeb4fccb01 D070105ff", "Mc4f5fd70f99f01 D070106ff"},
			{vec{6.5, 136.5, 5}, vec{4, 0, 4}, 0, false, false, 3, 4, "", "Md4fafeb4fccb01 D070103ff", "Mc4f5fd70f99f01 D070104ff"},
			{vec{6.5, 136.5, 8.5}, vec{4, 2, 0}, 0, false, false, 0, 0, "", "", ""},
			{vec{8.5, 133, 8.5}, vec{0, 5, 0}, 0, false, false, 1, 1, "", "Mfdff7ffffad901 D070101ff", ""},
			{vec{8.5, 140, 8.5}, vec{0, -5, 0}, 0, false, false, 1, 1, "", "D070101ff", ""},
			{vec{12.5, 136.5, 8.5}, vec{-6, 0, 0}, 0, false, false, 3, 3, "", "M26057ffefdd801 D070103ff", ""},
			{vec{12.5, 136.5, 12.5}, vec{-6, 0, -6}, 0, false, false, 5, 5, "", "M26050148fdd801 D070105ff", ""},
			{vec{12.5, 136.5, 12.25}, vec{-6, 0, -6}, 0, false, false, 3, 3, "", "M26050148fdd801 D070103ff", ""},
			{vec{6.5, 136.5, 6.51}, vec{6, 0, 6}, 0, false, false, 3, 3, "", "Md6fafeb4fddb01 D070103ff", ""},
			{vec{6.5, 136.5, 6.99}, vec{6, 0, 6}, 0, false, false, 3, 3, "", "Md6fafeb4fddb01 D070103ff", ""},
			{vec{6.5, 136.5, 7}, vec{6, 0, 6}, 0, false, false, 5, 5, "", "Md6fafeb4fddb01 D070105ff", ""},
			{vec{6.5, 136.5, 7.1}, vec{6, 0, 6}, 0, false, false, 5, 5, "", "Md6fafeb4fddb01 D070105ff", ""},
			{vec{6.5, 136.5, 5.51}, vec{6, 0, 6}, 0, false, false, 3, 3, "", "Md6fafeb4fddb01 D070103ff", ""},
			{vec{6.5, 136.5, 12.5}, vec{6, 0, -6}, 0, false, false, 3, 3, "", "Md6fa0148fddb01 D070103ff", ""},
			{vec{12.5, 136.5, 6.5}, vec{-6, 0, 6}, 0, false, false, 5, 5, "", "M2605feb4fdd801 D070105ff", ""},
			{vec{12.5, 136.5, 12.5}, vec{-6, 0, -6}, 0, false, false, 5, 5, "", "M26050148fdd801 D070105ff", ""},
			{vec{6.5, 136.5, 6.5}, vec{6, 0, 3}, 0, false, false, 1, 1, "", "Md6fabf5afddb01 D070101ff", ""},
			{vec{6.5, 136.5, 6.5}, vec{6, 0, 4}, 0, false, false, 3, 3, "", "Md6fad478fddb01 D070103ff", ""},
			{vec{6.5, 136.5, 6.5}, vec{6, 0, 5}, 0, false, false, 4, 4, "", "Md6fae996fddb01 D070104ff", ""},
			{vec{6.5, 136.5, 6.5}, vec{4, 0, 6}, 0, false, false, 3, 3, "", "Me651feb4fddb01 D070103ff", ""},
			{vec{6.5, 134, 6.5}, vec{6, 5, 6}, 0, false, false, 2, 2, "", "Md6fafeb5d10b01 D070102ff", ""},
			{vec{6.5, 135, 6.5}, vec{6, 2, 4}, 0, false, false, 3, 3, "", "Md6fad479525701 D070103ff", ""},
			{vec{6.5, 137.5, 6.5}, vec{6, -2, 4}, 0, false, false, 3, 3, "", "Md6fad478a96301 D070103ff", ""},
			{vec{7.99, 136.5, 10.2}, vec{3, 0, -3}, 0, false, false, 3, 3, "", "Md3fa0148fbbb D070103ff", ""},
			{vec{7.75, 136.5, 8.1}, vec{0.4, 0, 0.4}, 0, false, false, 1, 3, "", "Mb9cab2aef332 D070101ff", "Mb1c8b22ce686 D070103ff"},
			{vec{9.6, 136.5, 10.9}, vec{1.3, 0, -1.3}, 0, false, false, 3, 4, "", "M6a492da2f997 D070103ff", "M22462e74f343 D070104ff"},
			{vec{6.5, 136.5, 6.5}, vec{10, 0, 10}, 0, false, true, 10, 11, "", "Md6fafeb4feb702 D07010aff", "Mc6f5fd70fd7302 D07010bff"},
			{vec{6.5, 136.5, 6.25}, vec{10, 0, 10}, 0, false, true, 17, 18, "", "Md6fafeb4feb702 D070111ff", "Mc6f5fd70fd7302 D070112ff"},
			{vec{6.5, 136.5, 6.5}, vec{10, 10, 10}, 0, false, true, 6, 7, "", "Md6fafeb5fc2302 D070106ff", "Mc6f5fd71f85702 D070107ff"},
			{vec{6.5, 136.5, 6.5}, vec{10, 0, 6}, 0, false, true, 13, 14, "", "Md6facc06feb702 D07010dff", "Mc6f5cb42fd7302 D07010eff"},
			{vec{6.5, 136.5, 6.5}, vec{10, 0, 5}, 0, false, true, 11, 12, "", "Md6fabf5afeb702 D07010bff", "Mc6f5beb6fd7302 D07010cff"},
			{vec{6.5, 136.5, 6.5}, vec{10, 0, 0}, 0, false, true, 11, 12, "", "Md6fa7ffefeb702 D07010bff", "Mc6f57ffefd7302 D07010cff"},
			{vec{6.5, 136.5, 6.5}, vec{0, 0, 0}, 0, false, true, 1, 2, "", "Mf9ff7ffef331 D070101ff", "Mf9ff7ffee685 D070102ff"},
		}
		for i, l := range trials {
			label := fmt.Sprintf("snow path %d", i)
			fill := "fill 8 136 8 10 136 10 "
			if l.wide {
				fill = "fill 6 135 6 16 146 16 "
			}
			c.command(fill+"powder_snow", "commands.fill.success")
			if l.wall {
				c.command("setblock 9 136 8 stone", "commands.setblock.success")
			}
			pos, v := l.pos, l.v
			check := fireTestArrow(t, c, label, "arrow", pos, v, fmt.Sprintf(",TicksFrozen:%d", l.start))
			var updates []string
			for tick := 0; tick <= 3; tick++ {
				if tick == 3 {
					c.command(fill+"air replace powder_snow", "commands.fill.success")
				}
				if tick > 0 {
					c.advance(1)
					if l.wall {
						pos[0], v = 8.949999999254942, vec{}
					} else {
						for j := range v {
							pos[j] += v[j]
							v[j] *= float64(float32(.99))
						}
						v[1] -= .05
					}
				}
				m := readTestArrow(t, c)
				checkArrowTravel(t, label, tick, m, pos, v)
				count := [4]int{l.start, l.first, l.second, l.second}[tick]
				var frozen any
				if count > 0 {
					frozen = float64(count)
				}
				ground := float64(0)
				if tick > 0 && l.wall {
					ground = 1
				}
				if m["TicksFrozen"] != frozen || m["inGround"] != ground {
					t.Fatalf("%s tick %d expected frozen %v ground %g, got %v", label, tick, frozen, ground, m)
				}
				if tick < 3 {
					updates = append(updates, strings.Fields([3]string{l.pairing, l.one, l.two}[tick])...)
				}
				check(tick, updates, tick == 3)
			}
			c.observe = nil
			c.command("kill "+edgeArrowSelector, "commands.kill.success.single")
			if l.wall {
				c.command("setblock 9 136 8 air", "commands.setblock.success")
			}
		}
	})
}
