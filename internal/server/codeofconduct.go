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

var conductFormatting = regexp.MustCompile(`§[0-9A-Fa-fK-Ok-oRr]`)
var conductLineEndings = strings.NewReplacer("\r\n", "\n", "\r", "\n")

type codeOfConductTexts struct {
	byLocale map[string][]byte
	fallback []byte
}

func loadCodeOfConduct(dir string) (*codeOfConductTexts, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s must be a directory", dir)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	dir, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, err
	}
	folder, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer folder.Close()
	// Read directory order so fallback matches the native first-entry rule.
	names, err := folder.Readdirnames(-1)
	if err != nil {
		return nil, err
	}
	texts := &codeOfConductTexts{byLocale: make(map[string][]byte)}
	for _, name := range names {
		stem, ok := strings.CutSuffix(name, ".txt")
		if !ok {
			continue
		}
		locale := strings.ToLower(stem)
		if _, exists := texts.byLocale[locale]; exists {
			return nil, fmt.Errorf("duplicate code-of-conduct locale %q", locale)
		}
		text, err := readCodeOfConductFile(dir, name)
		if err != nil {
			return nil, err
		}
		if len(texts.byLocale) == 0 || locale == "en_us" {
			texts.fallback = text
		}
		texts.byLocale[locale] = text
	}
	if len(texts.byLocale) == 0 {
		return nil, nil
	}
	return texts, nil
}

func readCodeOfConductFile(dir, name string) ([]byte, error) {
	path, err := filepath.EvalSymlinks(filepath.Join(dir, name))
	if err != nil {
		return nil, err
	}
	if filepath.Dir(path) != dir {
		return nil, fmt.Errorf("code-of-conduct file %q resolves outside %s", name, dir)
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("code-of-conduct file %q must be a regular file", name)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(raw) {
		return nil, fmt.Errorf("code-of-conduct file %q is not UTF-8", name)
	}
	text := conductLineEndings.Replace(string(raw))
	text = conductFormatting.ReplaceAllString(strings.TrimSuffix(text, "\n"), "")
	return protocol.EncodeJavaString([]byte(text)), nil
}

func (texts *codeOfConductTexts) configure(sess *Session, keepAlive *configurationKeepAlive) bool {
	sess.infoMu.Lock()
	locale := sess.info.Locale
	sess.infoMu.Unlock()
	text, ok := texts.byLocale[strings.ToLower(locale)]
	if !ok {
		text = texts.fallback
	}
	if text == nil || sess.write(sess.ids().ConfigCodeOfConduct, text) != nil {
		return false
	}
	ack, err := sess.readConfigurationUntil(sess.ids().ConfigAcceptConduct, keepAlive)
	return err == nil && len(ack.Data) == 0
}
