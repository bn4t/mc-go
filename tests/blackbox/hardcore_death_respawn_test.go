//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const hardcoreDeathActor, hardcoreDeathWatcher = "HardcoreActor", "HardcoreWatcher"

func TestHardcoreDeathRespawnParity(t *testing.T) {
	jar := blackboxJar(t)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	port := func(t *testing.T) int {
		t.Helper()
		p, ok := freePort()
		if !ok {
			t.Skip("loopback unavailable")
		}
		return p
	}
	props := map[string]string{
		"gamemode": "survival", "view-distance": "2", "simulation-distance": "2", "generate-structures": "false", "hardcore": "true",
	}
	sourceDir := t.TempDir()
	addr, say, wait := vanillaConsole(t, jar, port(t), props, nil, sourceDir)
	seed := compactSaveOpen(t, ctx, addr, 776, "HardcoreSeed")
	requireHardcoreSurvivalJoin(t, seed)
	_ = seed.Close()
	say("save-all flush")
	say("stop")
	if code := wait(); code != 0 {
		t.Fatalf("official seed stop exit %d:\n%s", code, vanillaLogTailText(sourceDir))
	}
	source := filepath.Join(sourceDir, "world")
	if value := readWorldDifficultySettings(t, source)["hardcore"]; value != int8(1) {
		t.Fatalf("official seed level.dat hardcore=%#v, want TAG_Byte 1", value)
	}
	t.Log("stopped official seed level.dat has hardcore TAG_Byte=1")

	props["hardcore"] = "false" // Imported world setting owns this observation.
	ops := map[string]string{"ops.json": opsJSONFor(hardcoreDeathActor, hardcoreDeathWatcher)}
	t.Run("official", func(t *testing.T) {
		dir := t.TempDir()
		copyVerifiedNormalColdWorld(t, source, filepath.Join(dir, "world"), "official hardcore input")
		addr, stop := startVanillaInDir(t, jar, port(t), props, ops, dir)
		defer stop()
		checkHardcoreDeathRespawn(t, ctx, addr)
	})
	t.Run("mc-go", func(t *testing.T) {
		world := filepath.Join(t.TempDir(), "world")
		copyVerifiedNormalColdWorld(t, source, world, "Go hardcore input")
		addr := startMcGoCfg(t, port(t), func(s *server.Server) {
			s.WorldDir = world
			s.GameMode = server.GameModeSurvival
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.OpsRequired = true
			s.SetOpLevel(hardcoreDeathActor, 4)
			s.SetOpLevel(hardcoreDeathWatcher, 4)
		})
		checkHardcoreDeathRespawn(t, ctx, addr)
	})
}

func requireHardcoreSurvivalJoin(t *testing.T, c *conformance.PlayClient) {
	t.Helper()
	for _, p := range c.InitialPackets() {
		if p.ID != server.IDPlayJoinGame {
			continue
		}
		r := protocol.NewPacketReader(p.Data)
		entity, entityErr := r.Int()
		flag, flagErr := r.Bool()
		mode, _ := readJoinGameModes(t, protocol.Packet{ID: p.ID, Data: p.Data})
		if entityErr != nil || flagErr != nil || entity != c.EntityID || !flag || mode != server.GameModeSurvival {
			t.Fatalf("%s Join Game entity=%d hardcore=%t mode=%d errors=%v/%v", c.Username(), entity, flag, mode, entityErr, flagErr)
		}
		t.Logf("%s Join Game entity=%d hardcore=true mode=%d", c.Username(), entity, mode)
		return
	}
	t.Fatalf("%s Join Game missing", c.Username())
}

func checkHardcoreDeathRespawn(t *testing.T, ctx context.Context, addr string) {
	t.Helper()
	victim := compactSaveOpen(t, ctx, addr, 776, hardcoreDeathActor)
	defer victim.Close()
	watcher := compactSaveOpen(t, ctx, addr, 776, hardcoreDeathWatcher)
	defer watcher.Close()
	requireHardcoreSurvivalJoin(t, victim)
	requireHardcoreSurvivalJoin(t, watcher)

	openingRows := []tabListRow{}
	collectOpeningRows := func(p conformance.Packet) {
		openingRows = append(openingRows, fullTabListRows(t, protocol.Packet{ID: p.ID, Data: p.Data})...)
	}
	for _, p := range watcher.InitialPackets() {
		collectOpeningRows(p)
	}
	hardcoreRespawnCommand(t, ctx, watcher, "gamerule minecraft:immediate_respawn false", "commands.gamerule.set", "setup", collectOpeningRows)
	checkTabListMode(t, "watcher opening", hardcoreDeathActor, openingRows, server.GameModeSurvival)
	// A command reply can precede the next player frame. Observe that
	// frame directly, including packets that arrive during either fence.
	const clock = "hcReturn"
	hardcoreRespawnCommand(t, ctx, watcher, "scoreboard objectives add "+clock+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success", "add-clock", nil)
	hardcoreRespawnCommand(t, ctx, watcher, "scoreboard objectives setdisplay sidebar "+clock, "commands.scoreboard.objectives.display.set", "show-clock", nil)
	hardcoreRespawnFence(t, ctx, victim, "owner-setup", nil)
	initialHP, initialMode := hardcoreRespawnState(t, ctx, watcher, hardcoreDeathActor, "initial", nil)
	if initialHP <= 0 || initialMode != server.GameModeSurvival {
		t.Fatalf("initial actor Health=%g mode=%d, want healthy Survival", initialHP, initialMode)
	}

	var aliveOwner, aliveWatcher hardcoreRespawnTrace
	mixedSend(t, victim, server.IDPlayClientStatusSB, []byte{0})
	// Request statistics through the same Client Command handler before issuing kill.
	giveAwardStats(t, victim, "living-request owner", aliveOwner.observe(t, "living-request owner"))
	hardcoreRespawnFence(t, ctx, watcher, "living-request-watcher", aliveWatcher.observe(t, "living-request watcher"))
	liveHP, liveMode := hardcoreRespawnState(t, ctx, watcher, hardcoreDeathActor, "living-request", aliveWatcher.observe(t, "living-request watcher"))
	if len(aliveOwner.packets) != 0 || len(aliveWatcher.packets) != 0 || liveHP != initialHP || liveMode != initialMode {
		t.Fatalf("living request changed state: owner=%v watcher=%v Health=%g mode=%d", aliveOwner.packets, aliveWatcher.packets, liveHP, liveMode)
	}
	t.Log("living hardcore request left the healthy Survival actor and both packet streams unchanged")

	var beforeRequestOwner, beforeRequestWatcher hardcoreRespawnTrace
	hardcoreRespawnCommand(t, ctx, watcher, "kill "+hardcoreDeathActor, "commands.kill.success.single", "kill", beforeRequestWatcher.observe(t, "before request watcher"))
	observeDeadOwner := beforeRequestOwner.observe(t, "before request owner")
	death := mixedWait(t, victim, func(p conformance.Packet) bool {
		observeDeadOwner(p)
		return p.ID == server.IDPlayCombatDeath
	})
	id, err := protocol.NewPacketReader(death.Data).VarInt()
	if err != nil || id != victim.EntityID {
		t.Fatalf("Combat Death owner=%d err=%v, want %d", id, err, victim.EntityID)
	}
	deadHP, deadMode := hardcoreRespawnState(t, ctx, watcher, hardcoreDeathActor, "dead-before-request", beforeRequestWatcher.observe(t, "before request watcher"))
	giveAwardStats(t, victim, "before dead respawn request", observeDeadOwner)
	if deadHP != 0 || deadMode != server.GameModeSurvival || len(beforeRequestOwner.packets) != 0 || len(beforeRequestWatcher.packets) != 0 {
		t.Fatalf("pre-request Health=%g mode=%d owner=%v watcher=%v, want dead Survival with no replacement or mode packets", deadHP, deadMode, beforeRequestOwner.packets, beforeRequestWatcher.packets)
	}
	t.Logf("typed Combat Death for owner entity %d and authoritative zero Health before one request", id)

	var owner, witness hardcoreRespawnTrace
	recordOwner := owner.observe(t, "replacement owner")
	ticks := 0
	var prev int32
	observeOwner := func(packet conformance.Packet) {
		recordOwner(packet)
		if len(owner.respawns) == 0 {
			return
		}
		switch packet.ID {
		case server.IDPlayUpdateScore:
			r := protocol.NewPacketReader(packet.Data)
			who, x := r.String()
			objective, y := r.String()
			score, z := r.VarInt()
			if x != nil || y != nil || z != nil {
				t.Fatal("invalid replacement clock")
			}
			if who == hardcoreDeathActor && objective == clock {
				if ticks > 0 && score != prev+1 {
					t.Fatalf("replacement play time %d after %d", score, prev)
				}
				ticks++
				prev = score
			}
		case server.IDPlaySetHealth:
			if ticks != 1 {
				t.Fatalf("replacement health after %d play-time increments, want one", ticks)
			}
		}
	}
	mixedSend(t, victim, server.IDPlayClientStatusSB, []byte{0})
	mixedWait(t, victim, func(p conformance.Packet) bool {
		observeOwner(p)
		return len(owner.respawns) > 0 && owner.syncs > 0
	})
	mixedSend(t, victim, server.IDPlayPlayerLoadedSB, nil)
	if ticks < 2 {
		mixedWait(t, victim, func(p conformance.Packet) bool { observeOwner(p); return ticks >= 2 })
	}
	hardcoreRespawnFence(t, ctx, victim, "replacement-owner-loaded", observeOwner)
	observeWatcher := witness.observe(t, "replacement watcher")
	hardcoreRespawnFence(t, ctx, watcher, "replacement-watcher-after-owner", observeWatcher)
	returnedHP, returnedMode := hardcoreRespawnState(t, ctx, watcher, hardcoreDeathActor, "replacement-authoritative", observeWatcher)
	watcherHP, watcherMode := hardcoreRespawnState(t, ctx, watcher, hardcoreDeathWatcher, "observer-authoritative", observeWatcher)
	checkHardcoreRespawnPackets(t, owner, witness)
	if returnedHP != 20 || returnedMode != server.GameModeSpectator || watcherHP != 20 || watcherMode != server.GameModeSurvival {
		t.Fatalf("terminal state actor=(%g,%d) watcher=(%g,%d), want healthy Spectator actor and healthy Survival watcher", returnedHP, returnedMode, watcherHP, watcherMode)
	}
}

func checkHardcoreRespawnPackets(t *testing.T, owner, witness hardcoreRespawnTrace) {
	t.Helper()
	want := []int32{
		server.IDPlayAbilitiesCB,
		server.IDPlayRespawn,
		server.IDPlaySyncPos,
		server.IDPlayAbilitiesCB,
		server.IDPlayPlayerInfoUpdate,
		server.IDPlayGameEvent,
		server.IDPlayAbilitiesCB,
		server.IDPlaySetHealth,
	}
	got := make([]int32, len(owner.packets))
	for i, p := range owner.packets {
		got[i] = p.ID
	}
	if !slices.Equal(got, want) {
		t.Fatalf("owner respawn order %x, want %x", got, want)
	}
	respawn := owner.respawns[0]
	if respawn.dim != "minecraft:overworld" || respawn.mode != server.GameModeSurvival || respawn.prev != 255 || !respawn.deathLoc || respawn.dataKept != 0 {
		t.Fatalf("replacement Respawn %+v lacks the old Survival mode and death state", respawn)
	}
	for _, entry := range []struct {
		index int
		flags byte
	}{{0, 0}, {3, 7}, {6, 7}} {
		var body protocol.Buffer
		body.Byte(entry.flags)
		body.Float(0.05)
		body.Float(0.1)
		if data := owner.packets[entry.index].Data; !bytes.Equal(data, body.Bytes()) {
			t.Errorf("owner abilities packet %d = %x, want %x", entry.index, data, body.Bytes())
		}
	}
	if event, mode := readForcedEndGameEvent(t, owner.packets[5]); event != 3 || mode != server.GameModeSpectator {
		t.Errorf("replacement Game Event (%d,%g), want (3,Spectator)", event, mode)
	}
	if hp := decodeEndReturnHealth(t, owner.packets[7]); hp != (endReturnHealth{health: 20, food: 20, saturation: 5}) {
		t.Errorf("replacement Set Health %+v, want full initial vitals", hp)
	}
	if len(witness.packets) != 1 || witness.packets[0].ID != server.IDPlayPlayerInfoUpdate {
		t.Fatalf("watcher respawn packets %v, want one Player Info mode update", witness.packets)
	}
	for _, p := range []conformance.Packet{owner.packets[4], witness.packets[0]} {
		rows := parseModeInfo(t, p.Data)
		if len(rows) != 1 || rows[0].uuid != offlineUUIDBlackbox(hardcoreDeathActor) || rows[0].mode != server.GameModeSpectator {
			t.Errorf("replacement Player Info %x, want the actor's Spectator row", p.Data)
		}
	}
}

func hardcoreRespawnFence(t *testing.T, ctx context.Context, c *conformance.PlayClient, phase string, observe func(conformance.Packet)) {
	t.Helper()
	fence, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	if err := compactSaveFence(fence, c, "hardcore-"+phase, observe); err != nil {
		t.Fatalf("%s %s fence: %v", c.Username(), phase, err)
	}
}

func hardcoreRespawnCommand(t *testing.T, ctx context.Context, c *conformance.PlayClient, command, key, phase string, observe func(conformance.Packet)) []any {
	t.Helper()
	if err := c.Command(command); err != nil {
		t.Fatal(err)
	}
	var replies []conformance.Packet
	hardcoreRespawnFence(t, ctx, c, phase, func(p conformance.Packet) {
		if observe != nil {
			observe(p)
		}
		if p.ID == server.IDPlaySystemChatCB {
			replies = append(replies, p)
		}
	})
	return movingBorderReply(t, replies, key)
}

func hardcoreRespawnState(t *testing.T, ctx context.Context, watcher *conformance.PlayClient, name, phase string, observe func(conformance.Packet)) (float64, int) {
	t.Helper()
	query := func(field string) string {
		t.Helper()
		args := hardcoreRespawnCommand(t, ctx, watcher, "data get entity "+name+" "+field, "commands.data.entity.query", phase+"-"+field, observe)
		if len(args) != 2 {
			t.Fatalf("%s %s query arguments %#v", name, field, args)
		}
		return strings.TrimSpace(playerRotationTextBB(args[1]))
	}
	hpText := query("Health")
	hp, hpErr := strconv.ParseFloat(strings.TrimSuffix(hpText, "f"), 32)
	modeText := query("playerGameType")
	mode, modeErr := strconv.Atoi(modeText)
	if hpErr != nil || !strings.HasSuffix(hpText, "f") || modeErr != nil || mode < server.GameModeSurvival || mode > server.GameModeSpectator {
		t.Fatalf("%s %s Health=%q playerGameType=%q errors=%v/%v", phase, name, hpText, modeText, hpErr, modeErr)
	}
	t.Logf("%s queried %s Health=%s playerGameType=%s", phase, name, hpText, modeText)
	return hp, mode
}

type hardcoreRespawnTrace struct {
	respawns []respawnFields
	syncs    int
	packets  []conformance.Packet
}

func (trace *hardcoreRespawnTrace) observe(t *testing.T, phase string) func(conformance.Packet) {
	return func(p conformance.Packet) {
		t.Helper()
		var fact string
		switch p.ID {
		case server.IDPlayRespawn:
			f := decodeRespawnBlackbox(t, phase, p.Data)
			trace.respawns = append(trace.respawns, f)
			fact = fmt.Sprintf("Respawn %+v", f)
		case server.IDPlaySyncPos:
			trace.syncs++
			fact = fmt.Sprintf("Sync Position %+v", decodeEndCreditsPose(t, p.Data))
		case server.IDPlaySetHealth:
			hp := decodeEndReturnHealth(t, p)
			if len(trace.respawns) == 0 {
				t.Logf("%s Set Health %+v raw=%x", phase, hp, p.Data)
				return
			}
			fact = fmt.Sprintf("Set Health %+v", hp)
		case server.IDPlayAbilitiesCB:
			r := protocol.NewPacketReader(p.Data)
			flags, flagsErr := r.Byte()
			fly, flyErr := r.Float()
			walk, walkErr := r.Float()
			if flagsErr != nil || flyErr != nil || walkErr != nil || r.Remaining() != 0 {
				t.Fatalf("%s malformed Abilities %x", phase, p.Data)
			}
			fact = fmt.Sprintf("Abilities flags=%#x fly=%g walk=%g", flags, fly, walk)
		case server.IDPlayGameEvent:
			event, value := readForcedEndGameEvent(t, p)
			if event == 3 {
				fact = fmt.Sprintf("Game Event mode=%g", value)
			}
		case server.IDPlayPlayerInfoUpdate:
			if len(p.Data) > 0 && p.Data[0] == 0x04 {
				for _, row := range parseModeInfo(t, p.Data) {
					if row.uuid == offlineUUIDBlackbox(hardcoreDeathActor) {
						fact = fmt.Sprintf("Player Info actor %x mode=%d", row.uuid, row.mode)
					}
				}
			}
		}
		if fact != "" {
			t.Logf("%s %s raw=%x", phase, fact, p.Data)
			trace.packets = append(trace.packets, p)
		}
	}
}
