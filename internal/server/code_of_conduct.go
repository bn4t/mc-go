package server

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"mc-go/internal/protocol"
)

type conductTexts struct {
	byLocale map[string]string
	fallback string
}

var conductColorCode = regexp.MustCompile("§[0-9A-FK-ORa-fk-or]")

func loadCodeOfConduct(directory string) (conductTexts, error) {
	info, err := os.Lstat(directory)
	if err != nil {
		return conductTexts{}, err
	}
	if !info.IsDir() {
		return conductTexts{}, fmt.Errorf("%s is not a directory", directory)
	}
	root, err := filepath.Abs(directory)
	if err != nil {
		return conductTexts{}, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return conductTexts{}, err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return conductTexts{}, err
	}

	texts := conductTexts{byLocale: make(map[string]string)}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".txt") {
			continue
		}
		path, err := filepath.EvalSymlinks(filepath.Join(root, name))
		if err != nil {
			return conductTexts{}, err
		}
		if filepath.Dir(path) != root {
			return conductTexts{}, fmt.Errorf("code of conduct file %q resolves outside %s", name, root)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return conductTexts{}, err
		}
		if !utf8.Valid(data) {
			return conductTexts{}, fmt.Errorf("code of conduct file %q is not UTF-8", name)
		}
		text := strings.ReplaceAll(string(data), "\r\n", "\n")
		text = strings.ReplaceAll(text, "\r", "\n")
		text = conductColorCode.ReplaceAllString(strings.TrimSuffix(text, "\n"), "")
		if javaStringLength(text) > protocol.MaxStringLen {
			return conductTexts{}, fmt.Errorf("code of conduct file %q is too long for the protocol", name)
		}
		locale := strings.ToLower(strings.TrimSuffix(name, ".txt"))
		if _, exists := texts.byLocale[locale]; exists {
			return conductTexts{}, fmt.Errorf("duplicate code of conduct locale %q", locale)
		}
		if len(texts.byLocale) == 0 || locale == "en_us" {
			texts.fallback = text
		}
		texts.byLocale[locale] = text
	}
	return texts, nil
}

func (s *Server) configureCodeOfConduct(sess *Session) bool {
	if len(s.codeOfConduct.byLocale) == 0 {
		return true
	}
	sess.infoMu.Lock()
	locale := strings.ToLower(sess.info.Locale)
	sess.infoMu.Unlock()
	text, found := s.codeOfConduct.byLocale[locale]
	if !found {
		text = s.codeOfConduct.fallback
	}
	var body protocol.Buffer
	body.VarInt(int32(len(text)))
	body.Raw([]byte(text))
	if err := sess.write(sess.ids().ConfigCodeOfConduct, body.Bytes()); err != nil {
		return false
	}
	for {
		packet, err := sess.pr.ReadPacket()
		if err != nil {
			return false
		}
		if packet.ID == sess.ids().ConfigAcceptCodeOfConduct {
			if len(packet.Data) != 0 {
				s.disconnectConfiguration(sess, translatable("disconnect.genericReason", "Invalid Code of Conduct acknowledgment"))
				return false
			}
			return true
		}
		if !s.handleConfigurationPacket(sess, packet) {
			return false
		}
	}
}
