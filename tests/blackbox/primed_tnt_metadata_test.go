//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Each charge is identified by the spawn packet, then followed through
// pairing, the frozen tracker, live edits and six individual steps.
// Compare packet order per charge, independent of the other trackers.
func TestPrimedTNTTrackerParity(t *testing.T) {
	withEffectiveSpawnServers(t, func(t *testing.T, addr, dir string, save func() error) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
		defer cancel()
		p := compactSaveOpen(t, ctx, addr, 776, effectiveDriverName)
		defer p.Close()
		d := newRespawnBlockDriver(t, ctx, p)
		d.enter("minecraft:overworld")
		d.require("gamerule tnt_explodes true", "commands.gamerule.set")
		cases := []string{
			"",
			"fuse:42",
			"NoGravity:1b,Silent:1b,fuse:50,block_state:{Name:\"minecraft:oak_log\",Properties:{axis:\"x\"}}",
			"NoGravity:1b,fuse:3,explosion_power:0f,block_state:{Name:\"minecraft:air\"},Motion:[0.125d,0d,-0.25d]",
			"NoGravity:1b,fuse:44,CustomName:\"Quartz\",CustomNameVisible:1b",
			"NoGravity:1b,fuse:61,block_state:{Name:\"minecraft:tnt\",Properties:{unstable:\"true\"}}",
			"NoGravity:1b,Silent:1b",
			"fuse:40,explosion_power:1.5f,Motion:[0.25d,-0.2d,0d]",
		}
		ids := map[int32]int{}
		var seen [8][]string
		var firstPosition [8]bool
		height := func(i int) float64 {
			if i == 7 {
				return 132
			}
			return 135
		}
		var events []string
		record := func(i int, message string) {
			if i < 0 || i >= len(seen) {
				t.Fatal("unexpected charge", i)
			}
			seen[i] = append(seen[i], message)
		}
		read := func(c string, i int) []any {
			t.Helper()
			ps := capturePlayCommand(t, p, c, server.IDPlaySpawnEntity, server.IDPlayEntityMetadata, server.IDPlayEntityMotion,
				server.IDPlayRemoveEntity, server.IDPlayEntityTeleportCB, 0x24, server.IDPlayEntityUpdatePos, 0x36, 0x37)
			for _, q := range ps {
				r := protocol.NewPacketReader(q.Data)
				switch q.ID {
				case server.IDPlaySystemChatCB:
					continue
				case 0x24:
					b := decodeExplode(t, q.Data)
					events = append(events, fmt.Sprintf("blast %g %g %g %g", b.x, b.y, b.z, b.radius))
					continue
				}
				id, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				switch q.ID {
				case server.IDPlaySpawnEntity:
					if _, err := r.UUID(); err != nil {
						t.Fatal(err)
					}
					typ, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					want, _ := server.EntityTypeID("tnt")
					if want != typ {
						continue
					}
					if _, known := ids[id]; known || i < 0 {
						t.Fatalf("unexpected pairing %d during %s", id, c)
					}
					x, _ := r.Double()
					y, _ := r.Double()
					z, err := r.Double()
					if err != nil || x != 5.5+float64(i) || y != height(i) || z != 9.5 {
						t.Fatalf("charge %d paired at %g %g %g (%v)", i, x, y, z, err)
					}
					ids[id] = i
					record(i, "add")
				case server.IDPlayRemoveEntity:
					for j := int32(0); j < id; j++ {
						n, err := r.VarInt()
						if err != nil {
							t.Fatal(err)
						}
						if ix, ok := ids[n]; ok {
							record(ix, "remove")
							events = append(events, fmt.Sprintf("remove %d", ix))
						}
					}
				default:
					ix, ok := ids[id]
					if !ok {
						continue
					}
					rest, err := r.Read(r.Remaining())
					if err != nil {
						t.Fatal(err)
					}
					// The periodic 60-frame refresh can add a zero delta at any
					// settled boundary. Keep the first refresh and all real movement.
					val := fmt.Sprintf("%x=%x", q.ID, rest)
					if q.ID == server.IDPlayEntityUpdatePos && (val == "35=00000000000000" || val == "35=00000000000001") && firstPosition[ix] {
						continue
					}
					if q.ID == server.IDPlayEntityUpdatePos {
						firstPosition[ix] = true
					}
					record(ix, val)
				}
			}
			key := "commands.data.entity.modified"
			switch {
			case i >= 0:
				key = "commands.summon.success"
			case c == "time query gametime":
				key = "commands.time.query.gametime"
			case c == "tick step 1":
				key = "commands.tick.step.success"
			}
			return movingBorderReply(t, ps, key)
		}
		check := func(label string, want [8]string) {
			t.Helper()
			// Include tracker sends after the command receipt, then establish
			// that only the requested world step ran.
			time.Sleep(150 * time.Millisecond)
			args := read("time query gametime", -1)
			if len(args) != 1 || fmt.Sprint(args[0]) != fmt.Sprint(d.frozenAge) {
				t.Fatalf("%s clock %v want %d", label, args, d.frozenAge)
			}
			for i, seq := range seen {
				if got := strings.Join(seq, " "); got != want[i] {
					t.Errorf("%s charge %d got %q want %q", label, i, got, want[i])
				}
				seen[i] = nil
			}
		}
		var initial [8]string
		for i, c := range cases {
			if c != "" {
				c = "," + c
			}
			read(fmt.Sprintf("summon tnt %d.5 %g 9.5 {Tags:[\"View%d\"]%s}", 5+i, height(i), i, c), i)
			meta := []string{
				"",
				"08012aff",
				"040801050801080132090e8801ff",
				"050801080103090e00ff",
				"02060108000651756172747a03080105080108012cff",
				"05080108013d090ea512ff",
				"040801050801ff",
				"080128ff",
			}[i]
			if meta != "" {
				meta = " 63=" + meta
			}
			initial[i] = "add" + meta + " 35=00000000000000" + meta
		}
		check("pair", initial)
		// Raw velocity (65) precedes the delta (35) or absolute on-ground
		// transition (23). In each case the fuse update comes last.
		motion := [8][6]string{
			0: {"65=f9ff7ffef5f5 35=0000ff5c000000",
				"65=f9ff7ffeec1d 35=0000febc000000",
				"65=f9ff7ffee27d 35=0000fe1e000000",
				"65=f9ff7ffed909 35=0000fd84000000",
				"65=f9ff7ffecfc9 35=0000fced000000",
				"65=f9ff7ffec6b5 35=0000fc59000000"},
			1: {"65=f9ff7ffef5f5 35=0000ff5c000000",
				"65=f9ff7ffef629 35=0000ff60000000",
				"65=f9ff7ffef659 35=0000ff62000000",
				"65=f9ff7ffef68d 35=0000ff66000000",
				"65=f9ff7ffef6bd 35=0000ff69000000",
				"65=f9ff7ffef6e9 35=0000ff6c000000"},
			3: {"65=b13e60a2fffe 35=02000000fc0000",
				"65=713d6142fffe 35=01f60000fc1400"},
			7: {"65=c9577ffefffe 23=4029800000000000406080000000000040230000000000003fc5f3b64ccccccc80000000000000000000000000000000000000000000000001",
				"65=313c7ffefffe 35=02be0000000001",
				"65=49297ffefffe 35=01e20000000001",
				"65=511c7ffefffe 35=014b0000000001",
				"65=69137ffefffe 35=00e30000000001",
				"65=510d7ffefffe 35=009b0000000001"},
		}
		// The log charge starts falling on step two, one step behind 0.
		copy(motion[2][1:], motion[0][:])
		fuses := [8]int{80, 42, 50, 3, 44, 61, 80, 40}
		for phase := 0; phase < 6; phase++ {
			if phase == 1 {
				read("data merge entity @e[tag=View1,limit=1] {fuse:80,block_state:{Name:\"minecraft:stone\"},NoGravity:1b}", -1)
				read("data merge entity @e[tag=View2,limit=1] {fuse:25,block_state:{Name:\"minecraft:sand\"},Silent:0b,NoGravity:0b}", -1)
				read("data merge entity @e[tag=View4,limit=1] {CustomName:\"Slate\",CustomNameVisible:0b}", -1)
				read("data remove entity @e[tag=View5,limit=1] block_state", -1)
				read("data merge entity @e[tag=View6,limit=1] {explosion_power:3.75f}", -1)
				check("edit", [8]string{
					1: "63=050801080150090e01ff",
					2: "63=040800050800080119090e76ff",
					4: "63=020601080005536c617465030800ff",
					5: "63=090ea612ff",
				})
				fuses[1], fuses[2] = 80, 25
			}
			if phase == 2 {
				read("data remove entity @e[tag=View1,limit=1] fuse", -1)
				check("reset fuse", [8]string{1: "63=080150ff"})
				fuses[1] = 80
				read("data remove entity @e[tag=View1,limit=1] block_state", -1)
				read("data remove entity @e[tag=View4,limit=1] CustomName", -1)
				read("data remove entity @e[tag=View6,limit=1] Silent", -1)
				check("reset fields", [8]string{1: "63=090ea612ff", 4: "63=020600ff", 6: "63=040800ff"})
			}
			read("tick step 1", -1)
			d.frozenAge++
			for n := 0; n < 80; n++ {
				args := read("time query gametime", -1)
				if len(args) == 1 && fmt.Sprint(args[0]) == fmt.Sprint(d.frozenAge) {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			var want [8]string
			for i := range fuses {
				if fuses[i] <= 0 {
					continue
				}
				fuses[i]--
				if fuses[i] == 0 {
					want[i] = "remove"
					continue
				}
				if m := motion[i][phase]; m != "" {
					want[i] = m + " "
				}
				want[i] += fmt.Sprintf("63=0801%02xff", fuses[i])
			}
			check(fmt.Sprintf("step %d", phase+1), want)
		}
		if got := strings.Join(events, " / "); got != "remove 3 / blast 8.86755000705719 135.0612500011921 8.76489998588562 0" {
			t.Fatalf("expiry %s", got)
		}
	})
}
