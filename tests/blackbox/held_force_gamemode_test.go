//go:build blackbox

package blackbox

import (
	"bytes"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const heldModeOperator, heldModeActor = "HeldModeOp", "HeldModeActor"

func TestHeldConfigurationForceGameModeParity(t *testing.T) {
	if os.Getenv(targetProp) != "" {
		t.Skip("force-gamemode reentry comparison requires local Configuration control")
	}
	jar := blackboxJar(t)
	t.Setenv("JAVA_TOOL_OPTIONS", strings.TrimSpace(os.Getenv("JAVA_TOOL_OPTIONS")+
		" -DMC_DEBUG_ENABLED=true -DMC_DEBUG_DEV_COMMANDS=true"))
	for _, force := range []bool{false, true} {
		property := strconv.FormatBool(force)
		t.Run("force="+property, func(t *testing.T) {
			t.Run("vanilla", func(t *testing.T) {
				addr, console, _ := vanillaConsole(t, jar, expiryPort(t), map[string]string{
					"view-distance": "2", "simulation-distance": "2",
					"gamemode": "survival", "force-gamemode": property,
				}, map[string]string{"ops.json": opsJSONFor(heldModeOperator, heldModeActor)}, "")
				checkHeldForceGameMode(t, addr, force, func() {
					console("debugconfig config " + heldModeActor)
				}, func(uuid [16]byte) {
					console("debugconfig unconfig " + server.DashUUID(uuid))
				})
			})
			t.Run("mc-go", func(t *testing.T) {
				properties := blackboxProperties(t, "view-distance=2\nsimulation-distance=2\ngamemode=survival\nforce-gamemode="+property+"\n")
				var backend *server.Server
				addr := startMcGoCfg(t, expiryPort(t), func(s *server.Server) {
					backend = s
					properties(s)
					s.OpsRequired = true
					s.SetOpLevel(heldModeOperator, 4)
					s.SetOpLevel(heldModeActor, 4)
					s.KeepAliveEvery = 2 * time.Second
				})
				checkHeldForceGameMode(t, addr, force, func() {
					if !backend.BeginJavaReconfiguration(heldModeActor) {
						t.Fatal("Go declined Configuration hold")
					}
				}, func(uuid [16]byte) {
					if !backend.FinishJavaReconfiguration(uuid) {
						t.Fatal("Go declined Configuration return")
					}
				})
			})
		})
	}
}

func checkHeldForceGameMode(t *testing.T, addr string, force bool, begin func(), finish func([16]byte)) {
	t.Helper()
	wantOperator := int32(server.GameModeSurvival)
	var wantOperatorPrevious any
	wantActor := forceGameModePair{server.GameModeSpectator, server.GameModeAdventure}
	wantAbilities := []byte{0x07, 0x3d, 0x4c, 0xcc, 0xcd, 0x3d, 0xcc, 0xcc, 0xcd}
	if force {
		wantOperator = server.GameModeCreative
		wantOperatorPrevious = int32(server.GameModeSurvival)
		wantActor.current = server.GameModeCreative
		wantAbilities[0] = 0x0f
	}

	settings := appearanceSettings(0x7f, 1)
	op, opID := appearanceJoin(t, addr, heldModeOperator, settings, nil, nil)
	defer op.conn.Close()
	appearanceFence(t, op, "held-mode-operator-ready", nil)
	actor, oldID := appearanceJoin(t, addr, heldModeActor, settings, nil, nil)
	defer actor.conn.Close()
	appearanceFence(t, actor, "held-mode-actor-ready", nil)
	for _, c := range []playSession{op, actor} {
		if err := c.conn.SetDeadline(time.Now().Add(90 * time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if mode, _ := heldForceModeTag(t, op, opID, 10); mode != server.GameModeSurvival {
		t.Fatalf("operator opening mode = %d, want Survival", mode)
	}
	checkAdminCommandReply(t, op, "gamemode adventure "+heldModeActor, "commands.gamemode.success.other", heldModeActor, "gameMode.adventure")
	checkAdminCommandReply(t, op, "gamemode spectator "+heldModeActor, "commands.gamemode.success.other", heldModeActor, "gameMode.spectator")
	current, previous := heldForceModeTag(t, actor, oldID, 11)
	if current != server.GameModeSpectator || previous != int32(server.GameModeAdventure) {
		t.Fatalf("prepared actor mode = %d, previous = %v (%T), want Spectator and Adventure", current, previous, previous)
	}
	t.Logf("before hold actor modes playerGameType=(TAG_Int)%d previousPlayerGameType=(TAG_Int)%v", current, previous)

	opRow, actorRow := offlineStatusSample(heldModeOperator), offlineStatusSample(heldModeActor)
	checkReentryStatus(t, addr, "prepared actor and operator", opRow, actorRow)
	begin()
	appearanceReadUntil(t, actor, func(p protocol.Packet) bool {
		if p.ID != server.IDPlayStartConfiguration {
			return false
		}
		if len(p.Data) != 0 {
			t.Fatalf("Start Configuration body = %x, want empty", p.Data)
		}
		return true
	})
	appearanceWrite(t, actor, server.IDPlayConfigurationAcknowledgedSB, nil)
	keepalive, done := make(chan struct{}, 1), make(chan pendingBanFrame, 1)
	go func() {
		packet, err := readCapacityConfiguration(actor, false, keepalive)
		done <- pendingBanFrame{packet: packet, err: err}
	}()
	waitHeldProfileBanKeepalive(t, "acknowledged hold before default change", keepalive, done)
	checkReentryStatus(t, addr, "acknowledged hold", opRow)
	checkAdminCommandReply(t, op, "defaultgamemode creative", "commands.defaultgamemode.success", "gameMode.creative")
	mode, oldMode := heldForceModeTag(t, op, opID, 12)
	if mode != wantOperator || oldMode != wantOperatorPrevious {
		t.Errorf("held operator mode = %d, previous = %v (%T), want %d and %v (%T)",
			mode, oldMode, oldMode, wantOperator, wantOperatorPrevious, wantOperatorPrevious)
	}
	checkReentryStatus(t, addr, "after default change and before return", opRow)

	profile := offlineUUIDBlackbox(heldModeActor)
	finish(profile)
	result := <-done
	if result.err != nil || result.packet.ID != server.IDConfigFinish || len(result.packet.Data) != 0 {
		t.Fatalf("Configuration return = %#x %x, error %v, want empty Finish", result.packet.ID, result.packet.Data, result.err)
	}
	appearanceWrite(t, actor, server.IDConfigFinishAck, nil)
	join, err := actor.pr.ReadPacket()
	if err != nil || join.ID != server.IDPlayJoinGame {
		t.Fatalf("first Play packet after Finish acknowledgment = %#x %x, error %v, want Join Game", join.ID, join.Data, err)
	}
	newID, err := protocol.NewPacketReader(join.Data).Int()
	if err != nil || newID <= 0 || newID == oldID {
		t.Fatalf("replacement Join Game entity = %d, old entity %d: %v", newID, oldID, err)
	}
	joinCurrent, joinPrevious := readJoinGameModes(t, join)
	if joinCurrent != wantActor.current || joinPrevious != wantActor.previous {
		t.Errorf("replacement Join modes = %d/%d, want %d/%d", joinCurrent, joinPrevious, wantActor.current, wantActor.previous)
	}

	var abilities [][]byte
	var ownerRows, watcherRows []int32
	observeTab := func(p protocol.Packet, modes *[]int32) {
		for _, row := range fullTabListRows(t, p) {
			if row.uuid == profile && row.name == heldModeActor {
				*modes = append(*modes, row.mode)
			}
		}
	}
	observeOwner := func(p protocol.Packet) {
		if p.ID == server.IDPlayAbilitiesCB {
			if len(p.Data) != 9 {
				t.Fatalf("replacement abilities body = %x, want 9 bytes", p.Data)
			}
			abilities = append(abilities, append([]byte(nil), p.Data...))
		}
		observeTab(p, &ownerRows)
	}
	appearanceReadUntil(t, actor, func(p protocol.Packet) bool {
		observeOwner(p)
		return p.ID == server.IDPlaySyncPos
	})
	appearanceWrite(t, actor, server.IDPlayPlayerLoadedSB, nil)
	appearanceFence(t, actor, "held-mode-returned", observeOwner)
	visibilityPing(t, actor, 9769, observeOwner)
	current, previous = heldForceModeTag(t, actor, newID, 13)
	appearanceFence(t, op, "held-mode-watcher", func(p protocol.Packet) { observeTab(p, &watcherRows) })
	checkReentryStatus(t, addr, "actor resumed", opRow, actorRow)
	if current != wantActor.current || previous != wantActor.previous {
		t.Errorf("resumed actor NBT mode = %d, previous = %v (%T), want TAG_Int %d and %d",
			current, previous, previous, wantActor.current, wantActor.previous)
	}
	if len(abilities) != 1 || !bytes.Equal(abilities[0], wantAbilities) {
		t.Errorf("replacement Ability bodies = %x, want [%x]", abilities, wantAbilities)
	}
	if wantRows := []int32{wantActor.current}; !slices.Equal(ownerRows, wantRows) || !slices.Equal(watcherRows, wantRows) {
		t.Errorf("replacement Player Info owner modes = %v, watcher modes = %v, want %v on both", ownerRows, watcherRows, wantRows)
	}
	t.Logf("replacement Join mode=%d previous=%d, owner Abilities=%x, owner Player Info modes=%v, watcher Player Info modes=%v, authoritative playerGameType=(TAG_Int)%d previousPlayerGameType=%v (%T)",
		joinCurrent, joinPrevious, abilities, ownerRows, watcherRows, current, previous, previous)
}

func heldForceModeTag(t *testing.T, client playSession, entity, transaction int32) (int32, any) {
	t.Helper()
	var query protocol.Buffer
	query.VarInt(transaction)
	query.VarInt(entity)
	appearanceWrite(t, client, server.IDPlayEntityTagQuerySB, query.Bytes())
	var current int32
	var previous any
	appearanceReadUntil(t, client, func(p protocol.Packet) bool {
		if p.ID != server.IDPlayTagQueryCB {
			return false
		}
		r := bytes.NewReader(p.Data)
		tx, err := protocol.ReadVarInt(r)
		if err != nil || tx != transaction {
			t.Fatalf("mode Tag Query transaction = %d, want %d: %v", tx, transaction, err)
		}
		raw, err := nbt.ReadUnnamed(r)
		root, ok := raw.(map[string]any)
		if err != nil || !ok || r.Len() != 0 {
			t.Fatalf("malformed mode Tag Query %d: value %T, remaining %d, error %v", transaction, raw, r.Len(), err)
		}
		current, ok = root["playerGameType"].(int32)
		if !ok {
			t.Fatalf("playerGameType in Tag Query %d has type %T, want TAG_Int", transaction, root["playerGameType"])
		}
		if value, present := root["previousPlayerGameType"]; present {
			if _, ok := value.(int32); !ok {
				t.Fatalf("previousPlayerGameType in Tag Query %d has type %T, want TAG_Int", transaction, value)
			}
			previous = value
		}
		return true
	})
	return current, previous
}
