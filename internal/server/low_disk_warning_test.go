package server

import "testing"

func TestNativeSaveReportsLowDiskSpaceOnce(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	admin := entityViewer(t, s, ProtocolVersion, "DiskAdmin")
	s.SetOpLevel(admin.getName(), 3)
	save := &nativeWorldSaveJob{lowDiskSpace: true}
	s.simulationAction(func() {
		s.recordNativeSaveOwned(save)
		s.recordNativeSaveOwned(save)
	})
	packets := entityPackets(t, admin)
	if len(packets) != 1 || packets[0].id != admin.ids().PlayLowDiskSpaceWarning || len(packets[0].data) != 0 {
		t.Fatalf("wanted one empty low-disk warning after recording the save twice, got %+v", packets)
	}
}
