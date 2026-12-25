package blackbox

import (
	"fmt"
	"reflect"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestDroppedStackVelocityParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{"gamemode": "creative", "view-distance": "4", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("Launch")}, func(s *server.Server) { s.GameMode = server.GameModeCreative; s.ViewDistance = 4 })
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			c := &combatClock{t: t, peer: openChatTestPeer(t, host.addr, "Launch")}
			c.freezeAt(4, 4.5, -50, 4.5, map[[2]int32]bool{{0, 0}: true})
			c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			c.waitForEntityTicks([2]int32{0, 0})
			c.command("scoreboard objectives add DropClock minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			// The saved components and the packed LpVec3 bytes are separate
			// observations. The payload can round a nonzero component to zero.
			cases := []struct {
				input  string
				motion [3]float64
				wire   string
			}{
				{`[0d,0d,0d]`, [3]float64{0, 0, 0}, "00"},
				{`[0d,0.30000001192093d,0d]`, [3]float64{0, 0.30000001192093, 0}, "f9ff7fff4cc9"},
				{`[0.123456789d,-0.000081d,-0.092521d]`, [3]float64{0.123456789, -8.1e-05, -0.092521}, "313f7426fffa"},
				{`[-0.92499d,0.25d,-0.45d]`, [3]float64{-0.92499, 0.25, -0.45}, "692646673ffc"},
				{`[0.76d,1.5d,2.1d]`, [3]float64{0.76, 1.5, 2.1}, "ab81d9977ffe"},
				{`[3d,-3d,0d]`, [3]float64{3, -3, 0}, "f3ff7ffe0003"},
				{`[0.4d,3.99997d,-4d]`, [3]float64{0.4, 3.99997, -4}, "2c330001fffa01"},
				{`[5d,7.77d,-10d]`, [3]float64{5, 7.77, -10}, "feff0001c6e602"},
				{`[10.1d,-10.0001d,0.25d]`, [3]float64{0, 0, 0.25}, "f9ff9ffefffd"},
				{`[0.00003051d,0d,0d]`, [3]float64{3.051e-05, 0, 0}, "00"},
				{`[0.00003052d,0d,0d]`, [3]float64{3.052e-05, 0, 0}, "01007ffefffe"},
				{`[0.00006875d,-0.00006875d,0.00006875d]`, [3]float64{6.875e-05, -6.875e-05, 6.875e-05}, "01008000fffa"},
				{`[0.3d,0.899999999d,1.0000000001d]`, [3]float64{0.3, 0.899999999, 1.0000000001}, "c24cbfff732e"},
				{`[4.1d,0d,0d]`, [3]float64{4.1, 0, 0}, "cda37ffeffff01"},
				{`[-2.33334d,-2.5d,1.41d]`, [3]float64{-2.33334, -2.5, 1.41}, "cb71bc262aa8"},
				{`[-1.25d,0.00185d,1.8d]`, [3]float64{-1.25, 0.00185, 1.8}, "02c0f3310038"},
				{`[2]`, [3]float64{0, 0, 0}, "00"},
				{`[2,3]`, [3]float64{0, 0, 0}, "00"},
				{`[1,2,3]`, [3]float64{1, 2, 3}, "a3aafffdaaa6"},
				{`[1d,-2d,3d,4d]`, [3]float64{1, -2, 3}, "a3aafffc5556"},
				{`[1f,-2f,3f]`, [3]float64{1, -2, 3}, "a3aafffc5556"},
				{`[1b,-2b,3b]`, [3]float64{1, -2, 3}, "a3aafffc5556"},
				{`[1s,-2s,3s]`, [3]float64{1, -2, 3}, "a3aafffc5556"},
				{`[1L,-2L,3L]`, [3]float64{1, -2, 3}, "a3aafffc5556"},
				{`[1d,2b,-3f]`, [3]float64{1, 2, -3}, "a3aa0001aaa6"},
				{`["1","2","3"]`, [3]float64{0, 0, 0}, "00"},
				{`[I;1,2,3]`, [3]float64{1, 2, 3}, "a3aafffdaaa6"},
				{`{x:1,y:2,z:3}`, [3]float64{0, 0, 0}, "00"},
				{`[10d,-10.000001d,10.00001d]`, [3]float64{10, 0, 0}, "f6ff7ffeffff02"},
				{`[.1d,.3d]`, [3]float64{0, 0, 0}, "00"},
				{`[]`, [3]float64{0, 0, 0}, "00"},
				{`[.3d,-.8d,1d]`, [3]float64{0.3, -0.8, 1}, "9199fffc3336"},
				{`[1,"abc",3]`, [3]float64{0, 0, 0}, "00"},
				{`[{},1,3]`, [3]float64{0, 0, 0}, "00"},
				{`[1,2,3,{}]`, [3]float64{1, 2, 3}, "a3aafffdaaa6"},
				{`[1b,2b,3L]`, [3]float64{1, 2, 3}, "a3aafffdaaa6"},
				{`[B;-5b,1b,4b]`, [3]float64{-5, 1, 4}, "0500e663333001"},
				{`[L;1L,2L,3L]`, [3]float64{1, 2, 3}, "a3aafffdaaa6"},
				{`[0.5f,-0.1f,2.3f]`, [3]float64{0.5, -0.10000000149011612, 2.299999952316284}, "5355e21ef776"},
				{`[1,2,3,4,5]`, [3]float64{1, 2, 3}, "a3aafffdaaa6"},
				{`[1.0f,2d,{}]`, [3]float64{0, 0, 0}, "00"},
				{`[1d,2d,-3.5f]`, [3]float64{1, 2, -3.5}, "fc7f10017ffe01"},
				{`[1e100d,2e-7d,1.5d]`, [3]float64{0, 2e-07, 1.5}, "faffdffcfffd"},
				{`[10.0d,-10.0d,0.0d]`, [3]float64{10, -10, 0}, "f6ff7ffe000302"},
			}
			at := map[[3]float64]int{}
			ids := map[int32]bool{}
			item, _ := server.EntityTypeID("item")
			c.observe = func(p conformance.Packet) {
				if p.ID != server.IDPlaySpawnEntity {
					return
				}
				r := protocol.NewPacketReader(p.Data)
				id, a := r.VarInt()
				uuid, b := r.UUID()
				ty, d := r.VarInt()
				x, ex := r.Double()
				y, ey := r.Double()
				z, ez := r.Double()
				pos := [3]float64{x, y, z}
				i, ok := at[pos]
				if a != nil || id <= 0 || ids[id] || b != nil || uuid == [16]byte{} || d != nil || ty != item || ex != nil || ey != nil || ez != nil || !ok {
					t.Fatalf("unexpected spawn id %d type %d at %v", id, ty, pos)
				}
				ids[id] = true
				delete(at, pos)
				start := len(p.Data) - r.Remaining()
				if _, _, _, valid := decodeLpVec3(r); !valid {
					t.Fatalf("case %d short vector", i)
				}
				wire := fmt.Sprintf("%x", p.Data[start:len(p.Data)-r.Remaining()])
				pitch, ep := r.Byte()
				yaw, ea := r.Byte()
				head, eh := r.Byte()
				data, ed := r.VarInt()
				if wire != cases[i].wire || ep != nil || ea != nil || eh != nil || ed != nil || pitch != 0 || yaw != 0 || head != 0 || data != 0 || r.Remaining() != 0 {
					t.Fatalf("case %d %s velocity %s want %s, spawn %x", i, cases[i].input, wire, cases[i].wire, p.Data)
				}
			}
			check := func(i int, want [3]float64) {
				t.Helper()
				tag := fmt.Sprintf("vel%d", i)
				args := c.command("data get entity @e[tag="+tag+",limit=1]", "commands.data.entity.query")
				if len(args) != 2 {
					t.Fatalf("missing %s", tag)
				}
				reader := snbtReader{s: mobKBComponentTextBB(args[1])}
				row, _ := reader.value().(map[string]any)
				if reader.truncated || !reflect.DeepEqual(row["Motion"], []any{want[0], want[1], want[2]}) || row["PickupDelay"] != float64(32767) || row["Age"] != float64(0) {
					t.Fatalf("case %d %s got %v want %v age %v delay %v", i, cases[i].input, row["Motion"], want, row["Age"], row["PickupDelay"])
				}
			}
			for i, v := range cases {
				x, z := float64(1+i%11)+.5, float64(5+i/11*2)+.5
				at[[3]float64{x, -55, z}] = i
				c.command(fmt.Sprintf(`summon item %.1f -55 %.1f {Tags:["vel%d"],NoGravity:1b,PickupDelay:32767s,Motion:%s,Item:{id:"minecraft:stone",count:1}}`, x, z, i, v.input), "commands.summon.success")
				check(i, v.motion)
				if i < 16 {
					continue
				}
				merge := func(s string) {
					c.command(fmt.Sprintf("data merge entity @e[tag=vel%d,limit=1] {Motion:%s}", i, s), "commands.data.entity.modified")
				}
				merge("[.37d,.5d,1.1d]")
				check(i, [3]float64{.37, .5, 1.1})
				merge(v.input)
				check(i, v.motion)
			}
			c.waitPlayerFrames("DropClock", 3)
			if len(at) > 0 || len(ids) != len(cases) {
				t.Fatalf("missing spawns %v, observed %d", at, len(ids))
			}
		})
	}
}
