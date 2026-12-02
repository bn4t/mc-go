package server

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image/png"
	"io"
	"log"
	"os"
	"path/filepath"

	"mc-go/internal/protocol"
)

const statusIconPrefix = "data:image/png;base64,"

// loadStatusFavicon selects the first regular file before validating it.
func (s *Server) loadStatusFavicon() string {
	for _, candidate := range []struct{ dir, name string }{
		{s.ServerDir, "server-icon.png"},
		{s.WorldDir, "icon.png"},
	} {
		if candidate.dir == "" {
			continue
		}
		path := filepath.Join(candidate.dir, candidate.name)
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		icon, err := readStatusFavicon(path)
		if err != nil {
			log.Printf("status icon %s: %v", path, err)
			return ""
		}
		return icon
	}
	return ""
}

func readStatusFavicon(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	limit := base64.StdEncoding.DecodedLen(protocol.MaxStringLen - len(statusIconPrefix))
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil {
		return "", err
	}
	if len(data) > limit {
		return "", fmt.Errorf("PNG exceeds the %d-byte status string limit after encoding", protocol.MaxStringLen)
	}
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	if config.Width != 64 || config.Height != 64 {
		return "", fmt.Errorf("PNG is %dx%d, want 64x64", config.Width, config.Height)
	}
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		return "", err
	}
	return statusIconPrefix + base64.StdEncoding.EncodeToString(data), nil
}
