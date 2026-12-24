package server

import (
	"encoding/json"
	"net"
	"net/netip"
	"sort"
	"strings"
	"time"

	"mc-go/api/player"
	"mc-go/internal/protocol"
)

// registerAdminCommands wires /op /deop /kick /ban /pardon /ban-ip
// /pardon-ip — the operator set that manages access rather than the
// world.
func (s *Server) registerAdminCommands() {
	s.registerComponentCommand("op", func(player string, args []string) reply {
		return s.runOp(player, args)
	})
	s.registerComponentCommand("deop", func(player string, args []string) reply {
		return s.runDeop(player, args)
	})
	s.registerComponentCommand("kick", func(player string, args []string) reply {
		return s.runKickCmd(player, args)
	})
	s.registerComponentCommand("ban", func(player string, args []string) reply {
		return s.runBan(player, args)
	})
	s.registerComponentCommand("pardon", func(player string, args []string) reply {
		return s.runPardon(player, args)
	})
	s.registerComponentCommand("ban-ip", func(player string, args []string) reply {
		return s.runBanIP(player, args)
	})
	s.registerComponentCommand("pardon-ip", func(player string, args []string) reply {
		return s.runPardonIP(player, args)
	})
}

// opName shows the name the way vanilla's reply does: the resolved
// profile name for online players, the typed name otherwise.
func (s *Server) opName(arg string) string {
	if sess := s.findSessionByName(arg); sess != nil {
		return sess.getName()
	}
	return arg
}

func (s *Server) runOp(player string, args []string) reply {
	if len(args) == 0 {
		return errTokenEnd("command.unknown.command", 0)
	}
	if len(args) > 1 {
		return errToken("command.unknown.argument", 2)
	}
	name := s.opName(args[0])
	level := s.operatorPermissionLevel
	s.rulesMu.Lock()
	_, already := s.ops[name]
	if !already {
		s.ops[name] = level
		s.opListAdd(name, level)
	}
	s.rulesMu.Unlock()
	if already {
		return componentReply(commandError("commands.op.failed"))
	}
	if sess := s.findSessionByName(name); sess != nil {
		_ = s.sendEntityEvent(sess, sess.entityID.Load(), opStatus(level))
		_ = s.sendCommands(sess)
	}
	return opsEchoReply(translatable("commands.op.success", name))
}

func (s *Server) runDeop(player string, args []string) reply {
	if len(args) == 0 {
		return errTokenEnd("command.unknown.command", 0)
	}
	if len(args) > 1 {
		return errToken("command.unknown.argument", 2)
	}
	name := s.opName(args[0])
	s.rulesMu.Lock()
	_, was := s.ops[name]
	if was {
		delete(s.ops, name)
		s.opListDel(name)
	}
	s.rulesMu.Unlock()
	if !was {
		return componentReply(commandError("commands.deop.failed"))
	}
	if sess := s.findSessionByName(name); sess != nil {
		_ = s.sendEntityEvent(sess, sess.entityID.Load(), opStatus(0))
		_ = s.sendCommands(sess)
	}
	return opsEchoReply(translatable("commands.deop.success", name))
}

// opStatus is the entity-event status byte vanilla sends a player when
// their permission level changes: 24 + level.
func opStatus(level int) byte { return byte(24 + level) }

// kickReason builds the disconnect component vanilla drops a kicked
// player with: the translated default for a bare /kick, the typed text
// for one with a reason.
func kickReason(args []string) component {
	if len(args) < 2 {
		return translatable("multiplayer.disconnect.kicked")
	}
	return literal(strings.Join(args[1:], " "))
}

func (s *Server) runKickCmd(player string, args []string) reply {
	if len(args) == 0 {
		return errTokenEnd("command.unknown.command", 0)
	}
	target := s.findSessionByName(args[0])
	if target == nil || target.state.Load() != StatePlay {
		return componentReply(commandError("argument.entity.notfound.player"))
	}
	reason := kickReason(args)
	// Finish the departure before publishing the command result. The
	// transport flushes its final packet independently of retirement.
	s.disconnectPlayOwned(target, reason, "Disconnected")
	// The reply echoes the reason as an empty-key compound when typed.
	reasonArg := any(reason)
	if len(args) > 1 {
		reasonArg = nestedCompound{key: "", value: strings.Join(args[1:], " ")}
	}
	r := opsEchoReply(translatable("commands.kick.success",
		playerChatComponent(target), reasonArg))
	// Native does not deliver success after the target's disconnect. Keep
	// other operators' echo and the command result, including self-kicks.
	r.omitFeedbackFor = target
	// This command currently admits one named target. Native execute-store
	// observes its successful kick as numeric one as well as success.
	r.result, r.hasResult = 1, true
	return r
}

const (
	profileBanTranslation        = "multiplayer.disconnect.banned.reason"
	ipBanTranslation             = "multiplayer.disconnect.banned_ip.reason"
	defaultProfileBanTranslation = "multiplayer.disconnect.banned.reason.default"
)

type profileBanReason struct {
	text       string
	useDefault bool // a missing reason uses the translated default
}

func (s *Server) adminBanSource(actor string, issuer *Session) string {
	if source := s.commandFrame(actor); source != nil {
		if executor := source.executor; executor != nil {
			if executor.sess != nil {
				return executor.sess.getName()
			}
			return executor.nameComp().plain()
		}
		if actor != rconCommandActor {
			return source.display.plain()
		}
	}
	if issuer == nil && actor == rconCommandActor {
		return rconSourceName
	}
	return actor
}

func (s *Server) runBan(player string, args []string) reply {
	if len(args) == 0 {
		return errTokenEnd("command.unknown.command", 0)
	}
	issuer := s.findSessionByName(player)
	profile, resolved := s.resolveOfflineAdminProfile(issuer, args[0])
	var target *Session
	if resolved {
		for _, sess := range s.statusPlayers {
			if DashUUID(sess.getUUID()) == profile.UUID {
				target = sess
				break
			}
		}
	} else {
		target = s.findSessionByName(args[0])
		name := args[0]
		if target != nil {
			name = target.getName()
		}
		profile = offlineAdminProfile(name)
	}
	var reasonArg any = translatable(defaultProfileBanTranslation)
	var persistedReason *string
	if len(args) > 1 {
		text := strings.Join(args[1:], " ")
		persistedReason = &text
		reasonArg = text
	}
	source := s.adminBanSource(player, issuer)
	s.banMu.Lock()
	_, dup := s.bannedNames[profile.Name]
	if resolved {
		_, dup = s.bannedUUIDs[profile.UUID]
	}
	if !dup {
		s.banListAdd(profile, persistedReason, source)
	}
	s.banMu.Unlock()
	if dup {
		return componentReply(commandError("commands.ban.failed"))
	}
	out := opsEchoReply(translatable("commands.ban.success", profile.Name, reasonArg))
	if issuer != nil {
		// A player banning their own profile receives feedback before the
		// disconnect packet seals their outbound queue.
		s.sendReply(issuer, out)
		out = reply{}
	}
	if target != nil && target.state.Load() == StatePlay {
		s.disconnectPlayOwned(target, translatable("multiplayer.disconnect.banned"), "Disconnected")
	}
	return out
}

func (s *Server) runPardon(player string, args []string) reply {
	if len(args) == 0 {
		return errTokenEnd("command.unknown.command", 0)
	}
	profile, resolved := s.resolveOfflineAdminProfile(s.findSessionByName(player), args[0])
	if !resolved {
		profile = adminProfile{Name: s.opName(args[0])}
	}
	s.banMu.Lock()
	removed := s.banListDel(profile)
	s.banMu.Unlock()
	if !removed {
		return componentReply(commandError("commands.pardon.failed"))
	}
	return opsEchoReply(translatable("commands.pardon.success", profile.Name))
}

func (s *Server) runBanIP(player string, args []string) reply {
	if len(args) == 0 {
		return errTokenEnd("command.unknown.command", 0)
	}
	ip := args[0]
	reason := translatable(defaultProfileBanTranslation)
	var reasonArg any = reason
	var persistedReason *string
	if len(args) > 1 {
		reasonText := strings.Join(args[1:], " ")
		persistedReason = &reasonText
		reasonArg = reasonText
	}
	// The target is either a literal address or a player to resolve to
	// one; a name nobody has resolves nothing.
	if !isIPArg(ip) {
		sess := s.findSessionByName(ip)
		if sess == nil {
			return componentReply(commandError("commands.banip.invalid"))
		}
		ip = sessionIP(sess)
	}
	issuer := s.findSessionByName(player)
	source := s.adminBanSource(player, issuer)
	s.banMu.Lock()
	_, dup := s.bannedIPs[ip]
	if !dup {
		s.ipBanListAdd(ip, persistedReason, source)
	}
	s.banMu.Unlock()
	if dup {
		return componentReply(commandError("commands.banip.failed"))
	}
	// Connected players on the address drop with the ip-ban component.
	// The kicked list orders by join like vanilla's player list.
	var kicked []*Session
	s.sessions.Range(func(_, v any) bool {
		sess := v.(*Session)
		if sess.state.Load() == StatePlay && sessionIP(sess) == ip {
			kicked = append(kicked, sess)
		}
		return true
	})
	sort.Slice(kicked, func(i, j int) bool { return kicked[i].id < kicked[j].id })
	success := translatable("commands.banip.success", ip, reasonArg)
	var info component
	if count := len(kicked); count > 0 {
		names := s.entityTargetComponent(kicked[0])
		if count > 1 {
			parts := make([]component, 1, 2*count-1)
			parts[0] = names
			for _, sess := range kicked[1:] {
				parts = append(parts, component{color: "gray", text: ", "}, s.entityTargetComponent(sess))
			}
			names = component{extra: parts}
		}
		info = translatable("commands.banip.info", int32(count), names)
	}
	out := opsEchoReply(success)
	if len(kicked) > 0 {
		out = opsEchoReplyWith(success, info)
	}
	// A player issuer who banned their own address is kicked by this
	// command — the replies have to land first, so they flush inline
	// rather than through the post-dispatch reply path.
	if issuer != nil {
		s.sendReply(issuer, out)
		out = reply{}
	}
	s.disconnectPlaySessionsOwned(kicked, translatable("multiplayer.disconnect.ip_banned"), "Disconnected")
	return out
}

func (s *Server) runPardonIP(player string, args []string) reply {
	if len(args) == 0 {
		return errTokenEnd("command.unknown.command", 0)
	}
	ip := args[0]
	if !isIPArg(ip) {
		// Java rejects literal IPv6 pardons. Go accepts both spellings
		// here so an enforced IPv6 player-name ban can be removed.
		key, ok := canonicalIPv6BanKey(ip)
		if !ok {
			return componentReply(commandError("commands.pardonip.invalid"))
		}
		ip = key
	}
	s.banMu.Lock()
	_, was := s.bannedIPs[ip]
	delete(s.bannedIPs, ip)
	s.ipBanListDel(ip)
	s.banMu.Unlock()
	if !was {
		return componentReply(commandError("commands.pardonip.failed"))
	}
	msg := translatable("commands.pardonip.success", ip)
	return opsEchoReply(msg)
}

// isIPArg recognizes a dotted-quad address the way vanilla's ban-ip
// literal does.
func isIPArg(tok string) bool {
	parts := strings.Split(tok, ".")
	if len(parts) != 4 {
		return false
	}
	for _, p := range parts {
		if p == "" || len(p) > 3 {
			return false
		}
		n := 0
		for _, c := range p {
			if c < '0' || c > '9' {
				return false
			}
			n = n*10 + int(c-'0')
		}
		if n > 255 {
			return false
		}
	}
	return true
}

// canonicalIPv6BanKey also accepts the bracketed keys saved by earlier
// mc-go versions. IPv4 and mapped IPv4 keep their separate grammar.
func canonicalIPv6BanKey(key string) (string, bool) {
	if strings.HasPrefix(key, "[") && strings.HasSuffix(key, "]") {
		key = key[1 : len(key)-1]
	}
	addr, err := netip.ParseAddr(key)
	if err != nil || !addr.Is6() || addr.Is4In6() {
		return "", false
	}
	return addr.String(), true
}

// sessionIP is the numeric host part of the client's remote address.
func sessionIP(sess *Session) string {
	remote := sess.conn.RemoteAddr()
	if tcp, ok := remote.(*net.TCPAddr); ok {
		return tcp.AddrPort().Addr().Unmap().String()
	}
	addr := remote.String()
	if i := strings.LastIndex(addr, ":"); i >= 0 {
		addr = addr[:i]
	}
	if key, ok := canonicalIPv6BanKey(addr); ok {
		return key
	}
	return addr
}

// disconnectWithComponent kicks a play session with a component
// reason, the shape vanilla's disconnect packet carries.
func (s *Server) disconnectWithComponent(sess *Session, c component) {
	sess.closing.Store(true)
	var b protocol.Buffer
	b.Raw(c.content())
	_ = sess.write(sess.ids().PlayDisconnect, b.Bytes())
	if sess.conn != nil {
		go func() {
			time.Sleep(200 * time.Millisecond)
			_ = sess.conn.Close()
		}()
	}
}

// profileBanLocked selects the admission identity while banMu is held.
func (s *Server) profileBanLocked(profile player.Profile, sess *Session) (profileBanReason, bool) {
	bans, key := s.bannedNames, profile.Name
	if sess != nil && s.usesOfflineUUIDAdmission(sess.ver.Protocol) {
		bans, key = s.bannedUUIDs, DashUUID(profile.UUID)
	}
	ban, banned := bans[key]
	if banned && s.pruneExpiredProfileBans() {
		ban, banned = bans[key]
	}
	return ban, banned
}

// ipBanLocked reads the persisted address reason while banMu is held.
func (s *Server) ipBanLocked(sess *Session) (*string, bool) {
	if len(s.bannedIPs) == 0 {
		return nil, false
	}
	ip := sessionIP(sess)
	reason, banned := s.bannedIPs[ip]
	if banned && s.pruneExpiredIPBans() {
		reason, banned = s.bannedIPs[ip]
	}
	return reason, banned
}

// configurationBanReasons reads the bans for the Play admission after Finish.
// The profile refusal precedes the whitelist, and the offline 776 address
// refusal follows it.
func (s *Server) configurationBanReasons(sess *Session) (beforeWhitelist, afterWhitelist component) {
	profile := sess.playerRecord.profile()
	s.banMu.Lock()
	defer s.banMu.Unlock()
	if ban, banned := s.profileBanLocked(profile, sess); banned {
		if ban.useDefault {
			return translatable(profileBanTranslation, translatable(defaultProfileBanTranslation)), component{}
		}
		return translatable(profileBanTranslation, ban.text), component{}
	}
	if !s.usesOfflineUUIDAdmission(sess.ver.Protocol) {
		return component{}, component{}
	}
	reason, banned := s.ipBanLocked(sess)
	if !banned {
		return component{}, component{}
	}
	if reason == nil {
		return component{}, translatable(ipBanTranslation, translatable(defaultProfileBanTranslation))
	}
	return component{}, translatable(ipBanTranslation, *reason)
}

// loginBanReasons reads both ban lists under the same lock and returns the
// applicable Login Disconnect reason before or after the whitelist check.
func (s *Server) loginBanReasons(sess *Session, deferIPBan bool) (beforeWhitelist, afterWhitelist string) {
	profile := sess.playerRecord.profile()
	s.banMu.Lock()
	defer s.banMu.Unlock()
	if reason, ok := s.profileBanLocked(profile, sess); ok {
		argument := `{"translate":"` + defaultProfileBanTranslation + `"}`
		if !reason.useDefault {
			argument = jsonString(reason.text)
		}
		return `{"translate":"` + profileBanTranslation + `","with":[` + argument + `]}`, ""
	}
	if reason, banned := s.ipBanLocked(sess); banned {
		const prefix = `{"translate":"` + ipBanTranslation + `","with":[`
		text := ""
		if reason != nil {
			text = *reason
		}
		argument := jsonString(text)
		if s.usesOfflineUUIDAdmission(sess.ver.Protocol) {
			if reason == nil {
				argument = `{"translate":"` + defaultProfileBanTranslation + `"}`
			}
		} else {
			argument = `{"text":` + argument + `}`
		}
		refusal := prefix + argument + `]}`
		if deferIPBan {
			return "", refusal
		}
		return refusal, ""
	}
	return "", ""
}

// jsonString renders one string as a JSON literal.
func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
