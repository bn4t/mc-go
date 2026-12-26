//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Loading starts with a dirty flags byte even if the final value is
// the default. Later changes publish only the byte that changed.
func TestBatFlagsParity(t *testing.T) {
	var records []any
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		const clock = "batClock"
		d.command("scoreboard objectives add "+clock+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		d.waitForPlayerClock(clock)
		var id int32
		var updates []string
		d.observe = func(f conformance.Packet) {
			r := protocol.NewPacketReader(f.Data)
			switch f.ID {
			case server.IDPlaySpawnEntity:
				n, a := r.VarInt()
				_, b := r.UUID()
				typ, c := r.VarInt()
				if a != nil || b != nil || c != nil || typ != mustEType(t, "bat") || n <= 0 || id != 0 {
					t.Fatalf("unexpected add %x", f.Data)
				}
				id = n
			case server.IDPlayEntityMetadata:
				n, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				if n != id || id == 0 {
					return
				}
				data, _ := r.Read(r.Remaining())
				updates = append(updates, fmt.Sprintf("%x", data))
			}
		}
		read := func(sel string, value int8, want ...string) {
			t.Helper()
			d.waitPlayerFrames(clock, 2)
			relData(t, d, "data get entity "+sel+" BatFlags", fmt.Sprintf("%db", value))
			if id == 0 || !slices.Equal(updates, want) {
				t.Fatalf("%s id %d metadata %v want %v", sel, id, updates, want)
			}
			updates = nil
		}
		for i, tc := range []struct {
			input string
			value int8
		}{
			{"", 0},
			{"0b", 0},
			{"1b", 1},
			{"2b", 2},
			{"3b", 3},
			{"127b", 127},
			{"-1b", -1},
			{"-128b", -128},
			{"257", 1},
			{"-2.1d", -3},
			{"0.9f", 0},
			{"2.8d", 2},
			{"'1'", 0},
			{"{}", 0},
			{"[I;1]", 0},
			{"true", 1},
			{"false", 0},
			{"9223372036854775807L", -1},
		} {
			id = 0
			tag := fmt.Sprintf("B%d", i)
			sel := "@e[tag=" + tag + ",limit=1]"
			extra := ""
			if tc.input != "" {
				extra = ",BatFlags:" + tc.input
			}
			relReplies(t, d, fmt.Sprintf("summon bat 7 -59 8 {Tags:[%s],UUID:[I;24,331,27,%d],NoGravity:1b,NoAI:1b%s}", tag, i, extra), "commands.summon.success")
			vals := relReplies(t, d, "data get entity "+sel, "commands.data.entity.query")[0]
			if len(vals) != 2 {
				t.Fatalf("%s full reply %v", tag, vals)
			}
			if strings.HasSuffix(t.Name(), "/vanilla") {
				records = append(records, vals[1])
			} else if i >= len(records) {
				t.Fatal("no official record")
			} else if !reflect.DeepEqual(records[i], vals[1]) {
				t.Errorf("%s got %s want %s", tag, mobKBComponentTextBB(vals[1]), mobKBComponentTextBB(records[i]))
			}
			const base = "050801090340c000000f0001"
			dirty := fmt.Sprintf("%s1000%02xff", base, byte(tc.value))
			spawn := dirty
			if tc.value == 0 {
				spawn = base + "ff"
			}
			read(sel, tc.value, spawn, dirty)
			change := "data modify entity " + sel + " BatFlags set value 3b"
			if tc.value == 3 {
				relReplies(t, d, change, "commands.data.merge.failed")
				read(sel, 3)
			} else {
				relReplies(t, d, change, "commands.data.entity.modified")
				read(sel, 3, "100003ff")
			}
			relReplies(t, d, "data remove entity "+sel+" BatFlags", "commands.data.entity.modified")
			read(sel, 0, "100000ff")
		}
		id = 0
		relReplies(t, d, "summon bat 8 -59 9", "commands.summon.success")
		read("@e[type=bat,x=8.5,y=-59,z=9.5,distance=..0.01,limit=1]", 0, "090340c00000ff", "090340c00000100000ff")
	})
}

// NoAI disables ordinary travel. The resting attachment and vertical
// velocity decay still run, including on a bat with NoGravity.
func TestBatRestDamageParity(t *testing.T) {
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		d.waitForEntityTicks([2]int32{0, 0})
		const clock = "batRest"
		d.command("scoreboard objectives add "+clock+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		d.waitForPlayerClock(clock)
		for i, tc := range []struct {
			flags         int8
			extra, update string
		}{
			{1, "", "090340a00000100000ff"},
			{2, "", "090340a00000ff"},
			{3, ",NoGravity:1b", "090340a00000100002ff"},
			{0, ",NoGravity:1b", "090340a00000ff"},
			{-1, ",Invulnerable:1b", ""},
			{7, ",NoGravity:1b", "090340a00000100006ff"},
		} {
			var id int32
			var changes []string
			d.observe = func(f conformance.Packet) {
				r := protocol.NewPacketReader(f.Data)
				switch f.ID {
				case server.IDPlaySpawnEntity:
					n, a := r.VarInt()
					_, b := r.UUID()
					typ, c := r.VarInt()
					if a != nil || b != nil || c != nil {
						t.Fatalf("bad spawn %x", f.Data)
					}
					if typ == mustEType(t, "bat") {
						if id != 0 || n <= 0 {
							t.Fatalf("bad bat id %d", n)
						}
						id = n
					}
				case server.IDPlayEntityMetadata:
					n, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if n != id || id == 0 {
						return
					}
					body, _ := r.Read(r.Remaining())
					changes = append(changes, fmt.Sprintf("%x", body))
				}
			}
			tag := fmt.Sprintf("Rest%d", i)
			x := 1.5 + float64(i)*2
			sel := "@e[tag=" + tag + ",limit=1]"
			get := "data get entity " + sel + " "
			relReplies(t, d, fmt.Sprintf("summon bat %.1f -53.65 14.5 {Tags:[%s],Motion:[0.125d,0.25d,0.125d],NoAI:1b,BatFlags:%db%s}", x, tag, tc.flags, tc.extra), "commands.summon.success")
			flags := tc.flags
			for tick := 0; tick <= 4; tick++ {
				if tick > 0 {
					d.advance(1)
				}
				y := "-53.65"
				motion := fmt.Sprintf("[0.125d,%sd,0.125d]", []string{"0.25", "0.15", "0.09", "0.054", "0.0324"}[tick])
				if tick > 0 && tc.flags&1 != 0 {
					y = "-53.89999997615814"
					motion = "[0.0d,0.0d,0.0d]"
				}
				relData(t, d, get+"Pos", fmt.Sprintf("[%.1fd,%sd,14.5d]", x, y))
				relData(t, d, get+"Motion", motion)
				relData(t, d, get+"BatFlags", fmt.Sprintf("%db", flags))
				if tick == 2 {
					if id == 0 || len(changes) != 2 {
						t.Fatalf("%s initial metadata id %d %v", tag, id, changes)
					}
					changes = nil
					result, health := "commands.damage.success", "5.0f"
					if tc.update == "" {
						result, health = "commands.damage.invulnerable", "6.0f"
					} else {
						flags &^= 1
					}
					relReplies(t, d, "damage "+sel+" 1 minecraft:generic", result)
					relData(t, d, get+"BatFlags", fmt.Sprintf("%db", flags))
					relData(t, d, get+"Health", health)
				}
			}
			d.waitPlayerFrames(clock, 2)
			var want []string
			if tc.update != "" {
				want = []string{tc.update}
			}
			if !slices.Equal(changes, want) {
				t.Fatalf("%s damage metadata %v want %v", tag, changes, want)
			}
			changes = nil
			relReplies(t, d, "kill "+sel, "commands.kill.success.single")
			d.waitPlayerFrames(clock, 3)
			death := "061407090300000000"
			if flags&1 != 0 {
				death += fmt.Sprintf("1000%02x", byte(flags)&^1)
			}
			if !slices.Equal(changes, []string{death + "ff"}) {
				t.Fatalf("%s death metadata %v want %sff", tag, changes, death)
			}
		}
	})
}
