//go:build blackbox

package blackbox

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Each reward adds one bit to Keys. Revoke the criteria in the same
// function that clears the score. Check the result after at least two
// player ticks with the world frozen to isolate the input state.
func TestHeldKeyPredicatesParity(t *testing.T) {
	const root = "world/datapacks/keypin/"
	const name = "KeyPin"
	files := map[string]string{"ops.json": opsJSONFor(name), root + "pack.mcmeta": `{"pack":{"description":"held keys on player ticks","min_format":107,"max_format":107}}`}
	var reset strings.Builder
	reset.WriteString("scoreboard players set @s Keys 0\n")
	add := func(id string, predicate any, weight int) {
		content, err := json.Marshal(map[string]any{"criteria": map[string]any{"held": map[string]any{"trigger": "minecraft:tick", "conditions": map[string]any{"player": predicate}}}, "rewards": map[string]string{"function": "keypin:" + id}})
		if err != nil {
			t.Fatal(err)
		}
		files[root+"data/keypin/advancement/"+id+".json"] = string(content)
		files[root+"data/keypin/function/"+id+".mcfunction"] = fmt.Sprintf("scoreboard players add @s Keys %d\n", weight)
		fmt.Fprintf(&reset, "advancement revoke @s only keypin:%s\n", id)
	}
	keys := func(fields map[string]bool) any {
		return map[string]any{"minecraft:type_specific/player": map[string]any{"input": fields}}
	}
	for i, k := range []string{"forward", "backward", "left", "right", "jump", "sneak", "sprint"} {
		add(k, keys(map[string]bool{k: true}), 1<<i)
		add("no_"+k, keys(map[string]bool{k: false}), 1<<(i+7))
	}
	add("opposite", keys(map[string]bool{"forward": true, "backward": true, "left": true, "right": true}), 1<<14)
	add("mixed", keys(map[string]bool{"forward": true, "backward": false, "sneak": true, "sprint": false}), 1<<15)
	add("running", map[string]any{"minecraft:flags": map[string]bool{"is_sprinting": true}}, 1<<16)
	files[root+"data/keypin/function/reset.mcfunction"] = reset.String()
	dir := worldClockDirectoryBB(t, files)
	tg := requireBlackboxFiles(t, map[string]string{"view-distance": "4", "command-spam-threshold-seconds": "0"}, files, func(s *server.Server) { s.WorldDir = dir; s.ViewDistance = 4 })
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			a := &combatClock{t: t, peer: openChatTestPeer(t, host.addr, name)}
			a.freezeAt(4, 6.5, -60, 8.5, map[[2]int32]bool{{0, 0}: true})
			a.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			a.command("scoreboard objectives add Keys dummy", "commands.scoreboard.objectives.add.success")
			a.command("scoreboard objectives add Frames minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			a.waitForEntityTicks([2]int32{0, 0})
			a.waitPlayerFrames("Frames", 3)
			sample := func(flags byte, running bool) {
				t.Helper()
				a.command("function keypin:reset", "commands.function.scheduled.single")
				a.waitPlayerFrames("Frames", 2)
				got := a.playerScore("Keys")
				held := int64(flags & 127)
				want := held | ((127 ^ held) << 7)
				if held&15 == 15 {
					want |= 1 << 14
				}
				if held&0x63 == 0x21 {
					want |= 1 << 15
				}
				if running {
					want |= 1 << 16
				}
				if got != want {
					t.Errorf("keys=%02x running=%v got %#x want %#x", flags, running, got, want)
				}
			}
			check := func(flags byte, running bool) {
				t.Helper()
				sendChatWirePacket(t, a.peer, server.IDPlayPlayerInputSB, []byte{flags})
				sample(flags, running)
			}
			sample(0, false)
			for flag := range 256 {
				check(byte(flag), false)
			}
			sprint := func(action int32) {
				var b protocol.Buffer
				b.VarInt(a.peer.EntityID)
				b.VarInt(action)
				b.VarInt(0)
				sendChatWirePacket(t, a.peer, server.IDPlayPlayerCommandSB, b.Bytes())
			}
			sprint(1)
			check(0, true)
			check(0x40, true)
			sprint(2)
			check(0x40, false)
			check(0x75, false)
			// Changing Shift via an interaction does not update the held keys.
			var interact protocol.Buffer
			interact.VarInt(2147483647)
			interact.VarInt(0)
			interact.Byte(0)
			interact.Bool(false)
			sendChatWirePacket(t, a.peer, server.IDPlayInteractSB, interact.Bytes())
			sample(0x75, false)
			if err := a.peer.Command("kill @s"); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			wait := func(id int32) {
				t.Helper()
				if _, err := a.peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == id }); err != nil {
					t.Fatalf("packet %x: %v", id, err)
				}
			}
			wait(server.IDPlayCombatDeath)
			sendChatWirePacket(t, a.peer, server.IDPlayClientStatusSB, []byte{0})
			wait(server.IDPlayRespawn)
			wait(server.IDPlaySyncPos)
			sample(0, false)
			check(0x3a, false)
			sendChatWirePacket(t, a.peer, server.IDPlayPlayerLoadedSB, nil)
			sample(0x3a, false)
			check(0, false)
		})
	}
}
