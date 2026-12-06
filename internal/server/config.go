package server

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"
	"unicode"

	"mc-go/internal/protocol"
)

var errBadPacks = errors.New("bad known packs")

const (
	finishConfigurationTimeout = 15 * time.Second
	configurationReadTimeout   = 30 * time.Second
)

// packEntry is one Known Packs entry: namespace + id + version.
// Wire shape, clean-room from the public protocol docs:
// VarInt count, then String namespace, String id, String version.
type packEntry struct {
	namespace string
	id        string
	version   string
}

func parseKnownPacks(data []byte) ([]packEntry, error) {
	r := protocol.NewPacketReader(data)
	n, err := r.VarInt()
	if err != nil {
		return nil, err
	}
	if n < 0 || n > 64 {
		return nil, errBadPacks
	}
	out := make([]packEntry, 0, n)
	for i := int32(0); i < n; i++ {
		ns, err := readJavaString(r, protocol.MaxStringLen)
		if err != nil {
			return nil, err
		}
		id, err := readJavaString(r, protocol.MaxStringLen)
		if err != nil {
			return nil, err
		}
		ver, err := readJavaString(r, protocol.MaxStringLen)
		if err != nil {
			return nil, err
		}
		out = append(out, packEntry{ns, id, ver})
	}
	if r.Remaining() != 0 {
		return nil, errBadPacks
	}
	return out, nil
}

func writeKnownPacks(b *protocol.Buffer, packs []packEntry) {
	b.VarInt(int32(len(packs)))
	for _, p := range packs {
		b.String(p.namespace)
		b.String(p.id)
		b.String(p.version)
	}
}

// knownPacksSelection is the pack set this server ships, matching the
// vanilla selection observed over the wire: minecraft:core at the data
// version. The server announces its own selection; it never mirrors the
// client's (a real client offering a different version must receive
// full registry payloads, which we always send).
var knownPacksSelection = []packEntry{
	{namespace: "minecraft", id: "core", version: "26.2"},
}

// sendConfigBrand sends the vanilla brand plugin message: channel
// minecraft:brand, payload a String with the server brand.
func (s *Server) sendConfigBrand(sess *Session) error {
	var b protocol.Buffer
	b.String("minecraft:brand")
	b.String("mc-go")
	return sess.write(sess.ids().ConfigPluginMessageCB, b.Bytes())
}

func parseServerLink(value string) string {
	parsed, err := url.Parse(value)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") ||
		strings.IndexFunc(value, unicode.IsSpace) >= 0 || javaStringLength(value) > protocol.MaxStringLen {
		return ""
	}
	return value
}

func (s *Server) sendConfigServerLinks(sess *Session) error {
	if s.bugReportLink == "" {
		return nil
	}
	var body protocol.Buffer
	body.VarInt(1)
	body.Bool(true) // built-in link type
	body.VarInt(int32(ServerLinkBugReport))
	writeJavaString(&body, s.bugReportLink)
	return sess.write(sess.ids().ConfigServerLinks, body.Bytes())
}

// sendFeatureFlags sends the enabled feature flags. Vanilla enables
// minecraft:vanilla on a normal server.
func (s *Server) sendFeatureFlags(sess *Session) error {
	var b protocol.Buffer
	profile, err := sess.javaProfile()
	if err != nil {
		return err
	}
	minecarts := s.MinecartImprovements && sess.ver.Protocol == ProtocolVersion
	count := len(profile.config.featureFlags)
	if minecarts {
		count++
	}
	b.VarInt(int32(count))
	for _, flag := range profile.config.featureFlags {
		b.String(flag)
	}
	if minecarts {
		b.String("minecraft:minecart_improvements")
	}
	return sess.write(sess.ids().ConfigFeatureFlags, b.Bytes())
}

func (s *Server) sendKnownPacks(sess *Session) error {
	profile, err := sess.javaProfile()
	if err != nil {
		return err
	}
	var b protocol.Buffer
	writeKnownPacks(&b, profile.config.knownPacks)
	return sess.write(sess.ids().ConfigKnownPacksCB, b.Bytes())
}

// handleConfig runs the Configuration stage in vanilla order:
//  1. brand plugin message, optional server links, feature flags, known packs
//  2. read the client's Known Packs
//  3. send Registry Data (dimension_type + biome + ...)
//  4. update tags, then run the configured conduct and resource-pack tasks
//  5. send Finish Configuration; wait for the ack -> Play
//
// Client Information can arrive at any point before the ack.
func (s *Server) handleConfig(sess *Session) {
	pending, ready := s.prepareConfiguration(sess)
	if ready && sess.finishConfiguration(finishConfigurationTimeout, pending) {
		s.handlePlay(sess)
	}
}

func (s *Server) prepareConfiguration(sess *Session) (pending *keepAliveProbe, ready bool) {
	if err := s.sendConfigBrand(sess); err != nil {
		return nil, false
	}
	if err := s.sendConfigServerLinks(sess); err != nil {
		return nil, false
	}
	if err := s.sendFeatureFlags(sess); err != nil {
		return nil, false
	}
	if err := s.sendKnownPacks(sess); err != nil {
		return nil, false
	}
	stop := sess.runKeepAlive(StateConfiguration)
	defer func() { pending = stop() }()
	packs, ok := s.awaitKnownPacks(sess)
	if !ok {
		return nil, false
	}
	if err := s.sendRegistries(sess, packs); err != nil {
		return nil, false
	}
	if err := s.sendUpdateTags(sess); err != nil {
		return nil, false
	}
	if !s.configureCodeOfConduct(sess) {
		return nil, false
	}
	return nil, s.configureResourcePack(sess)
}

func (sess *Session) writeConfigurationBroadcast(id int32, body []byte) bool {
	sess.configBroadcastMu.Lock()
	defer sess.configBroadcastMu.Unlock()
	return sess.configBroadcastOpen && sess.write(id, body) == nil
}

// writeCommon776 selects the state-specific ID under simulation ownership.
func (sess *Session) writeCommon776(configurationID, playID int32, body []byte) bool {
	stage := sess.state.Load()
	if (stage != StatePlay && stage != StateConfiguration) || sess.ver.Protocol != ProtocolVersion {
		return false
	}
	if stage == StateConfiguration {
		return sess.writeConfigurationBroadcast(configurationID, body)
	}
	return sess.write(playID, body) == nil
}

// SendClientPing queues a common Ping token for a named 26.2 connection
// during initial Configuration or Play.
func (s *Server) SendClientPing(name string, token int32) bool {
	var body protocol.Buffer
	body.Int(token)
	ids := LatestVersion().IDs
	var sent bool
	s.simulationAction(func() {
		if sess := s.findSessionByName(name); sess != nil {
			sent = sess.writeCommon776(ids.ConfigPing, ids.PlayPing, body.Bytes())
		}
	})
	return sent
}

func (sess *Session) finishConfiguration(timeout time.Duration, pending *keepAliveProbe) bool {
	delivered := make(chan struct{})
	sess.configBroadcastMu.Lock()
	sess.configBroadcastOpen = false
	err := sess.writePacket(sendPkt{id: sess.ids().ConfigFinish, delivered: delivered})
	sess.configBroadcastMu.Unlock()
	if err != nil {
		return false
	}
	// Time the acknowledgment from delivery, excluding any registry
	// packets still ahead of Finish Configuration in the writer queue.
	select {
	case <-sess.done:
		return false
	case <-delivered:
	}
	if pending != nil {
		select {
		case <-pending.delivered:
		default:
			pending = nil
		}
	}
	if err := sess.conn.SetReadDeadline(time.Now().Add(timeout)); err != nil {
		return false
	}
	for {
		p, err := sess.pr.ReadPacket()
		if err != nil {
			return false
		}
		switch p.ID {
		case sess.ids().ConfigKeepAliveSB:
			if sess.ver.Protocol == ProtocolVersion {
				reply := protocol.NewPacketReader(p.Data)
				id, err := reply.Long()
				if pending == nil || err != nil || reply.Remaining() != 0 || pending.id != id {
					return false
				}
				sess.recordKeepAliveRoundTrip(time.Since(pending.queued))
				pending = nil
			}
		case sess.ids().ConfigClientInfo:
			if !sess.applyClientInfo(p.Data) && sess.ver.Protocol == ProtocolVersion {
				return false
			}
		case IDConfigCustomPayload:
			if sess.ver.Protocol == ProtocolVersion && !sess.applyCustomPayload(p.Data) {
				return false
			}
		case IDConfigPongSB:
			if sess.ver.Protocol == ProtocolVersion && len(p.Data) != 4 {
				return false
			}
		case IDConfigCustomClickAction:
			if sess.ver.Protocol == ProtocolVersion && !validCustomClickAction(p.Data) {
				return false
			}
		case sess.ids().ConfigResourcePackSB:
			if sess.ver.Protocol == ProtocolVersion {
				action, ok := parseResourcePackResponse(p.Data)
				if !ok || (action == resourcePackDeclined && sess.server.resourcePack.requiresPack()) {
					return false
				}
			}
		case IDConfigCookieResponse:
			if sess.ver.Protocol == ProtocolVersion {
				if _, ok := sess.acceptCookieResponse(p.Data, PacketStateConfiguration); !ok {
					sess.closeQueue()
					return false
				}
			}
		case sess.ids().ConfigKnownPacks, sess.ids().ConfigAcceptCodeOfConduct:
			if sess.ver.Protocol == ProtocolVersion {
				// Vanilla closes directly for invalid task replies once Finish
				// Configuration is sent.
				sess.closeQueue()
				return false
			}
		case sess.ids().ConfigFinishAck:
			sess.endCookieRequests()
			return len(p.Data) == 0 && sess.conn.SetReadDeadline(time.Time{}) == nil
		default:
			if sess.unregisteredConfigurationPacket(p.ID) {
				sess.closeQueue()
				return false
			}
		}
	}
}

func (s *Server) awaitKnownPacks(sess *Session) ([]packEntry, bool) {
	for {
		p, err := sess.pr.ReadPacket()
		if err != nil {
			return nil, false
		}
		switch p.ID {
		case sess.ids().ConfigKnownPacks:
			packs, err := parseKnownPacks(p.Data)
			if err != nil {
				s.disconnectConfiguration(sess, translatable("disconnect.genericReason", "Invalid Known Packs reply"))
				return nil, false
			}
			return packs, true
		default:
			if !s.handleConfigurationPacket(sess, p) {
				return nil, false
			}
		}
	}
}

func (s *Server) handleConfigurationPacket(sess *Session, p protocol.Packet) bool {
	switch p.ID {
	case sess.ids().ConfigClientInfo:
		if !sess.applyClientInfo(p.Data) && sess.ver.Protocol == ProtocolVersion {
			s.disconnectConfiguration(sess, translatable("disconnect.genericReason", "Invalid Client Information"))
			return false
		}
	case IDConfigCustomPayload:
		if sess.ver.Protocol == ProtocolVersion && !sess.applyCustomPayload(p.Data) {
			s.disconnectConfiguration(sess, translatable("disconnect.genericReason", "Invalid Custom Payload"))
			return false
		}
	case IDConfigPongSB:
		if sess.ver.Protocol == ProtocolVersion && len(p.Data) != 4 {
			s.disconnectConfiguration(sess, translatable("disconnect.genericReason", "Invalid Pong"))
			return false
		}
	case IDConfigCustomClickAction:
		if sess.ver.Protocol == ProtocolVersion && !validCustomClickAction(p.Data) {
			s.disconnectConfiguration(sess, translatable("disconnect.genericReason", "Invalid Custom Click Action"))
			return false
		}
	case sess.ids().ConfigResourcePackSB:
		if sess.ver.Protocol == ProtocolVersion {
			action, ok := parseResourcePackResponse(p.Data)
			if !ok {
				s.disconnectConfiguration(sess, translatable("disconnect.genericReason", "Invalid Resource Pack response"))
				return false
			}
			if action == resourcePackDeclined && s.resourcePack.requiresPack() {
				s.disconnectConfiguration(sess, translatable(requiredResourcePackDisconnect))
				return false
			}
		}
	case sess.ids().ConfigKeepAliveSB:
		return s.handleKeepAliveReply(sess, p.Data, StateConfiguration)
	case IDConfigCookieResponse:
		if sess.ver.Protocol == ProtocolVersion {
			if reason, ok := sess.acceptCookieResponse(p.Data, PacketStateConfiguration); !ok {
				s.disconnectConfiguration(sess, reason)
				return false
			}
		}
	case sess.ids().ConfigFinishAck:
		if sess.ver.Protocol == ProtocolVersion {
			if len(p.Data) != 0 {
				s.disconnectConfiguration(sess, translatable("disconnect.genericReason", "Invalid Finish Configuration acknowledgment"))
				return false
			}
			// An early terminal reply stops packet dispatch. Either the
			// socket's read timeout or the outgoing heartbeat can close it.
			if sess.conn.SetReadDeadline(time.Now().Add(configurationReadTimeout)) == nil {
				_, _ = io.Copy(io.Discard, sess.conn)
			}
			return false
		}
	case sess.ids().ConfigAcceptCodeOfConduct:
		if sess.ver.Protocol == ProtocolVersion {
			s.disconnectConfiguration(sess, translatable("disconnect.genericReason", "Unexpected Code of Conduct acknowledgment"))
			return false
		}
	default:
		if sess.unregisteredConfigurationPacket(p.ID) {
			s.disconnectConfiguration(sess, translatable("disconnect.genericReason",
				fmt.Sprintf("Unregistered Configuration packet ID %#x", p.ID)))
			return false
		}
	}
	return true
}

func (sess *Session) unregisteredConfigurationPacket(id int32) bool {
	if sess.ver.Protocol != ProtocolVersion {
		return false
	}
	_, registered := officialName(PacketStateConfiguration, PacketDirServerbound, id)
	return !registered
}

func (s *Server) disconnectConfiguration(sess *Session, reason component) {
	sess.closing.Store(true)
	_ = sess.writePacket(sendPkt{id: sess.ids().ConfigDisconnect, data: reason.content(), terminal: true})
	sess.flush(2 * time.Second)
	_ = sess.conn.Close()
}
