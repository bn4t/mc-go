package server

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestCompactPlayerAirRoundTrip(t *testing.T) {
	for _, test := range []struct {
		name  string
		input string
		want  int32
	}{
		{"legacy missing air", `{}`, 300},
		{"explicit zero", `{"air":0}`, 0},
		{"negative air", `{"air":-7}`, -7},
	} {
		t.Run(test.name, func(t *testing.T) {
			var p playerPersist
			if err := json.Unmarshal([]byte(test.input), &p); err != nil {
				t.Fatal(err)
			}
			data, err := json.Marshal(p)
			if err != nil {
				t.Fatal(err)
			}
			var restored playerPersist
			if err := json.Unmarshal(data, &restored); err != nil {
				t.Fatal(err)
			}
			if got := restored.savedAirSupply(); got != test.want {
				t.Fatalf("restored Air = %d, want %d", got, test.want)
			}
		})
	}
}

func TestPlayerFireSnapshotPreservesZero(t *testing.T) {
	s := New("unused")
	snapshot := snapshotPlayer(&Session{server: s, fireTicks: 0})
	if got := playerDatCompound(snapshot)["Fire"]; got != int16(0) {
		t.Fatalf("native Fire = %T(%v), want signed-short zero", got, got)
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	var restored playerPersist
	if err := json.Unmarshal(data, &restored); err != nil {
		t.Fatal(err)
	}
	if got := restored.savedFireTicks(); got != 0 {
		t.Fatalf("compact Fire = %d, want zero", got)
	}
	var legacy playerPersist
	if err := json.Unmarshal([]byte(`{}`), &legacy); err != nil {
		t.Fatal(err)
	}
	if got := legacy.savedFireTicks(); got != -20 {
		t.Fatalf("legacy Fire = %d, want -20", got)
	}
}

func TestServerDataRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.json")

	s := New("unused")
	s.DataPath = path
	c, pr, _ := joinPlay(t, s, "Saver")
	drainJoinBurst(t, pr)
	sess := s.findSessionByName("Saver")
	sess.setStack(invSlotForHotbar(0), ItemStack{ID: world.ItemIDs["dirt"], Count: 4})
	sess.addXP(25)
	sign, _ := world.BlockState("oak_sign")
	s.setBlockAndBroadcast("Saver", world.Pos{X: 1, Y: 2, Z: 3}, sign)
	var b [0]byte
	_ = b
	s.dims[dimOverworld].signs.mu.Lock()
	s.dims[dimOverworld].signs.signs[world.Pos{X: 1, Y: 2, Z: 3}].Front = [4]string{"saved", "", "", ""}
	s.dims[dimOverworld].signs.mu.Unlock()
	chest, _ := world.BlockState("chest")
	s.setBlockAndBroadcast("Saver", world.Pos{X: 4, Y: 5, Z: 6}, chest)
	s.chestAt(s.dims[dimOverworld], world.Pos{X: 4, Y: 5, Z: 6}).slots[2] = ItemStack{ID: world.ItemIDs["stone"], Count: 9}
	_ = c

	if err := s.SaveServerData(); err != nil {
		t.Fatal(err)
	}

	s2 := New("unused")
	s2.DataPath = path
	if err := s2.LoadServerData(); err != nil {
		t.Fatal(err)
	}
	p, ok := s2.savedPlayers["Saver"]
	if !ok {
		t.Fatal("player not restored")
	}
	if p.Inv[slotHotbarStart] != (ItemStack{ID: world.ItemIDs["dirt"], Count: 4}) {
		t.Fatalf("restored inventory hotbar = %+v", p.Inv[slotHotbarStart])
	}
	if p.XPTotal != 25 {
		t.Fatalf("restored xp = %d", p.XPTotal)
	}
	st, ok := s2.signAt(s2.dims[dimOverworld], world.Pos{X: 1, Y: 2, Z: 3})
	if !ok || st.Front[0] != "saved" {
		t.Fatalf("restored sign = %+v", st)
	}
	chestData := s2.chestAt(s2.dims[dimOverworld], world.Pos{X: 4, Y: 5, Z: 6})
	if chestData.slots[2] != (ItemStack{ID: world.ItemIDs["stone"], Count: 9}) {
		t.Fatalf("restored chest = %+v", chestData.slots[2])
	}
}

func TestReconnectAppliesSavedPlayer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.json")
	s := New("unused")
	s.DataPath = path

	c1, pr1, _ := joinPlay(t, s, "Returner")
	drainJoinBurst(t, pr1)
	sess := s.findSessionByName("Returner")
	sess.setStack(invSlotForHotbar(0), ItemStack{ID: world.ItemIDs["dirt"], Count: 4})
	if err := s.SaveServerData(); err != nil {
		t.Fatal(err)
	}
	_ = c1

	s2 := New("unused")
	s2.DataPath = path
	if err := s2.LoadServerData(); err != nil {
		t.Fatal(err)
	}
	// A restored position can be in a delivered column with an existing
	// entity. The opening batch alone must not start tracking it.
	x, y, z, _, _, _ := sess.Pos()
	boat := s2.entities.Spawn(&Entity{Type: mustEntityType("oak_boat"), Dim: sess.dimName(), X: x, Y: y, Z: z})
	c2, pr2, pw2 := joinPlay(t, s2, "Returner")
	defer c2.Close()
	sync, err := waitPacket(t, pr2, IDPlaySyncPos)
	if err != nil {
		t.Fatal(err)
	}
	teleport, err := protocol.NewPacketReader(sync.Data).VarInt()
	if err != nil {
		t.Fatal(err)
	}
	if err = pw2.WritePacket(IDPlayTeleportConfirmSB, protocol.AppendVarInt(nil, teleport)); err != nil {
		t.Fatal(err)
	}
	if _, err = waitPacket(t, pr2, IDPlayChunkBatchDone); err != nil {
		t.Fatal(err)
	}
	sess2 := s2.findSessionByName("Returner")
	if got := sess2.stackAt(invSlotForHotbar(0)); got != (ItemStack{ID: world.ItemIDs["dirt"], Count: 4}) {
		t.Fatalf("reconnect inventory = %+v", got)
	}
	s2.simulationAction(func() {
		if !s2.pairable(sess2, boat) || sess2.tracksEntity(boat.ID) {
			t.Error("resident boat must be eligible and still waiting for movement")
		}
	})
	if err = pw2.WritePacket(IDPlayMoveStatusSB, []byte{1}); err != nil {
		t.Fatal(err)
	}
	spawn, err := waitPacket(t, pr2, IDPlaySpawnEntity)
	if err != nil {
		t.Fatal(err)
	}
	if id, err := protocol.NewPacketReader(spawn.Data).VarInt(); err != nil || id != boat.ID {
		t.Fatalf("first movement spawn %d, want %d, error %v", id, boat.ID, err)
	}
}
