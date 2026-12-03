//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"math"
	"os"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const actorMovementModePlayer = "ModeMoves"

type actorMoveModeCase struct {
	name                 string
	mode                 int32
	sprint               bool
	wantStatBefore       int32
	wantExhaustionBefore uint32
	wantExhaustionAfter  uint32
}

func TestActorMovementStatsParity(t *testing.T) {
	if os.Getenv(targetProp) != "" {
		t.Skip("movement mode parity requires local server defaults")
	}
	// Java 26.2 stores these exact TAG_Float bits for a 50 cm Survival sprint.
	const sprintExhaustion uint32 = 0x3d4ccccc
	survivalSprint := actorMoveModeCase{
		name:                "survival",
		mode:                server.GameModeSurvival,
		sprint:              true,
		wantExhaustionAfter: sprintExhaustion,
	}
	for _, worldDefault := range []struct {
		name  string
		mode  int32
		cases []actorMoveModeCase
	}{
		{"survival", server.GameModeSurvival, []actorMoveModeCase{
			survivalSprint,
			{
				name:                 "creative",
				mode:                 server.GameModeCreative,
				sprint:               true,
				wantStatBefore:       50,
				wantExhaustionBefore: sprintExhaustion,
				wantExhaustionAfter:  sprintExhaustion,
			},
			{
				name:                 "spectator",
				mode:                 server.GameModeSpectator,
				wantExhaustionBefore: sprintExhaustion,
				wantExhaustionAfter:  sprintExhaustion,
			},
		}},
		{"spectator", server.GameModeSpectator, []actorMoveModeCase{survivalSprint}},
	} {
		t.Run("world-default="+worldDefault.name, func(t *testing.T) {
			targets := requireBlackboxFiles(t,
				map[string]string{"gamemode": worldDefault.name, "force-gamemode": "false", "view-distance": "2", "simulation-distance": "2"},
				map[string]string{"ops.json": opsJSONFor(actorMovementModePlayer)},
				func(s *server.Server) {
					s.GameMode = byte(worldDefault.mode)
					s.ViewDistance, s.SimulationDistance = 2, 2
					s.OpsRequired = true
					s.SetOpLevel(actorMovementModePlayer, 4)
				})
			defer targets.cleanup()
			for _, leg := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
				t.Run(leg.name, func(t *testing.T) {
					checkActorMovementModes(t, leg.addr, worldDefault.mode, worldDefault.cases)
				})
			}
		})
	}
}

func checkActorMovementModes(t *testing.T, addr string, worldDefault int32, cases []actorMoveModeCase) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	client := compactSaveOpen(t, ctx, addr, 776, actorMovementModePlayer)
	defer client.Close()
	var joins int
	for _, p := range client.InitialPackets() {
		if p.ID == server.IDPlayJoinGame {
			mode, _ := readJoinGameModes(t, protocol.Packet{ID: p.ID, Data: p.Data})
			if mode != worldDefault {
				t.Fatalf("initial Join mode=%d, want world default %d", mode, worldDefault)
			}
			joins++
		}
	}
	if joins != 1 {
		t.Fatalf("initial Join count=%d, want 1", joins)
	}
	driver := movingBorderDriver{t: t, ctx: ctx, client: client}
	movingBorderReply(t, driver.command("fill -2 161 -2 3 161 2 minecraft:stone"), "commands.fill.success")
	movingBorderReply(t, driver.command("gamerule minecraft:natural_health_regeneration false"), "commands.gamerule.set")
	move := func(x float64) {
		t.Helper()
		if err := client.Move(x, 162, .5, 0, 0, true); err != nil {
			t.Fatal(err)
		}
	}
	sprintAction := func(action int32) {
		t.Helper()
		var body protocol.Buffer
		body.VarInt(client.EntityID)
		body.VarInt(action)
		body.VarInt(0)
		mixedSend(t, client, server.IDPlayPlayerCommandSB, body.Bytes())
	}
	statTotals := make(map[int32]int32)
	stats := func(phase string, tracked int32) bool {
		t.Helper()
		var present bool
		for _, row := range giveAwardStats(t, client, phase, func(conformance.Packet) {}) {
			if row.cat != 8 { // minecraft:custom
				continue
			}
			statTotals[row.id] = row.val
			if row.id != tracked {
				continue
			}
			if present {
				t.Fatalf("%s: duplicate Award Statistics row for custom stat %d", phase, tracked)
			}
			present = true
		}
		return present
	}
	currentMode := worldDefault
	for i, step := range cases {
		if step.mode != currentMode {
			movingBorderReply(t, driver.command("gamemode "+step.name+" @s"), "commands.gamemode.success.self")
			currentMode = step.mode
		}
		sprintAction(2) // Stop sprinting before the shared baseline.
		movingBorderReply(t, driver.command("tp @s 0.5 162 0.5 0 0"), "commands.teleport.success.location.single")
		move(.5)
		before := queryActorMoveExhaustion(t, client, int32(2*i+1), step.mode, .5)
		name := "walk_one_cm"
		if step.sprint {
			name = "sprint_one_cm"
		}
		statID, ok := server.CustomStatIDs[name]
		if !ok {
			t.Fatalf("missing custom statistic %q", name)
		}
		stats(step.name+" before movement", statID)
		startCount := statTotals[statID]
		if step.sprint {
			sprintAction(1) // Start sprinting before the measured move.
		}
		move(1)
		after := queryActorMoveExhaustion(t, client, int32(2*i+2), step.mode, 1)
		present := stats(step.name+" after movement", statID)
		endCount := statTotals[statID]
		if !present || startCount != step.wantStatBefore || endCount-startCount != 50 {
			t.Errorf("actor %s: minecraft.custom:minecraft.%s receipt=%t total=%d→%d, want a receipt and %d→%d",
				step.name, name, present, startCount, endCount, step.wantStatBefore, step.wantStatBefore+50)
		}
		beforeBits, afterBits := math.Float32bits(before), math.Float32bits(after)
		if beforeBits != step.wantExhaustionBefore || afterBits != step.wantExhaustionAfter {
			t.Errorf("actor %s: foodExhaustionLevel bits 0x%08x→0x%08x, want 0x%08x→0x%08x",
				step.name, beforeBits, afterBits, step.wantExhaustionBefore, step.wantExhaustionAfter)
		}
	}
}

func queryActorMoveExhaustion(t *testing.T, client *conformance.PlayClient, tx, mode int32, x float64) float32 {
	t.Helper()
	var query protocol.Buffer
	query.VarInt(tx)
	query.VarInt(client.EntityID)
	mixedSend(t, client, server.IDPlayEntityTagQuerySB, query.Bytes())
	var data *bytes.Reader
	mixedWait(t, client, func(p conformance.Packet) bool {
		if p.ID == server.IDPlaySyncPos {
			t.Logf("position correction before owner Tag Query %d: %x", tx, p.Data)
		}
		if p.ID != server.IDPlayTagQueryCB {
			return false
		}
		data = bytes.NewReader(p.Data)
		id, err := protocol.ReadVarInt(data)
		if err != nil || id != tx {
			t.Fatalf("owner Tag Query Response transaction=%d, error=%v, want %d", id, err, tx)
		}
		return true
	})
	root, err := nbt.ReadUnnamed(data)
	tag, ok := root.(map[string]any)
	if err != nil || !ok || data.Len() != 0 {
		t.Fatalf("owner Tag Query %d value=%T trailing=%d error=%v", tx, root, data.Len(), err)
	}
	pos, _ := tag["Pos"].(nbt.List)
	ground, groundOK := tag["OnGround"].(int8)
	expectedPos := []any{x, float64(162), .5}
	validGround := groundOK && (ground == 1 || ground == 0 && mode == server.GameModeSpectator)
	if got := tag["playerGameType"]; got != mode || !validGround || pos.Elem != nbt.TagDouble || !slices.Equal(pos.Items, expectedPos) {
		t.Fatalf("owner Tag Query %d mode=%v Pos=%v OnGround=%v, want mode=%d exact supported pose at x=%g", tx, got, tag["Pos"], tag["OnGround"], mode, x)
	}
	exhaustion, ok := tag["foodExhaustionLevel"].(float32)
	if !ok {
		t.Fatalf("owner Tag Query %d foodExhaustionLevel=%#v, want TAG_Float", tx, tag["foodExhaustionLevel"])
	}
	t.Logf("owner Tag Query %d confirmed mode=%d Pos=%v OnGround=%d exhaustion=%g", tx, mode, pos.Items, ground, exhaustion)
	return exhaustion
}
