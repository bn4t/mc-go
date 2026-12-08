package blackbox

import (
	"fmt"
	"strconv"
	"testing"

	"mc-go/conformance"
)

func TestStriderLavaExitParity(t *testing.T) {
	const player = "StriderProbe"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(player)}, nil)
	defer targets.cleanup()

	const disguisedChat = 0x21
	const strider = "@e[type=minecraft:strider,tag=LavaExit,limit=1]"
	const warmSpeed = float64(float32(0.175))
	const coldSpeed = warmSpeed * (1 + float64(float32(-0.34)))
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, player)
			witness := func(condition string) {
				t.Helper()
				const marker = "STRIDER_LAVA_EXIT"
				var lines []string
				for _, packet := range capturePlayCommand(t, peer, "execute "+condition+" run say "+marker, disguisedChat) {
					lines = append(lines, fmt.Sprintf("%#x:%s", packet.ID, packet.Data))
				}
				if !structureSaidBB(lines, marker) {
					t.Fatalf("missing position or block witness for %s", condition)
				}
			}
			assertSpeed := func(t *testing.T, peer *conformance.PlayClient, want float64) {
				t.Helper()
				for _, packet := range capturePlayCommand(t, peer, "attribute "+strider+" minecraft:movement_speed get") {
					key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", packet.ID, packet.Data))
					if !ok || key != "commands.attribute.value.get.success" || len(args) != 3 {
						continue
					}
					value, _ := args[2].(map[string]any)
					got, err := strconv.ParseFloat(fmt.Sprint(value[""]), 64)
					if err != nil || got != want {
						t.Fatalf("effective speed=%.17g, want %.17g, error %v", got, want, err)
					}
					return
				}
				t.Fatal("no typed effective speed response")
			}
			capturePlayCommand(t, peer, "tick freeze")
			capturePlayCommand(t, peer, "fill 8 -62 10 8 -61 10 minecraft:stone")
			capturePlayCommand(t, peer, `summon minecraft:strider 8.5 -60.0 10.5 {Tags:["LavaExit"]}`)
			stepBorderTicks(t, peer, 3)
			assertSpeed(t, peer, coldSpeed)
			capturePlayCommand(t, peer, "setblock 8 -61 10 minecraft:lava")
			witness("if block 8 -61 10 minecraft:lava")
			stepBorderTicks(t, peer, 3)
			witness("at " + strider + " if block ~ ~ ~ minecraft:lava")
			assertSpeed(t, peer, warmSpeed)

			capturePlayCommand(t, peer, "fill 8 -62 10 8 -61 10 minecraft:stone")
			capturePlayCommand(t, peer, "tp "+strider+" 8.5 -60.0 10.5 0 0")
			witness("if block 8 -61 10 minecraft:stone if block 8 -60 10 minecraft:air if entity @e[type=minecraft:strider,tag=LavaExit,nbt={Pos:[8.5d,-60.0d,10.5d]}]")
			assertSpeed(t, peer, warmSpeed)
			stepBorderTicks(t, peer, 1)
			t.Run("first_dry_tick", func(t *testing.T) { assertSpeed(t, peer, warmSpeed) })
			stepBorderTicks(t, peer, 1)
			assertSpeed(t, peer, coldSpeed)
		})
	}
}
