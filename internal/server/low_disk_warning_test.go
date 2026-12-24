package server

import (
	"errors"
	"testing"
)

func TestNativeSaveReportsLowDiskSpaceOnce(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	s.OpsRequired = true
	legacy := entityViewer(t, s, 775, "DiskOlder")
	joining := entityViewer(t, s, 776, "DiskPending")
	joining.state.Store(StateConfiguration)
	s.SetOpLevel(legacy.getName(), 4)
	s.SetOpLevel(joining.getName(), 4)
	admin := entityViewer(t, s, ProtocolVersion, "DiskAdmin")
	s.SetOpLevel(admin.getName(), 3)
	save := &nativeWorldSaveJob{lowDiskSpace: true}
	s.simulationAction(func() {
		s.recordNativeSaveOwned(nil)
		s.recordNativeSaveOwned(&nativeWorldSaveJob{})
		s.recordNativeSaveOwned(save)
		s.recordNativeSaveOwned(save)
	})
	packets := entityPackets(t, admin)
	if len(packets) != 1 || packets[0].id != admin.ids().PlayLowDiskSpaceWarning || len(packets[0].data) != 0 {
		t.Fatalf("wanted one empty low-disk warning after recording the save twice, got %+v", packets)
	}
	// A second result has its own notification, even if the write
	// failed. Reading the same result again must leave the queue empty.
	failed := &nativeWorldSaveJob{lowDiskSpace: true, err: errors.New("write failed")}
	s.simulationAction(func() { s.recordNativeSaveOwned(failed); s.recordNativeSaveOwned(failed) })
	packets = entityPackets(t, admin)
	if len(packets) != 1 || packets[0].id != admin.ids().PlayLowDiskSpaceWarning || len(packets[0].data) != 0 {
		t.Fatalf("second save warnings %+v", packets)
	}
	for _, p := range []*Session{legacy, joining} {
		if len(p.sendCh) != 0 {
			t.Errorf("warning leaked to %s", p.getName())
		}
	}
}
