package server

import (
	"context"
	"errors"
	"net"
	"time"

	"mc-go/internal/protocol"
)

var errBadPacks = errors.New("bad known packs")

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
		ns, err := r.String()
		if err != nil {
			return nil, err
		}
		id, err := r.String()
		if err != nil {
			return nil, err
		}
		ver, err := r.String()
		if err != nil {
			return nil, err
		}
		out = append(out, packEntry{ns, id, ver})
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
	b.VarInt(int32(len(profile.config.featureFlags)))
	for _, flag := range profile.config.featureFlags {
		b.String(flag)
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
			const reason = "Internal Exception: io.netty.handler.codec.EncoderException: Failed to encode packet 'clientbound/minecraft:server_links'"
			sess.sendConfigurationDisconnect(translatable("disconnect.genericReason", reason))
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
	if err != nil {
		return
	}
	selected, err := parseKnownPacks(p.Data)
	if err != nil {
		return
	}
	if err := s.sendRegistries(sess, selected); err != nil {
		return
	}
	if err := s.sendUpdateTags(sess); err != nil {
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
	if err := keepAlive.finish(sess); err != nil {
		return
	}
	if err := sess.write(sess.ids().ConfigFinish, nil); err != nil {
		return
	}
	ack, err := sess.readConfigurationUntil(sess.ids().ConfigFinishAck, &keepAlive)
	if err != nil {
		return
	}
	if sess.ver.Protocol == ProtocolVersion && (len(ack.Data) != 0 || !s.reserveJavaPlaySlot(sess, nil)) {
		return
	}
	s.handlePlay(sess)
}

func (s *Server) reserveJavaPlaySlot(sess *Session, reentry *playReconfiguration) bool {
	reservationErr := net.ErrClosed
	var disconnectReason component
	s.simulationAction(func() {
		if s.ShuttingDown() || sess.gone() || sess.left || sess.persistenceSuperseded ||
			sess.state.Load() != StateConfiguration || sess.reconfiguration.Load() != reentry {
			return
		}
		beforeWhitelist, afterWhitelist := s.configurationBanReasons(sess)
		if beforeWhitelist.hasTranslation() {
			disconnectReason = beforeWhitelist
			return
		}
		if !s.whitelistAllows(&sess.playerRecord, true) {
			disconnectReason = translatable(notWhitelistedTranslation)
			return
		}
		if afterWhitelist.hasTranslation() {
			disconnectReason = afterWhitelist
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

func (sess *Session) readConfigurationUntil(want int32, keepAlive *configurationKeepAlive) (protocol.Packet, error) {
	return sess.readConfigurationUntilDeadline(want, keepAlive, time.Time{})
}

func (sess *Session) readConfigurationUntilDeadline(want int32, keepAlive *configurationKeepAlive, limit time.Time) (protocol.Packet, error) {
	for {
		now := time.Now()
		if !limit.IsZero() && !now.Before(limit) {
			return protocol.Packet{}, context.DeadlineExceeded
		}
		if err := keepAlive.prepareReadUntil(sess, now, limit); err != nil {
			return protocol.Packet{}, err
		}
		p, err := sess.pr.ReadPacket()
		if err != nil {
			var timeout net.Error
			if (!keepAlive.nextPing.IsZero() || !limit.IsZero()) && errors.As(err, &timeout) && timeout.Timeout() {
				continue
			}
			return protocol.Packet{}, err
		}
		switch p.ID {
		case want:
			return p, nil
		case sess.ids().ConfigResourcePack:
			if sess.ver.Protocol == ProtocolVersion && want == sess.ids().ConfigFinishAck {
				_, trailing, valid := readResourcePackAction(p.Data)
				if !valid || trailing != 0 {
					return protocol.Packet{}, net.ErrClosed
				}
			}
		}
		if err := sess.handleConfigurationPacket(p, keepAlive); err != nil {
			return protocol.Packet{}, err
		}
	}
}

func (sess *Session) handleConfigurationPacket(p protocol.Packet, keepAlive *configurationKeepAlive) error {
	switch p.ID {
	case sess.ids().ConfigKeepAliveSB:
		return keepAlive.acceptEcho(sess, p.Data)
	case sess.ids().ConfigCookieResponse:
		if reentry := sess.reconfiguration.Load(); reentry != nil {
			reentry.acceptCookieResponse(p.Data)
		}
	case sess.ids().ConfigClientInfo:
		if info, ok := parseClientInfo(p.Data); ok {
			sess.infoMu.Lock()
			sess.info = info
			sess.infoMu.Unlock()
		}
	}
	return nil
}

func (sess *Session) sendConfigurationDisconnect(reason component) {
	sess.closing.Store(true)
	_ = sess.write(sess.ids().ConfigDisconnect, reason.content())
	sess.flush(2 * time.Second)
}
