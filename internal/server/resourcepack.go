package server

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"strings"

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
				const prefix = "Internal Exception: io.netty.handler.codec.DecoderException: "
				const packet = "serverbound/minecraft:resource_pack"
				diagnostic := prefix + "Failed to decode packet '" + packet + "'"
				if trailing != 0 {
					diagnostic = fmt.Sprintf(prefix+"java.io.IOException: Packet configuration/"+packet+
						" (ServerboundResourcePackPacket) was larger than I expected, found %d bytes extra whilst reading packet "+packet, trailing)
				}
				sess.sendConfigurationDisconnect(translatable("disconnect.genericReason", diagnostic))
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
