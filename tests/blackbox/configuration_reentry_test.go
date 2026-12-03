//go:build blackbox

package blackbox

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestJavaConfigurationReentryParity(t *testing.T) {
	jar := blackboxJar(t)
	t.Setenv("JAVA_TOOL_OPTIONS", strings.TrimSpace(os.Getenv("JAVA_TOOL_OPTIONS")+
		" -DMC_DEBUG_ENABLED=true -DMC_DEBUG_DEV_COMMANDS=true"))
	const actor, watcher = "ReentryActor", "ReentryWatcher"
	t.Run("vanilla", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Skip("loopback binds blocked in this environment")
		}
		addr, console, _ := vanillaConsole(t, jar, port,
			map[string]string{"view-distance": "2", "simulation-distance": "2"},
			map[string]string{"ops.json": opsJSONFor(actor, watcher)}, "")
		runConfigurationReentry(t, addr, actor, watcher, func() {
			console("debugconfig config " + actor)
		}, func(uuid [16]byte) {
			console("debugconfig unconfig " + server.DashUUID(uuid))
		})
	})
	t.Run("mc-go", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Skip("loopback binds blocked in this environment")
		}
		var backend *server.Server
		addr := startMcGoCfg(t, port, func(s *server.Server) {
			backend = s
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.KeepAliveEvery = 2 * time.Second
		})
		runConfigurationReentry(t, addr, actor, watcher, func() {
			if !backend.BeginJavaReconfiguration(actor) {
				t.Fatal("server did not start the actor's Configuration hold")
			}
		}, func(uuid [16]byte) {
			if !backend.FinishJavaReconfiguration(uuid) {
				t.Fatal("server did not accept return of the held profile")
			}
		})
	})
}

func runConfigurationReentry(t *testing.T, addr, actorName, watcherName string, begin func(), finish func([16]byte)) {
	t.Helper()
	settings := appearanceSettings(0x7f, 1)
	watcher, _ := appearanceJoin(t, addr, watcherName, settings, nil, nil)
	appearanceFence(t, watcher, "reentry-watcher-ready", nil)
	actor, beforeID := appearanceJoin(t, addr, actorName, settings, nil, nil)

	var profile [16]byte
	appearanceReadUntil(t, watcher, func(p protocol.Packet) bool {
		_, rows := readTabListRows(t, p)
		for _, row := range rows {
			if row.name == actorName {
				profile = row.uuid
				return true
			}
		}
		return false
	})
	if want := offlineUUIDBlackbox(actorName); profile != want {
		t.Fatalf("initial watcher profile %s, want %s", server.DashUUID(profile), server.DashUUID(want))
	}

	sendCommand(t, actor.pw, "gamemode adventure @s")
	sendCommand(t, actor.pw, "experience set @s 7 levels")
	sendCommand(t, actor.pw, "tp @s 4.5 -60 3.5 90 30")
	var before endCreditsPose
	appearanceReadUntil(t, actor, func(p protocol.Packet) bool {
		if p.ID != server.IDPlaySyncPos {
			return false
		}
		before = decodeEndCreditsPose(t, p.Data)
		return before.flags&0x1f == 0 && before.pos == [3]float64{4.5, -60, 3.5} &&
			before.yaw == 90 && before.pitch == 30
	})
	assertReentryActorState(t, actor, profile, "before", nil)
	sendCommand(t, actor.pw, "item replace entity @s hotbar.0 with minecraft:emerald 2")
	sendCommand(t, actor.pw, "item replace entity @s hotbar.4 with minecraft:diamond 3")
	var selection protocol.Buffer
	selection.Short(4)
	appearanceWrite(t, actor, server.IDPlayHeldChangeSB, selection.Bytes())
	selectionDeadline := time.Now().Add(8 * time.Second)
	for !reentrySelectionMatches(t, actor, "before", nil) {
		if time.Now().After(selectionDeadline) {
			t.Fatal("slot 4 selection and both inventory sentinels never became visible in Play")
		}
	}

	actorSample := statusSampleJSON{Name: actorName, ID: server.DashUUID(profile)}
	watcherSample := statusSampleJSON{Name: watcherName, ID: server.DashUUID(offlineUUIDBlackbox(watcherName))}
	checkReentryStatus(t, addr, "before", actorSample, watcherSample)

	for _, client := range []playSession{actor, watcher} {
		if err := client.conn.SetDeadline(time.Now().Add(55 * time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	begin()
	appearanceReadUntil(t, actor, func(p protocol.Packet) bool {
		if p.ID != server.IDPlayStartConfiguration {
			return false
		}
		if len(p.Data) != 0 {
			t.Fatalf("Start Configuration payload %x, want empty", p.Data)
		}
		return true
	})
	appearanceWrite(t, actor, server.IDPlayConfigurationAcknowledgedSB, nil)

	var configIDs []int32
	readConfig := func() protocol.Packet {
		t.Helper()
		p, err := actor.pr.ReadPacket()
		if err != nil {
			t.Fatalf("actor Configuration packets %x before read error: %v", configIDs, err)
		}
		configIDs = append(configIDs, p.ID)
		switch p.ID {
		case server.IDConfigKeepAliveCB:
			if len(p.Data) != 8 {
				t.Fatalf("Configuration Keep Alive payload %x, want one long", p.Data)
			}
			appearanceWrite(t, actor, server.IDConfigKeepAliveSB, p.Data)
		case 0x05: // Configuration Ping in protocol 776.
			if len(p.Data) != 4 {
				t.Fatalf("Configuration Ping payload %x, want one int", p.Data)
			}
			appearanceWrite(t, actor, server.IDConfigPongSB, p.Data)
		case server.IDConfigDisconnect:
			t.Fatalf("actor Configuration disconnect: %s", chatTextBlackbox(t, p.Data))
		case server.IDConfigFinish:
			if len(p.Data) != 0 {
				t.Fatalf("Finish Configuration payload %x, want empty", p.Data)
			}
		default:
			t.Fatalf("unexpected packet %#x during held Configuration", p.ID)
		}
		return p
	}

	// A typed Configuration keep-alive receipt witnesses the actor's
	// acknowledged switch before the UUID-targeted operator command.
	for {
		p := readConfig()
		if p.ID == server.IDConfigFinish {
			t.Fatal("received Finish Configuration before the operator requested return")
		}
		if p.ID == server.IDConfigKeepAliveCB {
			break
		}
	}
	var tabRemoved, tabAdded int
	observeWatcher := func(p protocol.Packet) {
		t.Helper()
		switch p.ID {
		case server.IDPlayPlayerInfoRemove:
			r := protocol.NewPacketReader(p.Data)
			n, err := r.VarInt()
			if err != nil || n < 0 || int64(n)*16 != int64(r.Remaining()) {
				t.Fatalf("malformed Player Info Remove %x: %v", p.Data, err)
			}
			for range n {
				removed, err := r.UUID()
				if err != nil {
					t.Fatal(err)
				}
				if removed == profile {
					tabRemoved++
				}
			}
		case server.IDPlayPlayerInfoUpdate:
			_, rows := readTabListRows(t, p)
			for _, row := range rows {
				if row.uuid == profile && row.name == actorName {
					tabAdded++
				}
			}
		case server.IDPlayStartConfiguration:
			t.Fatal("untargeted watcher received Start Configuration")
		}
	}
	appearanceFence(t, watcher, "reentry-watcher-during", observeWatcher)
	if tabRemoved != 1 || tabAdded != 0 {
		t.Errorf("held actor profile removals=%d additions=%d, want one removal", tabRemoved, tabAdded)
	}
	checkReentryStatus(t, addr, "held", watcherSample)

	finish(profile)
	for readConfig().ID != server.IDConfigFinish {
	}
	appearanceWrite(t, actor, server.IDConfigFinishAck, nil)

	var afterID int32
	var after endCreditsPose
	var heldSlots []int32
	observeActor := func(p protocol.Packet) {
		if p.ID != server.IDPlaySetHeldItemCB {
			return
		}
		r := protocol.NewPacketReader(p.Data)
		slot, err := r.VarInt()
		if err != nil || r.Remaining() != 0 || slot < 0 || slot > 8 {
			t.Fatalf("invalid resumed Set Held Slot %x: %v", p.Data, err)
		}
		heldSlots = append(heldSlots, slot)
	}
	appearanceReadUntil(t, actor, func(p protocol.Packet) bool {
		observeActor(p)
		switch p.ID {
		case server.IDPlayJoinGame:
			id, err := protocol.NewPacketReader(p.Data).Int()
			if err != nil || id == 0 {
				t.Fatalf("reentry Join Game entity ID %d: %v", id, err)
			}
			afterID = id
		case server.IDPlaySyncPos:
			after = decodeEndCreditsPose(t, p.Data)
			return true
		}
		return false
	})
	for i := range after.pos {
		if after.flags&(1<<i) != 0 {
			after.pos[i] += before.pos[i]
		}
	}
	if after.flags&0x08 != 0 {
		after.yaw += before.yaw
	}
	if after.flags&0x10 != 0 {
		after.pitch += before.pitch
	}
	if after.pos != before.pos || after.yaw != before.yaw || after.pitch != before.pitch {
		t.Errorf("reentry pose = %v/%g/%g, prior pose = %v/%g/%g",
			after.pos, after.yaw, after.pitch, before.pos, before.yaw, before.pitch)
	}
	appearanceWrite(t, actor, server.IDPlayPlayerLoadedSB, nil)
	assertReentryActorState(t, actor, profile, "after", observeActor)
	if !reentrySelectionMatches(t, actor, "after", observeActor) {
		t.Error("resumed player lost selected slot 4, its diamond stack, or the slot 0 emerald stack")
	}
	t.Logf("resumed Set Held Slot values %v", heldSlots)
	if !slices.Equal(heldSlots, []int32{4}) {
		t.Errorf("resumed Set Held Slot values = %v, want [4]", heldSlots)
	}
	appearanceFence(t, watcher, "reentry-watcher-after", observeWatcher)
	checkReentryStatus(t, addr, "after", actorSample, watcherSample)
	if afterID == 0 || afterID == beforeID {
		t.Errorf("resumed Join Game entity ID %d, want a fresh ID after %d", afterID, beforeID)
	}
	if tabRemoved != 1 || tabAdded != 1 {
		t.Errorf("actor profile removals=%d additions=%d, want one of each", tabRemoved, tabAdded)
	}
	t.Logf("actor Configuration IDs %x, profile %s, entity ID before=%d after=%d (0 means no Join Game before Sync Position), watcher profile removals=%d additions=%d",
		configIDs, server.DashUUID(profile), beforeID, afterID, tabRemoved, tabAdded)
}

func assertReentryActorState(t *testing.T, actor playSession, profile [16]byte, phase string, observe func(protocol.Packet)) {
	t.Helper()
	var uuid [4]int32
	for i := range uuid {
		uuid[i] = int32(binary.BigEndian.Uint32(profile[i*4:]))
	}
	marker := "reentry-actor-" + phase
	sendCommand(t, actor.pw, fmt.Sprintf(`execute if entity @s[gamemode=adventure,x=4.5,y=-60,z=3.5,distance=..0.01] if data entity @s {UUID:[I;%d,%d,%d,%d],XpLevel:7,Rotation:[90.0f,30.0f]} run tellraw @s %q`,
		uuid[0], uuid[1], uuid[2], uuid[3], marker))
	appearanceReadUntil(t, actor, func(p protocol.Packet) bool {
		if observe != nil {
			observe(p)
		}
		return p.ID == server.IDPlaySystemChatCB && chatTextBlackbox(t, p.Data) == marker
	})
}

func reentrySelectionMatches(t *testing.T, actor playSession, phase string, observe func(protocol.Packet)) bool {
	t.Helper()
	marker := "reentry-selection-" + phase
	sendCommand(t, actor.pw, fmt.Sprintf(`execute if data entity @s {SelectedItemSlot:4,SelectedItem:{id:"minecraft:diamond",count:3},Inventory:[{Slot:0b,id:"minecraft:emerald",count:2},{Slot:4b,id:"minecraft:diamond",count:3}]} run tellraw @s %q`, marker))
	matched := false
	appearanceFence(t, actor, "reentry-selection-fence-"+phase, func(p protocol.Packet) {
		if observe != nil {
			observe(p)
		}
		matched = matched || p.ID == server.IDPlaySystemChatCB && chatTextBlackbox(t, p.Data) == marker
	})
	return matched
}

func checkReentryStatus(t *testing.T, addr, phase string, want ...statusSampleJSON) {
	t.Helper()
	status := waitForStatusVisibility(t, addr, func(status statusVisibilityFields) bool {
		var sample []statusSampleJSON
		if err := json.Unmarshal(status.Players.Sample, &sample); err != nil || len(sample) != len(want) {
			return false
		}
		for _, entry := range want {
			if !slices.Contains(sample, entry) {
				return false
			}
		}
		return true
	})
	t.Logf("%s Status online=%d sample=%s", phase, status.Players.Online, status.Players.Sample)
	if status.Players.Online != len(want) {
		t.Errorf("%s Status online=%d, want %d", phase, status.Players.Online, len(want))
	}
}
