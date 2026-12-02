//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const fractionalFoodName = "SavedFoodFloat"
const fractionalFoodSaturation float32 = 0.4
const fractionalFoodExhaustion float32 = 1.5

var fractionalFoodSeedPos = [3]float64{0.5, -60, 0.5}
var fractionalFoodWritePos = [3]float64{1.5, -60, 0.5}

type fractionalFoodWire struct {
	health     float32
	food       int32
	saturation float32
}

func readFractionalFoodWire(t *testing.T, body []byte) fractionalFoodWire {
	t.Helper()
	r := protocol.NewPacketReader(body)
	health, healthErr := r.Float()
	food, foodErr := r.VarInt()
	saturation, saturationErr := r.Float()
	if healthErr != nil || foodErr != nil || saturationErr != nil || r.Remaining() != 0 {
		t.Fatalf("malformed Set Health %x", body)
	}
	return fractionalFoodWire{health, food, saturation}
}

func checkFractionalFoodFile(t *testing.T, world, label string, wantPos [3]float64) {
	t.Helper()
	data := readPlayerSaveNBT(t, world, fractionalFoodName)
	saturation, satOK := data["foodSaturationLevel"].(float32)
	exhaustion, exOK := data["foodExhaustionLevel"].(float32)
	pos, _ := data["Pos"].(nbt.List)
	t.Logf("%s Pos=%#v foodLevel=%T %v saturation=%T %v (0x%08x) exhaustion=%T %v (0x%08x)", label, pos,
		data["foodLevel"], data["foodLevel"], data["foodSaturationLevel"], data["foodSaturationLevel"], math.Float32bits(saturation),
		data["foodExhaustionLevel"], data["foodExhaustionLevel"], math.Float32bits(exhaustion))
	if data["foodLevel"] != int32(20) || !satOK || saturation != fractionalFoodSaturation || !exOK || exhaustion != fractionalFoodExhaustion {
		t.Errorf("%s food fields, want TagInt food20, TagFloat saturation=%g and exhaustion=%g", label, fractionalFoodSaturation, fractionalFoodExhaustion)
	}
	if pos.Elem != nbt.TagDouble || !slices.Equal(pos.Items, []any{wantPos[0], wantPos[1], wantPos[2]}) {
		t.Errorf("%s position, want TagDouble list %v", label, wantPos)
	}
}

func TestFractionalFoodNativeSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	port, ok := freePort()
	if !ok {
		t.Skip("loopback unavailable")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	props := map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2", "generate-structures": "false"}
	files := map[string]string{"ops.json": opsJSONFor(fractionalFoodName)}
	sourceDir := t.TempDir()
	addr, say, wait := vanillaConsole(t, jar, port, props, files, sourceDir)
	prepareFractionalFoodSave(t, addr)
	say("stop")
	if code := wait(); code != 0 {
		t.Fatalf("official source exited %d:\n%s", code, vanillaLogTailText(sourceDir))
	}
	source := filepath.Join(sourceDir, "world")
	checkFractionalFoodFile(t, source, "official writer", fractionalFoodSeedPos)
	if t.Failed() {
		return
	}

	world := filepath.Join(t.TempDir(), "world")
	cpWorld(t, source, world)
	runtime, addr, stop := nativeSavePublicServer(t, world)
	defer stop()
	c := compactSaveOpen(t, ctx, addr, 776, fractionalFoodName)
	defer c.Close()
	checkFractionalFoodJoin(t, ctx, c, "Go cold join", fractionalFoodSeedPos, false)
	pos := fractionalFoodWritePos
	if err := c.Command(fmt.Sprintf("tp @s %g %g %g", pos[0], pos[1], pos[2])); err != nil {
		t.Fatal(err)
	}
	mixedWait(t, c, func(p conformance.Packet) bool { return fractionalFoodPosition(p, pos) })
	if err := runtime.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	checkFractionalFoodFile(t, world, "Go SaveWorld", pos)
	if t.Failed() {
		return
	}

	// Copy the completed flush before any logout or shutdown writes.
	readbackDir := t.TempDir()
	cpWorld(t, world, filepath.Join(readbackDir, "world"))
	_ = c.Close()
	stop()
	port, ok = freePort()
	if !ok {
		t.Fatal("no loopback port for official cold readback")
	}
	addr, stopVanilla := startVanillaInDir(t, jar, port, props, files, readbackDir)
	defer stopVanilla()
	readback := compactSaveOpen(t, ctx, addr, 776, fractionalFoodName)
	defer readback.Close()
	checkFractionalFoodJoin(t, ctx, readback, "official cold join", pos, true)
}

func prepareFractionalFoodSave(t *testing.T, addr string) {
	t.Helper()
	conn, pr, pw := joinPlayBlackbox(t, addr, fractionalFoodName)
	defer conn.Close()
	awaitPlayReadyBlackbox(t, "fractional food seed", conn, pr, pw)
	sink := newChatSinkTP(pr, pw)
	healthPrefix := fmt.Sprintf("%#x:", server.IDPlaySetHealth)
	var cookieWire bool
	collect := func(marker string) []string {
		deadline := time.Now().Add(12 * time.Second)
		var packets []string
		for !structureSaidBB(packets, marker) && time.Now().Before(deadline) {
			for _, packet := range sink.take() {
				packets = append(packets, packet)
				if body, ok := strings.CutPrefix(packet, healthPrefix); ok {
					got := readFractionalFoodWire(t, []byte(body))
					if got == (fractionalFoodWire{20, 20, fractionalFoodSaturation}) {
						cookieWire = true
						t.Logf("official cookie Set Health %+v (saturation bits 0x%08x)", got, math.Float32bits(got.saturation))
					}
				}
			}
			if !structureSaidBB(packets, marker) {
				time.Sleep(10 * time.Millisecond)
			}
		}
		if !structureSaidBB(packets, marker) {
			t.Fatalf("missing food probe receipt %s (%s)", marker, sink.health())
		}
		return packets
	}
	expect := func(condition, marker string) {
		t.Helper()
		sendCommand(t, pw, "execute "+condition+" run say "+marker)
		sendCommand(t, pw, "say "+marker+"END")
		if !structureSaidBB(collect(marker+"END"), marker) {
			t.Fatalf("missing food state %s: %s", marker, condition)
		}
	}
	setupPlayerTickBarrierBB(t, pw)
	sendCommand(t, pw, "gamerule minecraft:spawn_mobs false")
	sendCommand(t, pw, "gamerule minecraft:natural_health_regeneration false")
	sendCommand(t, pw, "tp @s 0.5 -60 0.5 0 0")
	expect(`if entity @s[gamemode=survival,x=0.5,y=-60,z=0.5,distance=..0.01] if data entity @s {foodLevel:20,foodSaturationLevel:5.0f,foodExhaustionLevel:0.0f}`, "FOODSAVEINITIAL")
	var sequence int32
	drink := func(duration, amplifier, settleTicks int, marker string) {
		sendCommand(t, pw, fmt.Sprintf(`item replace entity @s weapon.mainhand with minecraft:potion[minecraft:potion_contents={custom_effects:[{id:"minecraft:hunger",duration:%d,amplifier:%d}]}]`, duration, amplifier))
		expect(`if items entity @s weapon.mainhand minecraft:potion`, marker+"HELD")
		sequence++
		sendUseItemAim(t, pw, 0, sequence, 0, 0)
		waitPlayerTicksBB(t, pw, collect, marker, settleTicks)
	}
	drink(25, 199, 70, "FOODDRAIN")
	expect(`if items entity @s weapon.mainhand minecraft:glass_bottle if data entity @s {foodLevel:19,foodSaturationLevel:0.0f,foodExhaustionLevel:1.0f} unless data entity @s {active_effects:[{id:"minecraft:hunger"}]}`, "FOODSAVEBUDGET")
	drink(4, 24, 45, "FOODFRACTION")
	expect(`if items entity @s weapon.mainhand minecraft:glass_bottle if data entity @s {foodLevel:19,foodSaturationLevel:0.0f,foodExhaustionLevel:1.5f} unless data entity @s {active_effects:[{id:"minecraft:hunger"}]}`, "FOODSAVEEXHAUSTION")
	sendCommand(t, pw, "item replace entity @s weapon.mainhand with minecraft:cookie")
	expect(`if items entity @s weapon.mainhand minecraft:cookie`, "FOODSAVECOOKIE")
	sequence++
	sendUseItemAim(t, pw, 0, sequence, 0, 0)
	waitPlayerTicksBB(t, pw, collect, "FOODCOOKIEEATEN", 45)
	expect(`unless items entity @s weapon.mainhand minecraft:cookie if data entity @s {foodLevel:20,foodSaturationLevel:0.4f,foodExhaustionLevel:1.5f} unless data entity @s {active_effects:[{id:"minecraft:hunger"}]}`, "FOODSAVEFRACTIONAL")
	if !cookieWire {
		t.Fatal("official cookie did not send Set Health with saturation 0.4")
	}
	t.Log("official live NBT confirms food20, saturation0.4, exhaustion1.5 and no active Hunger")
	sendCommand(t, pw, "save-all flush")
	sendCommand(t, pw, "say FOODSAVEFLUSHED")
	saved := slices.ContainsFunc(collect("FOODSAVEFLUSHED"), func(line string) bool {
		key, _, ok := componentArgs(line)
		return ok && key == "commands.save.success"
	})
	if !saved {
		t.Fatal("missing official save-all flush receipt")
	}
}

func checkFractionalFoodJoin(t *testing.T, ctx context.Context, c *conformance.PlayClient, label string, pos [3]float64, waitForVitals bool) {
	t.Helper()
	var food []fractionalFoodWire
	var atPosition bool
	for _, p := range c.InitialPackets() {
		if p.ID == server.IDPlaySetHealth {
			food = append(food, readFractionalFoodWire(t, p.Data))
		}
		atPosition = atPosition || fractionalFoodPosition(p, pos)
	}
	if !atPosition {
		t.Errorf("%s missing initial Sync Position at %v", label, pos)
	}
	// Official may publish vitals on the first player tick after readiness.
	if waitForVitals && len(food) == 0 {
		p := mixedWait(t, c, func(p conformance.Packet) bool { return p.ID == server.IDPlaySetHealth })
		food = append(food, readFractionalFoodWire(t, p.Data))
	}
	t.Logf("%s initial position=%v confirmed=%t, Set Health=%+v", label, pos, atPosition, food)
	if want := []fractionalFoodWire{{20, 20, fractionalFoodSaturation}}; !slices.Equal(food, want) {
		t.Errorf("%s Set Health packets=%+v, want %+v", label, food, want)
	}
	d := movingBorderDriver{t: t, ctx: ctx, client: c}
	const token = "fractional-food-live"
	cmd := fmt.Sprintf(`execute if entity @s[gamemode=survival,x=%g,y=%g,z=%g,distance=..0.01] if data entity @s {foodLevel:20,foodSaturationLevel:0.4f,foodExhaustionLevel:1.5f} unless data entity @s {active_effects:[{id:"minecraft:hunger"}]} run tellraw @s "%s"`, pos[0], pos[1], pos[2], token)
	if !slices.ContainsFunc(d.command(cmd), func(p conformance.Packet) bool { return compactSaveLiteralToken(p, token) }) {
		t.Errorf("%s missing live position and food20/saturation0.4/exhaustion1.5 receipt without Hunger", label)
	}
}

func fractionalFoodPosition(p conformance.Packet, pos [3]float64) bool {
	if p.ID != server.IDPlaySyncPos {
		return false
	}
	x, y, z, ok := parseSyncPos(p.Data)
	return ok && [3]float64{x, y, z} == pos
}
