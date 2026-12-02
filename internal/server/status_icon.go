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

type statusFavicon struct {
	uri      string
	tooLarge bool
}

// loadStatusFavicon selects the first regular file before validating it.
func (s *Server) loadStatusFavicon() statusFavicon {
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
			return statusFavicon{}
		}
		return icon
	}
	return statusFavicon{}
}

func readStatusFavicon(path string) (statusFavicon, error) {
	file, err := os.Open(path)
	if err != nil {
		return statusFavicon{}, err
	}
	defer file.Close()
	limit := base64.StdEncoding.DecodedLen(protocol.MaxStringLen - len(statusIconPrefix))
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil {
		return statusFavicon{}, err
	}
	tooLarge := len(data) > limit
	var imageData io.ReadSeeker = bytes.NewReader(data)
	if tooLarge {
		// Validate without retaining the rest of an icon that cannot fit.
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return statusFavicon{}, err
		}
		imageData = file
	}
	config, err := png.DecodeConfig(imageData)
	if err != nil {
		return statusFavicon{}, err
	}
	if config.Width != 64 || config.Height != 64 {
		return statusFavicon{}, fmt.Errorf("PNG is %dx%d, want 64x64", config.Width, config.Height)
	}
	if _, err := imageData.Seek(0, io.SeekStart); err != nil {
		return statusFavicon{}, err
	}
	if _, err := png.Decode(imageData); err != nil {
		return statusFavicon{}, err
	}
	if tooLarge {
		return statusFavicon{tooLarge: true}, nil
	}
	return statusFavicon{uri: statusIconPrefix + base64.StdEncoding.EncodeToString(data)}, nil
}
