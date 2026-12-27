//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestSleepRosterFeedbackParity(t *testing.T) {
	const first, second = "DozeOne", "DozeTwo"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(first, second)}, nil)
	defer targets.cleanup()
	var official []string
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			a, b := openChatTestPeer(t, target.addr, first), openChatTestPeer(t, target.addr, second)
			defer a.Close()
			defer b.Close()
			awaitSleepColumn(t, a, 0, 0)
			awaitSleepColumn(t, b, 0, 0)
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
			defer cancel()
			d := movingBorderDriver{t: t, ctx: ctx, client: a}
			command := func(cmd, key string) { t.Helper(); movingBorderReply(t, d.command(cmd), key) }
			command("tick freeze", "commands.tick.status.frozen")
			age := d.age()
			command("gamerule advance_time false", "commands.gamerule.set")
			command("gamerule spawn_mobs false", "commands.gamerule.set")
			command("time set 18000", "commands.time.set.absolute")
			for _, x := range []int{7, 10} {
				command(fmt.Sprintf("setblock %d -60 10 red_bed[part=foot,facing=south,occupied=false]", x), "commands.setblock.success")
				command(fmt.Sprintf("setblock %d -60 11 red_bed[part=head,facing=south,occupied=false]", x), "commands.setblock.success")
			}
			d.step(age, 2)
			age += 2
			step := func(n int) { d.step(age, n); age += int64(n) }
			seq := int32(100)
			var rows []string
			type action int
			const (
				observe action = iota
				enter
				leave
			)
			capture := func(key string, primary *conformance.PlayClient, kind action, send func()) {
				t.Helper()
				peer := b
				if primary == b {
					peer = a
				}
				var line []string
				take := func(which string, p conformance.Packet) {
					if p.ID != server.IDPlaySystemChatCB || !strings.HasPrefix(chatKey(p.Data), "sleep.") {
						return
					}
					tree, ok := componentTree(fmt.Sprintf("%#x:%s", p.ID, p.Data), true)
					if !ok {
						t.Fatalf("%s: bad chat %x", key, p.Data)
					}
					line = append(line, fmt.Sprintf("%s %s:%d", which, tree, p.Data[len(p.Data)-1]))
				}
				send()
				if kind == enter {
					mixedWait(t, primary, func(p conformance.Packet) bool {
						take("primary", p)
						if p.ID != server.IDPlayBlockChangedAck {
							return false
						}
						r := protocol.NewPacketReader(p.Data)
						ack, err := r.VarInt()
						return err == nil && ack == seq && r.Remaining() == 0
					})
				}
				for _, c := range []struct {
					name   string
					client *conformance.PlayClient
				}{{"primary", primary}, {"peer", peer}} {
					deadline := time.Now().Add(5 * time.Second)
					for {
						packets := capturePlayCommand(t, c.client, "data get entity @s sleeping_pos")
						for _, p := range packets {
							take(c.name, p)
						}
						asleep := readSleepingPosition(t, packets)
						if c.name == "primary" && kind == leave && asleep {
							if time.Now().After(deadline) {
								t.Fatal("did not wake", key)
							}
							time.Sleep(20 * time.Millisecond)
							continue
						}
						line = append(line, fmt.Sprintf("%s asleep=%t", c.name, asleep))
						break
					}
				}
				rows = append(rows, fmt.Sprintf("%s %v", key, line))
				if i := len(rows) - 1; official != nil && official[i] != rows[i] {
					t.Errorf("got %s want %s", rows[i], official[i])
				}
			}
			click := func(key string, c *conformance.PlayClient, x int32) {
				t.Helper()
				movingBorderReply(t, capturePlayCommand(t, c, fmt.Sprintf("tp @s %d.5 -60 9.5 0 0", x)), "commands.teleport.success.location.single")
				movingBorderReply(t, capturePlayCommand(t, c, "data get entity @s Pos"), "commands.data.entity.query")
				seq++
				capture(key, c, enter, func() {
					sendBedClick(t, c, x, seq)
				})
			}
			wake := func(key string, c *conformance.PlayClient) {
				t.Helper()
				capture(key, c, leave, func() {
					sendBedWake(t, c)
				})
			}
			set := func(value string) { command("gamerule players_sleeping_percentage "+value, "commands.gamerule.set") }
			set("100")
			click("one", a, 7)
			click("two", b, 10)
			wake("wake-two", b)
			wake("wake-one", a)
			set("101")
			click("high-one", a, 7)
			click("high-two", b, 10)
			wake("high-wake-two", b)
			wake("high-wake-one", a)
			set("51")
			click("51%", a, 7)
			capture("lower", b, observe, func() {
				if err := b.Command("gamerule players_sleeping_percentage 50"); err != nil {
					t.Fatal(err)
				}
			})
			wake("50%-wake", a)
			click("50%", a, 7)
			wake("50%-manual", a)
			set("0")
			click("zero", a, 7)
			wake("zero-wake", a)
			command("gamemode spectator "+second, "commands.gamemode.success.other")
			set("100")
			click("spectator", a, 7)
			wake("spectator-wake", a)
			command("gamemode survival "+second, "commands.gamemode.success.other")
			set("101")
			click("rest", a, 7)
			step(104)
			capture("rest-held", b, observe, func() {})
			// No progress message on an automatic wake. Observe both clients
			// after the entire wake, independent of the frozen player frame.
			movingBorderReply(t, capturePlayCommand(t, b, "gamerule players_sleeping_percentage 50"), "commands.gamerule.set")
			step(1)
			capture("rest-woke", b, observe, func() {})
			d.expectAge(age)
			if len(rows) != 20 {
				t.Fatalf("got %d sleep transitions", len(rows))
			}
			checkHiveRows(t, "Bed notifications", rows, "ecca2f0899f398d7a6239d83d082b5e46b115d951a7183291dcf118fdce8b6fb")
			official = rows
		})
	}
}
