package blackbox

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Compare both interactions, the original tick sprints and the final
// horse data. Repeat with explicit world steps to locate each reset
// while player frames and entity tracking continue during a freeze.
func TestEquineFlagsParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2", "gamemode": "survival"}, map[string]string{"ops.json": opsJSONFor("P")}, func(s *server.Server) {
		s.ViewDistance, s.SimulationDistance = 2, 2
		s.OpsRequired = true
		s.SetOpLevel("P", 4)
	})
	defer targets.cleanup()
	var vanilla []string
	for _, test := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
			defer cancel()
			c := compactSaveOpen(t, ctx, test.addr, 776, "P")
			defer c.Close()
			d := &combatClock{t: t, peer: c, receiptTimeout: 20 * time.Second}
			d.freezeAt(2, 12.5, -60, 8.5, map[[2]int32]bool{{0, 0}: true, {1, 0}: true})
			d.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			d.capture("difficulty peaceful")
			d.capture("gamemode survival P")
			d.capture("kill @e[type=!minecraft:player]")
			d.advance(22)
			d.command("scoreboard objectives add fplay minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			d.waitForPlayerClock("fplay")
			const selector = "@e[type=minecraft:horse,tag=eq,limit=1]"
			var horse int32
			var events []string
			var flags []byte
			var sounds []int32
			var reports int
			phase := "setup"
			emit := func(event string) { events = append(events, phase+" "+event) }
			d.extra = []int32{server.LatestVersion().IDs.PlaySound}
			d.observe = func(f conformance.Packet) {
				r := protocol.NewPacketReader(f.Data)
				switch f.ID {
				case server.IDPlaySpawnEntity:
					id, a := r.VarInt()
					_, b := r.UUID()
					typ, c := r.VarInt()
					if a != nil || b != nil || c != nil {
						t.Fatal("short spawn")
					}
					if name, _ := server.EntityTypeName(typ); name == "horse" {
						if horse != 0 || id <= 0 {
							t.Fatalf("extra horse spawn %d after %d", id, horse)
						}
						horse = id
					}
				case server.IDPlayEntityMetadata:
					id, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if id != horse || horse == 0 {
						return
					}
					body := stripAirEntry(stripVarInt(string(f.Data)))
					if body == "" {
						return
					}
					if len(body) == 4 && body[0] == 18 && body[1] == 0 && body[3] == 255 {
						flags = append(flags, body[2])
					}
					emit(fmt.Sprintf("metadata %x", body))
				case server.LatestVersion().IDs.PlaySound:
					id, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if id != 852 && id != 860 {
						return
					}
					// Pitch and random seed occupy the last 12 bytes.
					if len(f.Data) < 27 {
						t.Fatalf("short sound %x", f.Data)
					}
					sounds = append(sounds, id)
					emit(fmt.Sprintf("sound %x", f.Data[:len(f.Data)-12]))
				case server.IDPlaySystemChatCB:
					line := fmt.Sprintf("%#x:%s", f.ID, f.Data)
					key, _, _ := componentArgs(line)
					if key == "commands.time.query.gametime" || key == "commands.scoreboard.players.get.success" {
						return
					}
					if sawKey([]string{line}, "commands.tick.sprint.report") {
						reports++
					}
					if tree, ok := componentTree(line, true); ok {
						emit("chat " + maskUUID(sprintReport.ReplaceAllString(tree, `commands.tick.sprint.report", "with": [{"": i(~)}, {"": "~"}]`)))
					}
				}
			}
			command := func(label, cmd, key string) []any {
				t.Helper()
				phase = label
				args := d.command(cmd, key)
				d.waitPlayerFrames("fplay", 2)
				return args
			}
			// Glass under the horse prevents random grazing.
			command("floor", "fill 13 -61 7 16 -59 10 minecraft:glass hollow", "commands.fill.success")
			command("spawn", `summon minecraft:horse 14.5 -60 8.5 {NoAI:1b,PersistenceRequired:1b,Tags:["eq"]}`, "commands.summon.success")
			command("tp", "tp P 12.5 -60 8.5", "commands.teleport.success.location.single")
			if horse == 0 {
				t.Fatal("missing horse pairing")
			}
			verify := func(flag byte, sound int32, reset bool) {
				t.Helper()
				want := []byte{flag}
				if reset {
					want = append(want, 0)
				}
				if !slices.Equal(flags, want) || !slices.Equal(sounds, []int32{sound}) {
					t.Fatalf("%s flag sequence %x sounds %d, want %x and %d", phase, flags, sounds, want, sound)
				}
			}
			for _, mode := range []string{"sprint", "step"} {
				for _, tc := range []struct {
					item, marker string
					end          int64
					flag         byte
					sound        int32
				}{{"stick", "mad", 20, 0x20, 852}, {"wheat", "feed", 30, 0x40, 860}} {
					label := mode + " " + tc.item
					command(label+" equip", "item replace entity P weapon.mainhand with minecraft:"+tc.item, "commands.item.entity.set.success.single")
					flags, sounds = nil, nil
					var p protocol.Buffer
					p.VarInt(horse)
					p.VarInt(0)
					p.VarInt(0)
					p.Bool(false)
					if err := c.SendPacket(server.IDPlayInteractSB, p.Bytes()); err != nil {
						t.Fatal(err)
					}
					command(label+" interact", "say ZZ"+tc.marker, "")
					verify(tc.flag, tc.sound, false)
					if mode == "sprint" {
						phase = label + " clear"
						before, age := reports, d.age
						d.command(fmt.Sprintf("tick sprint %d", tc.end+5), "commands.tick.status.sprinting")
						deadline := time.Now().Add(20 * time.Second)
						for reports == before {
							d.now()
							if time.Now().After(deadline) {
								t.Fatalf("%s missing sprint report", phase)
							}
						}
						d.age = d.now()
						// A sprint from a frozen clock also advances the completion frame.
						if got, want := d.age-age, tc.end+6; got != want {
							t.Fatalf("%s advanced %d ticks, want %d", phase, got, want)
						}
						d.waitPlayerFrames("fplay", 2)
						if reports != before+1 {
							t.Fatalf("%s received %d reports", phase, reports-before)
						}
						verify(tc.flag, tc.sound, true)
					} else {
						for i, step := range []int64{tc.end - 1, 1, 1} {
							phase = fmt.Sprintf("%s tick %d", label, tc.end-1+int64(i))
							d.advance(step)
							d.waitPlayerFrames("fplay", 2)
							verify(tc.flag, tc.sound, i != 0)
						}
					}
				}
				command(mode+" data", "data get entity "+selector, "commands.data.entity.query")
				args := command(mode+" temper", "data get entity "+selector+" Temper", "commands.data.entity.query")
				want := "3"
				if mode == "step" {
					want = "6"
				}
				if len(args) != 2 || mobKBComponentTextBB(args[1]) != want {
					t.Fatalf("%s Temper %v want %s", mode, args, want)
				}
			}
			if test.name == "vanilla" {
				vanilla = events
				return
			}
			if !slices.Equal(events, vanilla) {
				for i := range max(len(events), len(vanilla)) {
					var want, got string
					if i < len(vanilla) {
						want = vanilla[i]
					}
					if i < len(events) {
						got = events[i]
					}
					if want != got {
						t.Errorf("event %d vanilla %s, Go %s", i, want, got)
					}
				}
			}
		})
	}
}
