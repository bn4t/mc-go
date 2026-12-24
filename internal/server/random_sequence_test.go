package server

import (
	"errors"
	"os"
	"reflect"
	"testing"
)

func TestRandomSequenceSaveReceipt(t *testing.T) {
	s := nativeSaveTestServer(t)
	s.SetOpLevel("Tester", 4)
	const id = "test:seeded"
	reset := func(salt string) {
		s.runRandomReset("Tester", []string{"reset", id, salt, "false", "false"})
	}
	reset("12345")
	if len(s.randomSequences.streams) != 1 || s.randomSequences.capture() != nil {
		t.Fatal("clean single reset should only register a stream")
	}
	s.drawRandomSequence(id, 1000000)
	wantFirst := s.randomSequences.capture()
	checkDisk := func(want map[string]any) {
		t.Helper()
		got, err := readNativeSavedDataPayload(nativeRandomSequencesPath(s.WorldDir))
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("sequences %v (%v), want %v", got, err, want)
		}
	}
	started, open := nativeSaveBarrier(t, s)
	saved := make(chan error, 1)
	go func() { saved <- s.SaveWorld() }()
	joinPrepTestWait(t, started, "detached random sequence save")
	s.simulationAction(func() {
		reset("17")
		s.drawRandomSequence(id, 1000000)
		s.drawRandomSequence(id, 1000000)
	})
	open()
	if err := <-saved; err != nil {
		t.Fatal(err)
	}
	checkDisk(wantFirst)
	wantNext := s.randomSequences.capture()
	if wantNext == nil || reflect.DeepEqual(wantFirst, wantNext) {
		t.Fatal("earlier receipt discarded a later draw")
	}

	s.nativeSaveWrite = func(*nativeWorldSaveSnapshot) error { return os.ErrPermission }
	if err := s.SaveWorld(); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("save error %v", err)
	}
	checkDisk(wantFirst)
	if !reflect.DeepEqual(s.randomSequences.capture(), wantNext) {
		t.Fatal("failed write discarded a pending draw")
	}
	s.nativeSaveWrite = nil
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	checkDisk(wantNext)
	reset("99")
	if s.randomSequences.capture() != nil {
		t.Fatal("successful retry did not acknowledge snapshot")
	}
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	checkDisk(wantNext)

	cold := nativeSaveTestServer(t)
	cold.WorldDir = s.WorldDir
	if err := cold.loadNativeRandomSequences(); err != nil {
		t.Fatal(err)
	}
	if cold.randomSequences.capture() != nil {
		t.Fatal("loading marked the stream dirty")
	}
	if got := cold.drawRandomSequence(id, 1000000); got != 169076 {
		t.Errorf("resumed draw = %d", got)
	}
}

func TestRandomSequenceNonDrawingTrial(t *testing.T) {
	s := nativeSaveTestServer(t)
	const id = "test:loot"
	table := map[string]any{"random_sequence": id}
	_, trial := s.namedLootTrial(table)
	s.commitRandomSequence(id, trial)
	if s.randomSequences.streams[id] == nil || s.randomSequences.capture() != nil {
		t.Fatal("unused trial must register without scheduling a write")
	}
	_, advanced := s.namedLootTrial(table)
	advanced.NextIntN(1)
	s.commitRandomSequence(id, advanced)
	if s.randomSequences.capture() == nil {
		t.Fatal("one-candidate draw was not marked for saving")
	}
}

func TestRandomSequenceStartup(t *testing.T) {
	s := nativeSaveTestServer(t)
	if err := s.LoadWorld(); err != nil {
		t.Fatal(err)
	}
	path := nativeRandomSequencesPath(s.WorldDir)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("LoadWorld created file or failed: %v", err)
	}
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	var clean bool
	s.simulationAction(func() { clean = s.randomSequences.capture() == nil })
	got, err := readNativeSavedDataPayload(path)
	want := map[string]any{"salt": int32(0), "sequences": map[string]any{}}
	if err != nil || !clean || !reflect.DeepEqual(got, want) {
		t.Fatalf("initial sequences %v (%v), clean %v", got, err, clean)
	}
}
