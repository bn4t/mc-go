package server

import (
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"encoding/json"
	"log"
	"strconv"
	"strings"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
)

const (
	resourcePackResponsePacket = "ServerboundResourcePackPacket"
	resourcePackDeclined       = 1
	resourcePackAccepted       = 3
	resourcePackDownloaded     = 4
	resourcePackDiscarded      = 7
)

type serverResourcePack struct {
	offer                []byte
	required             bool
	configurationFailure component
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
	required := strings.EqualFold(props.Get("require-resource-pack"), "true")
	if len(utf16Of(hash)) > 40 {
		log.Print("Resource pack SHA-1 exceeds its packet field limit")
		return &serverResourcePack{required: required, configurationFailure: translatable("multiplayer.disconnect.configuration_error")}
	}
	if len(utf16Of(url)) > protocol.MaxStringLen {
		log.Print("Resource pack URL exceeds its packet field limit")
		return &serverResourcePack{required: required, configurationFailure: configurationEncodeError("resource_pack_push")}
	}
	prompt := resourcePackPrompt(props.Get("resource-pack-prompt"))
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
	if len(utf16Of(setting)) > 36 {
		return id, false
	}
	parts := strings.Split(strings.Map(packIDHexDigit, setting), "-")
	var groups [5]uint64
	if len(parts) != len(groups) {
		return id, false
	}
	for i, part := range parts {
		value, err := strconv.ParseInt(part, 16, 64)
		if err != nil {
			return id, false
		}
		groups[i] = uint64(value)
	}
	binary.BigEndian.PutUint32(id[:4], uint32(groups[0]))
	binary.BigEndian.PutUint16(id[4:6], uint16(groups[1]))
	binary.BigEndian.PutUint16(id[6:8], uint16(groups[2]))
	binary.BigEndian.PutUint64(id[8:], groups[3]<<48|groups[4]&0xffffffffffff)
	return id, true
}

// Java's UUID parser accepts decimal digits and fullwidth hex letters in
// addition to ASCII. Its character-by-character parser uses BMP code units.
func packIDHexDigit(r rune) rune {
	switch {
	case r >= 'Ａ' && r <= 'Ｆ':
		return 'A' + r - 'Ａ'
	case r >= 'ａ' && r <= 'ｆ':
		return 'a' + r - 'ａ'
	}
	return javaDecimalDigit(r)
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

func readResourcePackAction(data []byte) (action int32, trailing int, valid bool) {
	r := protocol.NewPacketReader(data)
	if _, err := r.UUID(); err != nil {
		return 0, 0, false
	}
	action, err := r.VarInt()
	if err != nil || action < 0 || action > resourcePackDiscarded {
		return 0, 0, false
	}
	return action, r.Remaining(), true
}

func (pack *serverResourcePack) configure(sess *Session, keepAlive *configurationKeepAlive) bool {
	if pack.offer == nil {
		sess.sendConfigurationDisconnect(pack.configurationFailure)
		return false
	}
	if err := sess.write(sess.ids().ConfigResourcePackPush, pack.offer); err != nil {
		return false
	}
	for {
		p, err := sess.readConfigurationUntil(sess.ids().ConfigResourcePack, keepAlive)
		if err != nil {
			return false
		}
		action, trailing, valid := readResourcePackAction(p.Data)
		if !valid || trailing != 0 {
			if sess.ver.Protocol == ProtocolVersion {
				detail := javaPacketDecodeDetail(PacketStateConfiguration, "resource_pack", resourcePackResponsePacket, trailing)
				sess.sendConfigurationDisconnect(translatable("disconnect.genericReason", "Internal Exception: "+detail))
			}
			return false
		}
		switch {
		case action == resourcePackAccepted || action == resourcePackDownloaded:
			// Progress responses leave Configuration waiting for a terminal status.
		case action == resourcePackDeclined && pack.required:
			sess.sendConfigurationDisconnect(translatable("multiplayer.requiredTexturePrompt.disconnect"))
			return false
		default:
			return true
		}
	}
}
