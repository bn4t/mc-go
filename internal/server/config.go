package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"
	"unicode"

	"mc-go/internal/protocol"
)

const finishConfigurationTimeout = 15 * time.Second

var errBadPacks = errors.New("bad known packs")

type knownPacksTrailingBytes int

func (extra knownPacksTrailingBytes) Error() string {
	return fmt.Sprintf("known packs reply has %d trailing bytes", extra)
}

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
	if extra := r.Remaining(); extra != 0 {
		return nil, knownPacksTrailingBytes(extra)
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
// version. The server announces its own selection before the client replies.
var knownPacksSelection = []packEntry{
	{namespace: "minecraft", id: "core", version: "26.2"},
}

// sendConfigBrand writes the channel followed by one brand string.
func (s *Server) sendConfigBrand(sess *Session) error {
	var b protocol.Buffer
	b.String("minecraft:brand")
	b.String("mc-go")
	return sess.write(sess.ids().ConfigPluginMessageCB, b.Bytes())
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
//  1. brand plugin message, optional server links, feature flags, known packs selection
//  2. read the client's Known Packs
//  3. send Registry Data (dimension_type + biome + ...)
//  4. update tags, then run the configured conduct and resource pack tasks
//  5. run the embedding's optional initial cookie exchange
//  6. Finish Configuration; wait for the ack -> Play
//
// Client Information can arrive at either stage before the finish ack.
func (s *Server) handleConfig(sess *Session) {
	var keepAlive configurationKeepAlive
	if sess.state.Load() == StateConfiguration {
		keepAlive = newConfigurationKeepAlive(s, time.Now())
	}
	if err := s.sendConfigBrand(sess); err != nil {
		return
	}
	if links := s.serverLinks; links != nil {
		if links.body == nil {
			sess.sendConfigurationDisconnect(packetEncodeError("server_links"))
			return
		}
		if err := sess.write(sess.ids().ConfigServerLinks, links.body); err != nil {
			return
		}
	}
	if err := s.sendFeatureFlags(sess); err != nil {
		return
	}
	if err := s.sendKnownPacks(sess); err != nil {
		return
	}
	p, err := sess.readConfigurationUntil(sess.ids().ConfigKnownPacks, &keepAlive)
	if err != nil || sess.replyKnownPacks(p.Data) != nil {
		return
	}
	if s.codeOfConduct != nil && !s.codeOfConduct.configure(sess, &keepAlive) {
		return
	}
	if s.resourcePack != nil && !s.resourcePack.configure(sess, &keepAlive) {
		return
	}
	if !s.configureInitialJavaCookie(sess, &keepAlive) {
		return
	}
	if !s.prepareConfigurationJoin(sess, &keepAlive) {
		return
	}
	if err := keepAlive.finish(sess); err != nil {
		return
	}
	if !sess.finishConfiguration(finishConfigurationTimeout, &keepAlive) || (sess.ver.Protocol == ProtocolVersion && !s.reserveJavaPlaySlot(sess, nil)) {
		return
	}
	s.handlePlay(sess)
}

func (sess *Session) replyKnownPacks(payload []byte) error {
	selected, err := parseKnownPacks(payload)
	if err != nil {
		sess.sendConfigurationDisconnect(translatable("disconnect.genericReason", sess.knownPacksFailureReason(err)))
		return net.ErrClosed
	}
	if err := sess.server.sendRegistries(sess, selected); err != nil {
		return err
	}
	return sess.server.sendUpdateTags(sess)
}

func (sess *Session) knownPacksFailureReason(err error) string {
	if sess.ver.Protocol != ProtocolVersion {
		return "Invalid Known Packs reply"
	}
	extra, _ := err.(knownPacksTrailingBytes)
	return "Internal Exception: " + javaPacketDecodeDetail(PacketStateConfiguration,
		"select_known_packs", "ServerboundSelectKnownPacks", int(extra))
}

func conductAcceptanceDecodeFailure(extra int) string {
	return "Internal Exception: " + javaPacketDecodeDetail(PacketStateConfiguration,
		"accept_code_of_conduct", "ServerboundAcceptCodeOfConductPacket", extra)
}

func configurationFinishDecodeFailure(extra int) string {
	return "Internal Exception: " + javaPacketDecodeDetail(PacketStateConfiguration,
		"finish_configuration", "ServerboundFinishConfigurationPacket", extra)
}

func (s *Server) reserveJavaPlaySlot(sess *Session, reentry *playReconfiguration) bool {
	reservationErr := net.ErrClosed
	var disconnectReason component
	s.simulationAction(func() {
		if s.ShuttingDown() || sess.gone() || sess.left || sess.persistenceSuperseded ||
			sess.state.Load() != StateConfiguration || sess.reconfiguration.Load() != reentry {
			return
		}
		disconnectReason = s.configurationAdmissionRefusal(sess)
		if disconnectReason.hasTranslation() {
			return
		}
		reservationErr = s.reservePlayerSlotOwned(&sess.playerRecord)
	})
	if errors.Is(reservationErr, errPlayerCapacity) {
		disconnectReason = translatable(serverFullTranslation)
	}
	if disconnectReason.hasTranslation() {
		// Finish was acknowledged, so the peer is reading Play. Keep the
		// connection outside Play presence while delivering its terminal packet.
		sess.closing.Store(true)
		if err := sess.write(sess.ids().PlayDisconnect, disconnectReason.content()); err == nil {
			sess.flush(2 * time.Second)
		}
	}
	return reservationErr == nil
}

func (s *Server) configurationAdmissionRefusal(sess *Session) component {
	beforeWhitelist, afterWhitelist := s.configurationBanReasons(sess)
	if beforeWhitelist.hasTranslation() {
		return beforeWhitelist
	}
	if !s.whitelistAllows(&sess.playerRecord, true) {
		return translatable(notWhitelistedTranslation)
	}
	return afterWhitelist
}

func (sess *Session) readConfigurationUntil(want int32, keepAlive *configurationKeepAlive) (protocol.Packet, error) {
	return sess.readConfigurationUntilDeadline(want, keepAlive, time.Time{})
}

func (sess *Session) readConfigurationUntilDeadline(want int32, keepAlive *configurationKeepAlive, limit time.Time) (protocol.Packet, error) {
	return sess.readConfigurationUntilReady(want, keepAlive, limit, nil)
}

// A preparation receipt can end the read without consuming a task response.
// The framed reader retains any partial packet across these read deadlines.
func (sess *Session) readConfigurationUntilReady(want int32, keepAlive *configurationKeepAlive, limit time.Time, ready <-chan struct{}) (protocol.Packet, error) {
	earlyFinish := false
	for {
		now := time.Now()
		if !limit.IsZero() && !now.Before(limit) {
			return protocol.Packet{}, context.DeadlineExceeded
		}
		readLimit := limit
		if ready != nil && !earlyFinish {
			select {
			case <-ready:
				return protocol.Packet{}, nil
			default:
			}
			poll := now.Add(250 * time.Millisecond)
			if readLimit.IsZero() || poll.Before(readLimit) {
				readLimit = poll
			}
		}
		if err := keepAlive.prepareReadUntil(sess, now, readLimit); err != nil {
			return protocol.Packet{}, err
		}
		p, err := sess.pr.ReadPacket()
		if err != nil {
			var timeout net.Error
			if (!keepAlive.nextPing.IsZero() || !readLimit.IsZero()) && errors.As(err, &timeout) && timeout.Timeout() {
				continue
			}
			return protocol.Packet{}, err
		}
		if earlyFinish {
			continue
		}
		if sess.ver.Protocol == ProtocolVersion && p.ID == sess.ids().ConfigAcceptCodeOfConduct && len(p.Data) != 0 {
			return protocol.Packet{}, sess.invalidConfigurationBody(conductAcceptanceDecodeFailure(len(p.Data)))
		}
		if sess.ver.Protocol == ProtocolVersion && p.ID != want {
			switch p.ID {
			case sess.ids().ConfigFinishAck:
				if len(p.Data) != 0 {
					return protocol.Packet{}, sess.invalidConfigurationBody(configurationFinishDecodeFailure(len(p.Data)))
				}
				// An early empty acknowledgment stops task dispatch.
				// The still-active heartbeat closes this phase on timeout.
				earlyFinish = true
				continue
			case sess.ids().ConfigAcceptCodeOfConduct, sess.ids().ConfigKnownPacks:
				if want == sess.ids().ConfigFinishAck {
					return protocol.Packet{}, net.ErrClosed
				}
				if p.ID == sess.ids().ConfigKnownPacks &&
					(want == sess.ids().ConfigAcceptConduct || want == sess.ids().ConfigResourcePack) {
					if err := sess.replyKnownPacks(p.Data); err != nil {
						return protocol.Packet{}, err
					}
					continue
				}
				if p.ID == sess.ids().ConfigAcceptCodeOfConduct {
					var task string
					switch want {
					case sess.ids().ConfigKnownPacks:
						task = "synchronize_registries"
					case sess.ids().ConfigResourcePack:
						task = "server_resource_pack"
					}
					if task != "" {
						detail := "Internal Exception: java.lang.IllegalStateException: Unexpected request for task finish, current task: " +
							task + ", requested: server_code_of_conduct"
						return protocol.Packet{}, sess.invalidConfigurationBody(detail)
					}
				}
				return protocol.Packet{}, sess.invalidConfigurationBody("Unexpected Configuration task response")
			}
		}
		if ready == nil && p.ID == want {
			return p, nil
		}
		if err := sess.handleConfigurationPacket(p, keepAlive); err != nil {
			return protocol.Packet{}, err
		}
	}
}

func (sess *Session) handleConfigurationPacket(p protocol.Packet, keepAlive *configurationKeepAlive) error {
	switch p.ID {
	case sess.ids().ConfigKnownPacks:
		if sess.ver.Protocol == ProtocolVersion {
			if _, err := parseKnownPacks(p.Data); err != nil {
				return sess.invalidConfigurationBody(sess.knownPacksFailureReason(err))
			}
		}
	case sess.ids().ConfigAcceptCodeOfConduct:
		if sess.ver.Protocol == ProtocolVersion {
			if len(p.Data) != 0 {
				return sess.invalidConfigurationBody(conductAcceptanceDecodeFailure(len(p.Data)))
			}
			return sess.invalidConfigurationBody("Internal Exception: java.lang.IllegalStateException: Unexpected request for task finish, current task: null, requested: server_code_of_conduct")
		}
	case sess.ids().ConfigFinishAck:
		if sess.ver.Protocol == ProtocolVersion && len(p.Data) != 0 {
			return sess.invalidConfigurationBody(configurationFinishDecodeFailure(len(p.Data)))
		}
	case sess.ids().ConfigKeepAliveSB:
		if extra := len(p.Data) - javaKeepAliveReplyBytes; sess.ver.Protocol == ProtocolVersion && extra != 0 {
			detail := javaPacketDecodeDetail(PacketStateConfiguration, "keep_alive", "ServerboundKeepAlivePacket", extra)
			return sess.invalidConfigurationBody("Internal Exception: " + detail)
		}
		return keepAlive.acceptEcho(sess, p.Data)
	case sess.ids().ConfigCookieResponse:
		if reentry := sess.reconfiguration.Load(); reentry == nil || !reentry.acceptCookieResponse(p.Data) {
			reason, accepted := sess.acceptCookieResponse(p.Data, PacketStateConfiguration)
			if !accepted {
				return sess.rejectConfigurationPacket(reason)
			}
			return nil
		}
	case sess.ids().ConfigClientInfo:
		latest := sess.ver.Protocol == ProtocolVersion
		info, trailing, valid := parseClientInfo(p.Data, latest)
		if !valid || trailing != 0 {
			if latest {
				detail := javaPacketDecodeDetail(PacketStateConfiguration, "client_information", clientInformationPacket, trailing)
				return sess.invalidConfigurationBody("Internal Exception: " + detail)
			}
			return nil
		}
		sess.infoMu.Lock()
		sess.info = info
		sess.infoMu.Unlock()
	case sess.ids().ConfigResourcePack:
		if sess.ver.Protocol == ProtocolVersion {
			action, trailing, valid := readResourcePackAction(p.Data)
			if !valid || trailing != 0 {
				detail := javaPacketDecodeDetail(PacketStateConfiguration, "resource_pack", resourcePackResponsePacket, trailing)
				return sess.invalidConfigurationBody("Internal Exception: " + detail)
			}
			if pack := sess.server.resourcePack; action == resourcePackDeclined && pack != nil && pack.required {
				return sess.rejectConfigurationPacket(translatable(requiredResourcePackDisconnect))
			}
		}
	case IDConfigCustomPayload:
		if sess.ver.Protocol == ProtocolVersion {
			if accepted, extra := sess.applyCustomPayload(p.Data); !accepted {
				detail := javaPacketDecodeDetail(PacketStateConfiguration, "custom_payload", "ServerboundCustomPayloadPacket", extra)
				return sess.invalidConfigurationBody("Internal Exception: " + detail)
			}
		}
	case IDConfigPongSB:
		if sess.ver.Protocol == ProtocolVersion && len(p.Data) != javaPongBodyBytes {
			detail := javaPacketDecodeDetail(PacketStateConfiguration, "pong", "ServerboundPongPacket", len(p.Data)-javaPongBodyBytes)
			return sess.invalidConfigurationBody("Internal Exception: " + detail)
		}
	case IDConfigCustomClickAction:
		if sess.ver.Protocol == ProtocolVersion {
			if trailing, valid := readCustomClickAction(p.Data); !valid || trailing != 0 {
				detail := javaPacketDecodeDetail(PacketStateConfiguration, "custom_click_action", customClickActionPacket, trailing)
				return sess.invalidConfigurationBody("Internal Exception: " + detail)
			}
		}
	default:
		if sess.ver.Protocol == ProtocolVersion {
			if _, registered := officialName(PacketStateConfiguration, PacketDirServerbound, p.ID); !registered {
				return sess.rejectConfigurationPacket(translatable("disconnect.genericReason", fmt.Sprintf("Unregistered Configuration packet ID %#x", p.ID)))
			}
		}
	}
	return nil
}

func (sess *Session) invalidConfigurationBody(detail string) error {
	return sess.rejectConfigurationPacket(translatable("disconnect.genericReason", detail))
}

func (sess *Session) rejectConfigurationPacket(reason component) error {
	sess.configBroadcastMu.Lock()
	open := sess.configBroadcastOpen
	sess.configBroadcastMu.Unlock()
	if open {
		sess.sendConfigurationDisconnect(reason)
	}
	return net.ErrClosed
}

func packetEncodeError(packet string) component {
	reason := "Internal Exception: io.netty.handler.codec.EncoderException: Failed to encode packet 'clientbound/minecraft:" + packet + "'"
	return translatable("disconnect.genericReason", reason)
}

func (sess *Session) sendConfigurationDisconnect(reason component) {
	sess.closing.Store(true)
	_ = sess.write(sess.ids().ConfigDisconnect, reason.content())
	sess.flush(2 * time.Second)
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
		if sess := s.findCommonSessionByName(name); sess != nil {
			sent = sess.writeCommon776(ids.ConfigPing, ids.PlayPing, body.Bytes())
		}
	})
	return sent
}

// finishConfiguration starts the acknowledgment deadline when the writer finishes
// the packet. Broadcasts stop before Finish enters the writer queue.
func (sess *Session) finishConfiguration(timeout time.Duration, keepAlive *configurationKeepAlive) bool {
	delivered := make(chan struct{})
	sess.configBroadcastMu.Lock()
	sess.configBroadcastOpen = false
	err := sess.writePacket(sendPkt{id: sess.ids().ConfigFinish, delivered: delivered})
	sess.configBroadcastMu.Unlock()
	if err != nil {
		return false
	}
	select {
	case <-sess.done:
		return false
	case <-delivered:
	}
	if keepAlive == nil {
		keepAlive = &configurationKeepAlive{}
	}
	ack, err := sess.readConfigurationUntilDeadline(sess.ids().ConfigFinishAck, keepAlive, time.Now().Add(timeout))
	sess.endCookieRequests()
	if err != nil || len(ack.Data) != 0 || sess.conn.SetReadDeadline(time.Time{}) != nil {
		return false
	}
	if sess.ver.Protocol == ProtocolVersion {
		sess.server.simulation.packets.awaitTurn(sess)
	}
	return true
}

func parseServerLink(value string) string {
	parsed, err := url.Parse(value)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") ||
		strings.IndexFunc(value, unicode.IsSpace) >= 0 || javaStringLength(value) > protocol.MaxStringLen {
		return ""
	}
	return value
}

// findCommonSessionByName admits Configuration control packets without exposing
// the pending connection to ordinary gameplay commands.
func (s *Server) findCommonSessionByName(name string) *Session {
	if sess := s.findSessionByName(name); sess != nil {
		return sess
	}
	var found *Session
	s.sessions.Range(func(_, value any) bool {
		sess := value.(*Session)
		if sess.state.Load() == StateConfiguration && sess.ver.Protocol == ProtocolVersion &&
			!sess.gone() && !sess.persistenceSuperseded && sess.getName() == name &&
			(found == nil || sess.id > found.id) {
			found = sess
		}
		return true
	})
	return found
}
