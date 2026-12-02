package server

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"mc-go/internal/protocol"
)

func TestCodeOfConductStartupFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "codeofconduct")
	if _, err := loadCodeOfConduct(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing directory error = %v", err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "en_us.TXT"), []byte{0xff}, 0o600); err != nil {
		t.Fatal(err)
	}
	if texts, err := loadCodeOfConduct(dir); err != nil || texts != nil {
		t.Fatalf("directory without .txt files gave texts %v and error %v", texts, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "PL_pl.txt"), []byte("§BZażółć\r\nPozostaw §x.\r"), 0o600); err != nil {
		t.Fatal(err)
	}
	texts, err := loadCodeOfConduct(dir)
	if err != nil || texts == nil {
		t.Fatalf("code-of-conduct texts %v, error %v", texts, err)
	}
	for _, encoded := range [][]byte{texts.fallback, texts.byLocale["pl_pl"]} {
		r := protocol.NewPacketReader(encoded)
		if text, err := r.String(); err != nil || text != "Zażółć\nPozostaw §x." || r.Remaining() != 0 {
			t.Fatalf("text = %q, trailing %d, error %v", text, r.Remaining(), err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "fr_fr.txt"), []byte{0xff}, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadCodeOfConduct(dir); err == nil {
		t.Fatal("accepted an invalid UTF-8 .txt file")
	}
}
