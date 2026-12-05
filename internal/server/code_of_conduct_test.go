package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCodeOfConductRejectsFileOutsideDirectory(t *testing.T) {
	serverDir := t.TempDir()
	directory := filepath.Join(serverDir, "codeofconduct")
	outside := filepath.Join(serverDir, "outside.txt")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte("outside fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(directory, "en_us.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := loadCodeOfConduct(directory); err == nil || !strings.Contains(err.Error(), "resolves outside") {
		t.Fatalf("want external conduct path rejected, got %v", err)
	}
}
