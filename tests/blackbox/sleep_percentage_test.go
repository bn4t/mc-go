//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestSleepPercentageParity(t *testing.T) {
	const sleeper, observer = "HalfSleeper", "HalfObserver"
	props := map[string]string{"view-distance": "2", "simulation-distance": "2"}
	targets := requireBlackboxFiles(t, props, map[string]string{"ops.json": opsJSONFor(sleeper, observer)}, nil)
	defer targets.cleanup()

	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			watcher := openChatTestPeer(t, target.addr, observer)
			actor := openChatTestPeer(t, target.addr, sleeper)

			// A setup command can see the bed before the clicking client
			// has acknowledged its column.
			var bedColumn bool
			chunkReady := func(p conformance.Packet) bool {
				if p.ID == server.IDPlayChunkData {
					r := protocol.NewPacketReader(p.Data)
					x, xErr := r.Int()
					z, zErr := r.Int()
					bedColumn = bedColumn || xErr == nil && zErr == nil && x == 0 && z == 0
				}
				return p.ID == server.IDPlayChunkBatchDone && bedColumn
			}
			if !slices.ContainsFunc(actor.InitialPackets(), chunkReady) {
				mixedWait(t, actor, chunkReady)
			}

			command := func(cmd, receipt string) []any {
				t.Helper()
				return movingBorderReply(t, capturePlayCommand(t, watcher, cmd), receipt)
			}
			worldAge := func() int64 {
				t.Helper()
				args := command("time query gametime", "commands.time.query.gametime")
				if len(args) == 1 {
					if age, ok := args[0].(int64); ok {
						return age
					}
				}
				t.Fatalf("unexpected game-time query reply %#v", args)
				return 0
			}
			daytime := func() int64 {
				t.Helper()
				args := command("time query minecraft:day", "commands.time.query.timeline")
				if len(args) == 2 {
					name, _ := args[0].(map[string]any)
					value, _ := args[1].(map[string]any)
					if ticks, ok := value[""].(int64); ok && name[""] == "minecraft:day" {
						return ticks
					}
				}
				t.Fatalf("unexpected day timeline query reply %#v", args)
				return 0
			}
			requireCondition := func(condition, receipt string) {
				t.Helper()
				cmd := fmt.Sprintf("execute %s run tellraw @s %q", condition, receipt)
				for _, p := range capturePlayCommand(t, watcher, cmd) {
					if compactSaveLiteralToken(p, receipt) {
						return
					}
				}
				t.Fatalf("missing receipt for %s", condition)
			}

			command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			command("gamerule minecraft:players_sleeping_percentage 51", "commands.gamerule.set")
			command("setblock 10 -60 10 minecraft:red_bed[part=foot,facing=south,occupied=false]", "commands.setblock.success")
			command("setblock 10 -60 11 minecraft:red_bed[part=head,facing=south,occupied=false]", "commands.setblock.success")
			command("time set 13000", "commands.time.set.absolute")
			movingBorderReply(t, capturePlayCommand(t, actor, "tp @s 10.5 -60 9.5"), "commands.teleport.success.location.single")
			requireCondition("if entity @a[name="+sleeper+",x=10.5,y=-60,z=9.5,distance=..0.01,gamemode=!spectator] if entity @s[gamemode=!spectator] if block 10 -60 11 minecraft:red_bed[occupied=false]", "sleep-percentage-ready")
			// Fence the movement on the sleeper's connection after its
			// Play client has answered the position synchronization.
			movingBorderReply(t, capturePlayCommand(t, actor, "data get entity @s Pos"), "commands.data.entity.query")

			const seq = 72
			var use protocol.Buffer
			use.VarInt(0)
			use.Position(10, -60, 10)
			use.VarInt(1)
			use.Float(.5)
			use.Float(1)
			use.Float(.5)
			use.Bool(false)
			use.Bool(false)
			use.VarInt(seq)
			mixedSend(t, actor, server.IDPlayUseItemOnSB, use.Bytes())
			var feedback []string
			mixedWait(t, actor, func(p conformance.Packet) bool {
				if p.ID == server.IDPlaySystemChatCB {
					feedback = append(feedback, chatKey(p.Data))
				}
				if p.ID != server.IDPlayBlockChangedAck {
					return false
				}
				r := protocol.NewPacketReader(p.Data)
				got, err := r.VarInt()
				return err == nil && got == seq && r.Remaining() == 0
			})
			for _, p := range capturePlayCommand(t, actor, "data get entity @s sleeping_pos") {
				if p.ID == server.IDPlaySystemChatCB {
					feedback = append(feedback, chatKey(p.Data))
				}
			}
			if !slices.Contains(feedback, "commands.data.entity.query") {
				t.Fatalf("sleeper did not enter the bed: %v", feedback)
			}
			requireCondition("if data entity "+sleeper+" sleeping_pos if block 10 -60 11 minecraft:red_bed[occupied=true]", "sleep-percentage-in-bed")

			// One of two players must stay asleep through a full sleep window
			// at 51%; rounding the requirement down would skip the night.
			start := worldAge()
			deadline := time.Now().Add(20 * time.Second)
			for worldAge() < start+105 {
				if time.Now().After(deadline) {
					t.Fatal("world age did not advance through the sleep window")
				}
				time.Sleep(200 * time.Millisecond)
			}
			requireCondition("if data entity "+sleeper+" {SleepTimer:100s,sleeping_pos:[I;10,-60,11]} unless data entity @s sleeping_pos", "sleep-percentage-51")
			if day := daytime(); day < 13000 || day >= 23000 {
				t.Fatalf("51%% with one of two players asleep left night: daytime=%d", day)
			}

			// Lowering the threshold to exactly one of two players lets
			// the already rested sleeper trigger morning.
			command("gamerule minecraft:players_sleeping_percentage 50", "commands.gamerule.set")
			limit := worldAge() + 25
			deadline = time.Now().Add(10 * time.Second)
			for {
				day := daytime()
				if day < 100 {
					break
				}
				if worldAge() >= limit || time.Now().After(deadline) {
					t.Fatalf("50%% with one of two players asleep did not skip to morning: daytime=%d", day)
				}
				time.Sleep(100 * time.Millisecond)
			}
			requireCondition("unless data entity "+sleeper+" sleeping_pos if block 10 -60 11 minecraft:red_bed[occupied=false]", "sleep-percentage-50")
		})
	}
}
