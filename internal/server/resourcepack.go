package server

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"log"
	"strings"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
)

const (
	resourcePackDeclined   = 1
	resourcePackAccepted   = 3
	resourcePackDownloaded = 4
	resourcePackDiscarded  = 7
)

type serverResourcePack struct {
	offer    []byte
	required bool
}

func loadServerResourcePack(props *ServerProperties, url string) *serverResourcePack {
	if url == "" {
		return nil
	}
	id, ok := resourcePackID(props.Get("resource-pack-id"), url)
	if !ok {
		log.Print("Invalid resource-pack-id in server.properties")
		return nil
	}
	hash := props.Get("resource-pack-sha1")
	if hash == "" {
		hash = props.Get("resource-pack-hash")
	}
	if len(utf16Of(hash)) > 40 || len(utf16Of(url)) > protocol.MaxStringLen {
		log.Print("Resource pack URL or SHA-1 exceeds its packet field limit")
		return nil
	}
	prompt := resourcePackPrompt(props.Get("resource-pack-prompt"))
	required := strings.EqualFold(props.Get("require-resource-pack"), "true")
	var b protocol.Buffer
	b.UUID(id)
	// The Java limit counts UTF-16 units, but the wire length counts bytes.
	b.VarInt(int32(len(url)))
	b.Raw([]byte(url))
	b.String(hash)
	b.Bool(required)
	b.Bool(len(prompt) > 0)
	b.Raw(prompt)
	return &serverResourcePack{offer: b.Bytes(), required: required}
}

func resourcePackID(setting, url string) ([16]byte, bool) {
	if setting == "" {
		id := md5.Sum([]byte(url))
		id[6] = (id[6] & 0x0f) | 0x30
		id[8] = (id[8] & 0x3f) | 0x80
		return id, true
	}
	var id [16]byte
	if len(setting) != 36 || setting[8] != '-' || setting[13] != '-' || setting[18] != '-' || setting[23] != '-' {
		return id, false
	}
	n, err := hex.Decode(id[:], []byte(strings.ReplaceAll(setting, "-", "")))
	return id, err == nil && n == len(id)
}

func resourcePackPrompt(setting string) []byte {
	setting = strings.TrimSpace(setting)
	if setting == "" {
		return nil
	}
	var jsonValue any
	if json.Unmarshal([]byte(setting), &jsonValue) == nil && jsonValue != nil {
		value, err := advancementComponent(jsonValue)
		if err == nil && componentInvalid(value) == nil {
			var b bytes.Buffer
			if nbt.WriteUnnamed(&b, value) == nil {
				return b.Bytes()
			}
		}
	}
	log.Print("Invalid resource-pack-prompt in server.properties")
	return nil
}

func readResourcePackAction(data []byte) (int32, bool) {
	r := protocol.NewPacketReader(data)
	if _, err := r.UUID(); err != nil {
		return 0, false
	}
	action, err := r.VarInt()
	return action, err == nil && action >= 0 && action <= resourcePackDiscarded && r.Remaining() == 0
}

func (pack *serverResourcePack) configure(sess *Session) bool {
	if err := sess.write(sess.ids().ConfigResourcePackPush, pack.offer); err != nil {
		return false
	}
	for {
		p, err := sess.readConfigurationUntil(sess.ids().ConfigResourcePack)
		if err != nil {
			return false
		}
		action, ok := readResourcePackAction(p.Data)
		if !ok {
			return false
		}
		switch {
		case action == resourcePackAccepted || action == resourcePackDownloaded:
			// Progress responses leave Configuration waiting for a terminal status.
		case action == resourcePackDeclined && pack.required:
			sess.closing.Store(true)
			reason := translatable("multiplayer.requiredTexturePrompt.disconnect").content()
			_ = sess.write(sess.ids().ConfigDisconnect, reason)
			sess.flush(2 * time.Second)
			return false
		default:
			return true
		}
	}
}
