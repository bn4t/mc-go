//go:build blackbox

package blackbox

import (
	"encoding/binary"
	"fmt"
	"math"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func tickWireFields(packets []conformance.Packet) []string {
	var fields []string
	for _, p := range packets {
		if p.ID == server.IDPlayTickingState || p.ID == server.IDPlayTickingStep {
			fields = append(fields, fmt.Sprintf("%x:%x", p.ID, p.Data))
		}
	}
	return fields
}

func TestTickRateBoundaryWireParity(t *testing.T) {
	const name = "RateBounds"
	tg := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer tg.cleanup()
	type receipt struct{ key, tree string }
	native := map[string][]receipt{}
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			capturePlayCommand(t, peer, "tick freeze", server.IDPlayTickingState)
			for _, tc := range []struct {
				arg, problem string
				rate         float32
			}{
				{"17.25", "", 17.25},
				{"NaN", "parsing.float.expected", 0},
				{"Infinity", "parsing.float.expected", 0},
				{"+10", "parsing.float.expected", 0},
				{"1e2", "command.expected.separator", 0},
				{"9.5t extra", "command.expected.separator", 0},
				{"1.2.3", "parsing.float.invalid", 0},
				{".5", "argument.float.low", 0},
				{"0.99f", "argument.float.low", 0},
				{"10000.001", "argument.float.big", 0},
				{"9 extra", "command.unknown.argument", 0},
				{"10000.0001", "", 10000},
				{"0.99999999", "", 1},
				{"19.65", "", 19.65},
				{"19.85", "", 19.85},
				{"20", "", 20},
			} {
				cmd := "tick rate " + tc.arg
				packets := capturePlayCommand(t, peer, cmd, server.IDPlayTickingState, server.IDPlayTickingStep)
				var got []receipt
				for _, p := range packets {
					if p.ID != server.IDPlaySystemChatCB {
						continue
					}
					line := fmt.Sprintf("%#x:%s", p.ID, p.Data)
					key, _, _ := componentArgs(line)
					tree, ok := componentTree(line, true)
					if !ok {
						t.Fatalf("%s invalid feedback %x", cmd, p.Data)
					}
					got = append(got, receipt{key, tree})
				}
				var want []string
				key, n := tc.problem, 2
				if tc.problem == "" {
					key, n = "commands.tick.rate.success", 1
					want = []string{fmt.Sprintf("7f:%08x01", math.Float32bits(tc.rate))}
					if len(packets) == 0 || packets[0].ID != server.IDPlayTickingState {
						t.Errorf("%s missing state before feedback", cmd)
					}
				}
				if fields := tickWireFields(packets); !slices.Equal(fields, want) {
					t.Errorf("%s fields %v, want %v", cmd, fields, want)
				}
				if len(got) != n || got[0].key != key {
					t.Errorf("%s got %v, want %s and %d messages", cmd, got, key, n)
				}
				if target.name == "vanilla" {
					native[cmd] = got
				} else if !slices.Equal(got, native[cmd]) {
					t.Errorf("%s feedback %v, want %v", cmd, got, native[cmd])
				}
			}
		})
	}
}

func TestTickStepBalanceWireParity(t *testing.T) {
	const name = "TickLedger"
	tg := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer tg.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			actor := openChatTestPeer(t, target.addr, name)
			if got := tickWireFields(actor.InitialPackets()); !slices.Equal(got, []string{"7f:41a0000000", "80:00"}) {
				t.Fatalf("initial tick settings %v", got)
			}
			var expected []string
			run := func(cmd string, want ...string) []conformance.Packet {
				t.Helper()
				packets := capturePlayCommand(t, actor, cmd, server.IDPlayTickingState, server.IDPlayTickingStep)
				if got := tickWireFields(packets); !slices.Equal(got, want) {
					t.Fatalf("%s tick updates %v, want %v", cmd, got, want)
				}
				expected = append(expected, want...)
				return packets
			}
			run("tick freeze", "7f:41a0000001")
			run("tick rate 10.25", "7f:4124000001")
			var initial int64 = -1
			for _, p := range run("time query gametime") {
				key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
				if ok && key == "commands.time.query.gametime" && len(args) == 1 {
					if age, ok := args[0].(int64); ok {
						initial = age
					}
				}
			}
			if initial < 0 {
				t.Fatal("no game time before step")
			}
			run("tick step 10000", "80:904e")
			watcher := openChatTestPeer(t, target.addr, "TickReader")
			// The join can take any number of ticks. Every advance in world
			// age must subtract exactly one from the step count in the same burst.
			var age int64 = -1
			var remaining int32
			for _, p := range watcher.InitialPackets() {
				if p.ID == server.IDPlayUpdateTime && len(p.Data) > 9 {
					age = int64(binary.BigEndian.Uint64(p.Data))
				}
				if p.ID == server.IDPlayTickingStep {
					r := protocol.NewPacketReader(p.Data)
					n, err := r.VarInt()
					if err != nil || r.Remaining() != 0 {
						t.Fatalf("invalid step packet %x", p.Data)
					}
					remaining = n
				}
			}
			if age < initial || remaining <= 0 || age-initial+int64(remaining) != 10000 {
				t.Fatalf("age %d -> %d with %d steps left", initial, age, remaining)
			}
			var b protocol.Buffer
			b.VarInt(remaining)
			if fields := tickWireFields(watcher.InitialPackets()); !slices.Equal(fields, []string{"7f:4124000001", fmt.Sprintf("80:%x", b.Bytes())}) {
				t.Fatalf("late settings %v", fields)
			}
			expected = nil
			run("tick rate 10.25", "7f:4124000001")
			run("tick step 257", "80:8102")
			run("tick step 16385", "80:818001")
			run("tick step 2097152", "80:80808001")
			run("tick step 0")
			run("tick freeze", "80:00", "7f:4124000001")
			run("tick freeze", "7f:4124000001")
			run("tick step 2000", "80:d00f")
			run("tick unfreeze", "7f:4124000000")
			run("tick step stop", "80:00")
			run("tick step 4")
			run("tick freeze", "7f:4124000001")
			run("tick step 9999999999", "80:ffffffff07")
			run("tick step stop", "80:00")
			run("tick step stop")
			run("tick rate 20", "7f:41a0000001")
			run("tick unfreeze", "7f:41a0000000")
			packets := capturePlayCommand(t, watcher, "help list", server.IDPlayTickingState, server.IDPlayTickingStep)
			if got := tickWireFields(packets); !slices.Equal(got, expected) {
				t.Errorf("observer got %v, want %v", got, expected)
			}
		})
	}
}

// Red tick feedback can accompany a successful callback. Check both
// stores in one command so neither can borrow the other's value.
func TestTickCommandStoresParity(t *testing.T) {
	const name = "TickResults"
	tg := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer tg.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			capturePlayCommand(t, peer, "scoreboard objectives add out dummy")
			for i, tc := range []struct {
				cmd, key        string
				result, success int
			}{
				{"rate 23.75", "commands.tick.rate.success", 23, 1},
				{"freeze", "commands.tick.status.frozen", 1, 1},
				{"query", "commands.tick.query.rate.running", 23, 1},
				{"step 10000", "commands.tick.step.success", 1, 1},
				{"step stop", "commands.tick.step.stop.success", 1, 1},
				{"step stop", "commands.tick.step.stop.fail", 0, 1},
				{"sprint stop", "commands.tick.sprint.stop.fail", 0, 1},
				{"unfreeze", "commands.tick.status.running", 0, 1},
				{"step 10", "commands.tick.step.fail", 1, 1},
				{"rate 1e2", "command.expected.separator", -1, -1},
				{"rate 20", "commands.tick.rate.success", 20, 1},
			} {
				for _, holder := range []string{"result", "success"} {
					capturePlayCommand(t, peer, "scoreboard players set "+holder+" out -1")
				}
				got := capturePlayCommand(t, peer, "execute store result score result out store success score success out run tick "+tc.cmd)
				matched := false
				for _, p := range got {
					key, _, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
					if ok && key == tc.key {
						matched = true
					}
				}
				if !matched {
					t.Errorf("tick %s missing %s", tc.cmd, tc.key)
				}
				mark := fmt.Sprintf("tick-result-%d", i)
				cmd := fmt.Sprintf("execute if score result out matches %d if score success out matches %d run tellraw @s %q", tc.result, tc.success, mark)
				if !slices.ContainsFunc(capturePlayCommand(t, peer, cmd), func(p conformance.Packet) bool { return compactSaveLiteralToken(p, mark) }) {
					t.Errorf("tick %s expected result=%d success=%d", tc.cmd, tc.result, tc.success)
				}
			}
		})
	}
}
