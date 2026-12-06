package server

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"io"
	"log"
	"os"
	"path/filepath"

	"mc-go/internal/protocol"
)

func (s *Server) loadServerIcon() {
	s.serverIconPNG, s.serverIconURL = nil, ""
	paths := [2]struct{ dir, file string }{{s.ServerDir, "server-icon.png"}, {s.WorldDir, "icon.png"}}
	for _, source := range paths {
		if source.dir == "" {
			continue
		}
		path := filepath.Join(source.dir, source.file)
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		icon := readServerIcon(path)
		if icon == nil {
			log.Printf("invalid server icon %s", path)
			return
		}
		s.serverIconPNG = icon
		const prefix = "data:image/png;base64,"
		if len(prefix)+base64.StdEncoding.EncodedLen(len(icon)) <= protocol.MaxStringLen {
			s.serverIconURL = prefix + base64.StdEncoding.EncodeToString(icon)
		}
		return
	}
}

func readServerIcon(path string) []byte {
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	icon, err := io.ReadAll(io.LimitReader(file, protocol.MaxPacketLen+1))
	if err != nil || len(icon) < 24 || len(icon) > protocol.MaxPacketLen {
		return nil
	}
	const pngHeader = "\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR"
	if !bytes.HasPrefix(icon, []byte(pngHeader)) || binary.BigEndian.Uint32(icon[16:20]) != 64 || binary.BigEndian.Uint32(icon[20:24]) != 64 {
		return nil
	}
	return icon
}
