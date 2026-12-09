//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"slices"
	"strconv"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestDedicatedRCONExecuteFeedbackParity(t *testing.T) {
	const operator = "ExecuteObserver"
	const guest = "ExecuteGuest"
	jar := blackboxJar(t)
	files := map[string]string{"ops.json": opsJSONFor(operator)}
	for _, target := range []string{"vanilla", "mc-go"} {
		for _, broadcast := range []bool{true, false} {
			flag := strconv.FormatBool(broadcast)
			t.Run(target+"/broadcast="+flag, func(t *testing.T) {
				port, rconPort := rconIPv4FixturePorts(t)
				dir := t.TempDir()
				props := dedicatedConsoleProperties(rconPort, false)
				props["broadcast-rcon-to-ops"] = flag
				var addr string
				var wait func() int
				if target == "vanilla" {
					addr, _, wait = vanillaConsole(t, jar, port, props, files, dir)
				} else {
					writeVanillaServerDir(t, dir, port, props, files)
					process := startDedicatedConsole(t, dir, port)
					addr, wait = process.addr, process.wait
				}
				op, opState := capacityLogin(t, addr, operator, "RCON execute feedback operator")
				if opState != "Play" {
					t.Fatalf("operator reached %s, want Play", opState)
				}
				defer op.conn.Close()
				nonOp, guestState := capacityLogin(t, addr, guest, "RCON execute feedback guest")
				if guestState != "Play" {
					t.Fatalf("guest reached %s, want Play", guestState)
				}
				defer nonOp.conn.Close()
				control := dedicatedConsoleRCON(t, rconPort)
				checkRCONIPv4Reply(t, control, 80, "scoreboard objectives add rcon_echo dummy", "Created new objective [rcon_echo]")
				checkRCONIPv4Reply(t, control, 81, "gamerule minecraft:command_block_output false", "Gamerule command_block_output is now set to: false")
				visibilityPing(t, op, 85100, nil)
				visibilityPing(t, nonOp, 85101, nil)
				for i, tc := range []struct {
					chain   string
					value   int32
					senders []string
				}{
					{"execute run", 11, []string{"Rcon"}},
					{"execute at " + guest + " run", 12, []string{"Rcon"}},
					{"execute as " + guest + " run", 13, []string{guest}},
					{"execute as @a run", 14, []string{guest, operator}},
				} {
					command := fmt.Sprintf("%s scoreboard players set marker rcon_echo %d", tc.chain, tc.value)
					reply := fmt.Sprintf("Set [rcon_echo] for marker to %d", tc.value)
					if len(tc.senders) == 2 {
						reply += reply
					}
					checkRCONIPv4Reply(t, control, int32(82+i), command, reply)
					var want []string
					if broadcast {
						want = tc.senders
					}
					checkRCONExecuteEchoes(t, op, 85102+int64(i)*2, tc.value, want)
					checkRCONExecuteEchoes(t, nonOp, 85103+int64(i)*2, tc.value, nil)
				}
				checkRCONIPv4Reply(t, control, 86, "gamerule minecraft:send_command_feedback false", "Gamerule send_command_feedback is now set to: false")
				checkRCONIPv4Reply(t, control, 87, "execute as "+guest+" run scoreboard players set marker rcon_echo 15", "Set [rcon_echo] for marker to 15")
				checkRCONExecuteEchoes(t, op, 85110, 15, nil)
				checkRCONExecuteEchoes(t, nonOp, 85111, 15, nil)
				checkRCONIPv4Reply(t, control, 88, "stop", "Stopping the server")
				if code := wait(); code != 0 {
					t.Fatalf("RCON stop exited with code %d", code)
				}
			})
		}
	}
}

func checkRCONExecuteEchoes(t *testing.T, peer playSession, nonce int64, value int32, want []string) {
	t.Helper()
	var got []string
	visibilityPing(t, peer, nonce, func(packet protocol.Packet) {
		if packet.ID != server.IDPlaySystemChatCB {
			return
		}
		r := bytes.NewReader(packet.Data)
		decoded, err := nbt.ReadUnnamed(r)
		overlay, overlayErr := r.ReadByte()
		if err != nil || overlayErr != nil || overlay > 1 || r.Len() != 0 {
			t.Fatalf("invalid System Chat body %x", packet.Data)
		}
		root, _ := decoded.(map[string]any)
		if root["translate"] != "chat.type.admin" {
			return
		}
		args := nbtArgs(root)
		if len(args) != 2 || overlay != 0 || root["color"] != "gray" || root["italic"] != int8(1) {
			t.Fatalf("invalid administrative chat %#v", root)
		}
		inner, _ := unwrapComponentArgument(args[1]).(map[string]any)
		if inner["translate"] != "commands.scoreboard.players.set.success.single" {
			return
		}
		values := nbtArgs(inner)
		if len(values) != 3 || unwrapComponentArgument(values[2]) != value {
			t.Fatalf("unexpected scoreboard feedback %#v, want value %d", inner, value)
		}
		got = append(got, componentPlain(unwrapComponentArgument(args[0])))
	})
	slices.Sort(got)
	t.Logf("score %d before Pong %d: admin senders %v", value, nonce, got)
	if !slices.Equal(got, want) {
		t.Errorf("score %d admin senders = %v, want %v", value, got, want)
	}
}
