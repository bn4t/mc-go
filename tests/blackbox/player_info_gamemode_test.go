package blackbox

import (
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func readJoinGameModes(t *testing.T, p protocol.Packet) (current, previous int32) {
	t.Helper()
	r := protocol.NewPacketReader(p.Data)
	if _, err := r.Read(5); err != nil { // entity ID and hardcore flag
		t.Fatal(err)
	}
	dimensions, err := r.VarInt()
	if err != nil || dimensions < 1 || dimensions > 64 {
		t.Fatalf("Join Game dimension count %d: %v", dimensions, err)
	}
	for range dimensions {
		if _, err := r.String(); err != nil {
			t.Fatal(err)
		}
	}
	for range 3 { // max players, view distance and simulation distance
		if _, err := r.VarInt(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.Read(3); err != nil { // reduced debug, respawn screen and limited crafting
		t.Fatal(err)
	}
	if _, err := r.VarInt(); err != nil { // dimension type
		t.Fatal(err)
	}
	if _, err := r.String(); err != nil { // current dimension
		t.Fatal(err)
	}
	if _, err := r.Long(); err != nil { // hashed seed
		t.Fatal(err)
	}
	mode, err := r.Byte()
	if err != nil || mode > server.GameModeSpectator {
		t.Fatalf("Join Game mode %d: %v", mode, err)
	}
	last, err := r.Byte()
	if err != nil || (last > server.GameModeSpectator && last != 255) {
		t.Fatalf("Join Game previous mode %d: %v", int8(last), err)
	}
	return int32(mode), int32(int8(last))
}

func fullTabListRows(t *testing.T, p protocol.Packet) []tabListRow {
	t.Helper()
	if actions, rows := readTabListRows(t, p); actions == tabListFull {
		return rows
	}
	return nil
}

func joinTabListPlayer(t *testing.T, addr, name string) (playSession, []tabListRow) {
	t.Helper()
	joinMode := int32(-1)
	var rows []tabListRow
	observe := func(p protocol.Packet) {
		if p.ID == server.IDPlayJoinGame {
			joinMode, _ = readJoinGameModes(t, p)
		}
		rows = append(rows, fullTabListRows(t, p)...)
	}
	client, _ := appearanceJoin(t, addr, name, appearanceSettings(0, 1), nil, func(_ int32, p protocol.Packet) {
		observe(p)
	})
	appearanceFence(t, client, "tab-mode-joined-"+name, observe)
	if joinMode != server.GameModeSurvival {
		t.Fatalf("%s Join Game mode %d, want Survival", name, joinMode)
	}
	t.Logf("%s Join Game mode %d", name, joinMode)
	return client, rows
}

func checkTabListMode(t *testing.T, route, name string, rows []tabListRow, want int32) {
	t.Helper()
	uuid := offlineUUIDBlackbox(name)
	var modes []int32
	for _, row := range rows {
		if row.uuid != uuid {
			continue
		}
		if row.name != name {
			t.Errorf("%s UUID %x has name %q, want %q", route, uuid, row.name, name)
		}
		modes = append(modes, row.mode)
	}
	t.Logf("%s full rows for %s %x have modes %v", route, name, uuid, modes)
	if len(modes) != 1 || modes[0] != want {
		t.Errorf("%s full rows for %s have modes %v, want [%d]", route, name, modes, want)
	}
}

func changeTabListMode(t *testing.T, client playSession, player, modeName string, want int32) {
	t.Helper()
	wantRow := modeInfo{uuid: offlineUUIDBlackbox(player), mode: want}
	sendCommand(t, client.pw, "gamemode "+modeName)
	appearanceReadUntil(t, client, func(p protocol.Packet) bool {
		if p.ID != server.IDPlayPlayerInfoUpdate || len(p.Data) == 0 || p.Data[0] != 0x04 {
			return false
		}
		rows := parseModeInfo(t, p.Data)
		if len(rows) != 1 || rows[0] != wantRow {
			t.Fatalf("%s live UPDATE_GAME_MODE rows %v, want [%+v]", player, rows, wantRow)
		}
		t.Logf("%s live UPDATE_GAME_MODE mode %d", player, rows[0].mode)
		return true
	})
}

func TestPlayerInfoGamemodeParity(t *testing.T) {
	const watcherName, arrivalName, controlName = "ModeWatcher", "ModeArrival", "CreativeReplay"
	targets := requireBlackboxFiles(t, map[string]string{
		"gamemode": "survival", "view-distance": "2", "simulation-distance": "2",
	}, map[string]string{"ops.json": opsJSONFor(watcherName, arrivalName, controlName)}, func(s *server.Server) {
		s.GameMode = server.GameModeSurvival
		s.ViewDistance, s.SimulationDistance = 2, 2
	})
	defer targets.cleanup()

	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			watcher, rows := joinTabListPlayer(t, target.addr, watcherName)
			checkTabListMode(t, "watcher startup", watcherName, rows, server.GameModeSurvival)

			for _, row := range []struct {
				name, modeName string
				mode           int32
			}{
				{arrivalName, "adventure", server.GameModeAdventure},
				{controlName, "creative", server.GameModeCreative},
			} {
				changeTabListMode(t, watcher, watcherName, row.modeName, row.mode)
				_, ownerRows := joinTabListPlayer(t, target.addr, row.name)
				checkTabListMode(t, "owner add", row.name, ownerRows, server.GameModeSurvival)
				checkTabListMode(t, "existing-player replay", watcherName, ownerRows, row.mode)

				var watcherRows []tabListRow
				// The joiner's reply established admission before fencing the watcher.
				appearanceFence(t, watcher, "tab-mode-watcher-"+row.name, func(p protocol.Packet) {
					watcherRows = append(watcherRows, fullTabListRows(t, p)...)
				})
				checkTabListMode(t, "watcher add", row.name, watcherRows, server.GameModeSurvival)
			}
		})
	}
}
