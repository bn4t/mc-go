//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestColdAbsorptionWireParity(t *testing.T) {
	jar := blackboxJar(t)
	port, ok := freePort()
	if !ok {
		t.Skip("loopback unavailable")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	const freshName = "AbsorbControl"
	props := map[string]string{"gamemode": "adventure", "view-distance": "2", "simulation-distance": "2", "generate-structures": "false"}
	ops := map[string]string{"ops.json": opsJSONFor(fractionalAbsorptionName, freshName)}
	sourceDir := t.TempDir()
	addr, say, wait := vanillaConsole(t, jar, port, props, ops, sourceDir)
	seedPos := [3]float64{8.5, -60, -8.5}
	seedFractionalAbsorption(t, ctx, addr, seedPos)
	say("stop")
	if code := wait(); code != 0 {
		t.Fatalf("official source exited %d:\n%s", code, vanillaLogTailText(sourceDir))
	}
	source := filepath.Join(sourceDir, "world")
	checkFractionalAbsorptionFile(t, source, "stopped native source", seedPos)
	if t.Failed() {
		return
	}

	run := func(t *testing.T, addr string) {
		cold := compactSaveOpen(t, ctx, addr, 776, fractionalAbsorptionName)
		defer cold.Close()
		checkColdAbsorptionWire(t, ctx, cold, true)
		checkFractionalAbsorptionJoin(t, ctx, cold, "cold native-file join", seedPos)

		fresh := compactSaveOpen(t, ctx, addr, 776, freshName)
		defer fresh.Close()
		checkColdAbsorptionWire(t, ctx, fresh, false)
		d := movingBorderDriver{t: t, ctx: ctx, client: fresh}
		if !fractionalAbsorptionStateMatches(&d, "if data entity @s {AbsorptionAmount:0.0f}") {
			t.Error("fresh player has nonzero absorption")
		}
		capArgs := movingBorderReply(t, d.command("attribute @s minecraft:max_absorption get"), "commands.attribute.value.get.success")
		if len(capArgs) != 3 {
			t.Fatalf("fresh max-absorption args %#v", capArgs)
		}
		wrapped, _ := capArgs[2].(map[string]any)
		if maximum, err := strconv.ParseFloat(fmt.Sprint(wrapped[""]), 64); err != nil || maximum != 0 {
			t.Errorf("fresh max-absorption value = %#v, want 0", capArgs[2])
		}
	}

	t.Run("vanilla", func(t *testing.T) {
		dir := t.TempDir()
		copyFractionalAbsorptionWorld(t, source, filepath.Join(dir, "world"), "official cold input")
		port, ok := freePort()
		if !ok {
			t.Fatal("no second official listen port")
		}
		addr, stop := startVanillaInDir(t, jar, port, props, ops, dir)
		defer stop()
		run(t, addr)
	})
	t.Run("mcgo", func(t *testing.T) {
		world := filepath.Join(t.TempDir(), "world")
		copyFractionalAbsorptionWorld(t, source, world, "Go cold input")
		_, addr, stop := nativeSavePublicServer(t, world)
		defer stop()
		run(t, addr)
	})
}

const coldAbsorptionFrameObjective = "AbsorbWireFrame"

func checkColdAbsorptionWire(t *testing.T, ctx context.Context, c *conformance.PlayClient, restored bool) {
	t.Helper()
	var trace []string
	var count, effectAt, poolAt, capAt, firstAttrsAt, loadedAt, healthAt, xpAt, batchAt int
	var pools []float32
	var caps []modeAttr
	var firstAttrIDs []int32
	observe := func(p conformance.Packet) {
		count++
		marker := func(s string, args ...any) {
			trace = append(trace, fmt.Sprintf("%d:"+s, append([]any{count}, args...)...))
		}
		switch p.ID {
		case server.IDPlayJoinGame:
			marker("Join")
		case server.IDPlaySyncPos:
			marker("SyncPos")
		case server.IDPlaySetHealth:
			if healthAt == 0 {
				healthAt = count
			}
			marker("Health")
		case server.IDPlaySetExperience:
			if xpAt == 0 {
				xpAt = count
			}
			marker("XP")
		case server.IDPlayChunkBatchStart:
			if batchAt == 0 {
				batchAt = count
			}
			marker("BatchStart")
		case server.IDPlayChunkBatchDone:
			marker("BatchFinish")
		case server.IDPlayEntityMetadata, server.IDPlayUpdateAttributes, server.IDPlayUpdateMobEffect:
			r := bytes.NewReader(p.Data)
			eid, err := protocol.ReadVarInt(r)
			if err != nil {
				t.Fatalf("packet %x entity: %v", p.ID, err)
			}
			if eid != c.EntityID {
				return
			}
			switch p.ID {
			case server.IDPlayEntityMetadata:
				metadata, err := readCompatMetadata(r)
				if err != nil {
					t.Fatalf("own metadata %x: %v", p.Data, err)
				}
				marker("metadata %v (%x)", metadata, p.Data)
				if raw, found := metadata[17]; found {
					pool, ok := raw.(float32)
					if !ok {
						t.Fatalf("own player metadata index 17 = %T %v, want Float", raw, raw)
					}
					pools = append(pools, pool)
					poolAt = count
				}
			case server.IDPlayUpdateAttributes:
				var ids []int32
				for _, attr := range parseModeAttrs(t, p.Data) {
					ids = append(ids, attr.id)
					if attr.id == 22 { // minecraft:max_absorption in protocol 776.
						marker("max_absorption base=%g mods=%v", attr.base, attr.mods)
						caps = append(caps, attr)
						capAt = count
					}
				}
				if firstAttrsAt == 0 {
					firstAttrsAt, firstAttrIDs = count, ids
				}
				marker("attributes %v", ids)
			case server.IDPlayUpdateMobEffect:
				effect, err := protocol.ReadVarInt(r)
				if err != nil {
					t.Fatalf("effect %x: %v", p.Data, err)
				}
				if effect == 21 && effectAt == 0 { // minecraft:absorption in protocol 776.
					effectAt = count
				}
				marker("effect id=%d", effect)
			}
		}
	}
	for _, p := range c.InitialPackets() {
		observe(p)
	}
	loadedAt = count
	trace = append(trace, "PlayerLoaded sent")
	var first int32
	haveFirst := false
	frameCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	if restored {
		create := "scoreboard objectives add " + coldAbsorptionFrameObjective + " minecraft.custom:minecraft.play_time"
		if err := c.Command(create); err != nil {
			t.Fatal(err)
		}
		var created bool
		err := compactSaveFence(frameCtx, c, "cold-absorption-setup", func(p conformance.Packet) {
			observe(p)
			if p.ID == server.IDPlaySystemChatCB {
				key, _, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
				created = created || (ok && key == "commands.scoreboard.objectives.add.success")
			}
		})
		if err != nil || !created {
			t.Fatalf("player frame objective creation receipt=%t error=%v", created, err)
		}
	}
	for i := 1; ; i++ {
		cmd := "scoreboard players get @s " + coldAbsorptionFrameObjective
		if err := c.Command(cmd); err != nil {
			t.Fatal(err)
		}
		var frame int32
		haveFrame := false
		token := fmt.Sprintf("cold-absorption-fence-%d", i)
		err := compactSaveFence(frameCtx, c, token, func(p conformance.Packet) {
			observe(p)
			if p.ID != server.IDPlaySystemChatCB {
				return
			}
			key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
			if !ok || key != "commands.scoreboard.players.get.success" || len(args) != 3 {
				return
			}
			wrapped, _ := args[1].(map[string]any)
			frame, haveFrame = wrapped[""].(int32)
			if len(wrapped) != 1 || !haveFrame {
				t.Fatalf("invalid Play Time score %#v", args[1])
			}
		})
		if err != nil {
			t.Fatalf("frame fence for %s: %v; trace=%v", c.Username(), err, trace)
		}
		if haveFrame && !haveFirst {
			first, haveFirst = frame, true
		} else if haveFrame && frame >= first+2 {
			t.Logf("%s entity=%d player frames %d→%d trace=%v", c.Username(), c.EntityID, first, frame, trace)
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !restored {
		if effectAt != 0 || len(pools) != 0 || len(caps) != 0 {
			t.Errorf("fresh zero-absorption join sent effect at %d, index-17 pools %v or cap entries %v", effectAt, pools, caps)
		}
		if batchAt == 0 || firstAttrsAt <= batchAt {
			t.Errorf("fresh join initial batch at %d and attributes at %d, want attributes after batch start", batchAt, firstAttrsAt)
		}
		return
	}
	if !slices.Equal(pools, []float32{fractionalAbsorptionPool}) {
		t.Errorf("cold own player metadata pools %v, want one Float %g at index 17", pools, fractionalAbsorptionPool)
	}
	wantMod := modeMod{key: "minecraft:effect.absorption", amount: 4, op: 0}
	if len(caps) != 1 || caps[0].base != 0 || !slices.Equal(caps[0].mods, []modeMod{wantMod}) {
		t.Errorf("cold own max-absorption entries %v, want base 0 with one %+v", caps, wantMod)
	}
	slices.Sort(firstAttrIDs)
	if !slices.Equal(firstAttrIDs, []int32{8, 13, 22, 26}) {
		t.Errorf("cold first own attribute IDs %v, want [8 13 22 26]", firstAttrIDs)
	}
	if effectAt == 0 || effectAt >= poolAt || poolAt >= capAt || capAt != firstAttrsAt ||
		capAt > loadedAt || loadedAt >= healthAt || healthAt >= xpAt || xpAt >= batchAt {
		t.Errorf("cold order effect=%d metadata=%d cap=%d firstAttrs=%d LoadedAfter=%d health=%d xp=%d batch=%d",
			effectAt, poolAt, capAt, firstAttrsAt, loadedAt, healthAt, xpAt, batchAt)
	}
}
