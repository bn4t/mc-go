//go:build blackbox

package blackbox

import (
	"context"
	"encoding/binary"
	"math"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestDedicatedRCONGamemodeParity(t *testing.T) {
	jar := blackboxJar(t)
	for _, name := range []string{"vanilla", "mc-go"} {
		t.Run(name, func(t *testing.T) {
			port, rconPort := rconIPv4FixturePorts(t)
			dir := t.TempDir()
			props := dedicatedConsoleProperties(rconPort, false)
			var addr string
			var wait func() int
			if name == "vanilla" {
				addr, _, wait = vanillaConsole(t, jar, port, props, nil, dir)
			} else {
				writeVanillaServerDir(t, dir, port, props, nil)
				process := startDedicatedConsole(t, dir, port)
				addr, wait = process.addr, process.wait
			}
			control := dedicatedConsoleRCON(t, rconPort)
			guest := openChatTestPeer(t, addr, "ModeGuest")
			checkRCONIPv4Reply(t, control, 81, "gamemode adventure ModeGuest", "Set ModeGuest's game mode to Adventure Mode")
			checkRemoteGamemodeEvent(t, guest, server.GameModeAdventure)
			checkRCONIPv4Reply(t, control, 82, "gamemode survival @p", "Set ModeGuest's game mode to Survival Mode")
			checkRemoteGamemodeEvent(t, guest, server.GameModeSurvival)
			other := openChatTestPeer(t, addr, "RCON")
			checkRCONIPv4Reply(t, control, 83, "gamemode spectator", "A player is required to run this command here")
			checkRCONIPv4Reply(t, control, 84, "gamemode spectator @s", "No player was found")
			checkRCONIPv4Reply(t, control, 85, "gamemode adventure @a", "Set ModeGuest's game mode to Adventure ModeSet RCON's game mode to Adventure Mode")
			checkRemoteGamemodeEvent(t, guest, server.GameModeAdventure)
			checkRemoteGamemodeEvent(t, other, server.GameModeAdventure)
			checkRCONIPv4Reply(t, control, 86, "gamemode adventure @a", "")
			checkRCONIPv4Reply(t, control, 87, "gamemode survival @e[type=player]", "Set ModeGuest's game mode to Survival ModeSet RCON's game mode to Survival Mode")
			checkRemoteGamemodeEvent(t, guest, server.GameModeSurvival)
			checkRemoteGamemodeEvent(t, other, server.GameModeSurvival)
			checkRCONIPv4Reply(t, control, 88, "gamemode adventure @e", "Only players may be affected by this command, but the provided selector includes entitiesgamemode adventure @e<--[HERE]")
			checkRCONIPv4Reply(t, control, 89, "gamemode adventure @e[advancements={}]", "Only players may be affected by this command, but the provided selector includes entitiesgamemode adventure @e[advancements={}]<--[HERE]")
			checkRCONIPv4Reply(t, control, 90, "gamemode adventure @e[advancements={minecraft:story/mine_stone=false}]", "Set ModeGuest's game mode to Adventure ModeSet RCON's game mode to Adventure Mode")
			checkRemoteGamemodeEvent(t, guest, server.GameModeAdventure)
			checkRemoteGamemodeEvent(t, other, server.GameModeAdventure)
			checkRCONIPv4Reply(t, control, 91, "stop", "Stopping the server")
			if code := wait(); code != 0 {
				t.Fatalf("RCON stop exited with code %d", code)
			}
		})
	}
}

func checkRemoteGamemodeEvent(t *testing.T, peer *conformance.PlayClient, mode byte) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	packet, err := peer.WaitPacket(ctx, func(packet conformance.Packet) bool {
		return packet.ID == server.IDPlayGameEvent && len(packet.Data) == 5 && packet.Data[0] == 3
	})
	if err != nil {
		t.Fatalf("%s did not receive a game mode change: %v", peer.Username(), err)
	}
	if got := math.Float32frombits(binary.BigEndian.Uint32(packet.Data[1:])); got != float32(mode) {
		t.Fatalf("%s game mode event = %g, want %d", peer.Username(), got, mode)
	}
	t.Logf("%s received game mode event %d", peer.Username(), mode)
}
