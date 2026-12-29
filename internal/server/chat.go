package server

import (
	"bytes"
	"errors"
	"strings"
	"time"

	"mc-go/internal/event"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
)

// textComponentContent encodes a text component for chat packets. The
// 776 protocol carries components as NBT; a plain string is a
// TAG_String root, the compact form for text without styling.
func textComponentContent(text string) []byte {
	var buf bytes.Buffer
	if err := nbt.WriteUnnamed(&buf, text); err != nil {
		// Outside System Chat, use an empty tag if a literal cannot fit.
		buf.Reset()
		buf.WriteByte(nbt.TagString)
		buf.Write([]byte{0, 0})
	}
	return buf.Bytes()
}

// ChatMessage is published on TopicChat for plugins.
type ChatMessage = event.ChatMessage

type chatVisibility uint8

const (
	chatVisibilityFull chatVisibility = iota
	chatVisibilitySystem
	chatVisibilityHidden
)

func (sess *Session) acceptsChatMessages() bool {
	return sess.clientInfoSnapshot().ChatVisibility == chatVisibilityFull
}

func (sess *Session) writeSystemChat(body []byte) {
	if sess.clientInfoSnapshot().ChatVisibility != chatVisibilityHidden {
		_ = sess.write(sess.ids().PlaySystemChatCB, body)
	}
}

const chatValidationFailed = "multiplayer.disconnect.chat_validation_failed"

const chatMissingProfileKey = "chat.disabled.missingProfileKey"
const chatInvalidCommandSignature = "chat.disabled.invalid_command_signature"

const (
	chatFull   int32 = 0
	chatHidden int32 = 2
)

func illegalChatText(text string) bool {
	return strings.ContainsFunc(text, func(char rune) bool { return char < ' ' || char == 0x7f || char == '§' })
}

func (s *Server) handleChatMessage(sess *Session, p protocol.Packet) {
	r := protocol.NewPacketReader(p.Data)
	var text string
	var err error
	var signed *signedPlayerMessage
	if sess.ver.Protocol == ProtocolVersion {
		const packetType = "ServerboundChatPacket"
		text, err = readJavaString(r, 256)
		if err != nil {
			s.disconnectPlayDecodeError(sess, p.ID, packetType, 0)
			return
		}
		msg, ack, err := readChatMessageBody(r)
		if err != nil {
			s.disconnectPlayDecodeError(sess, p.ID, packetType, 0)
			return
		}
		if extra := r.Remaining(); extra != 0 {
			s.disconnectPlayDecodeError(sess, p.ID, packetType, extra)
			return
		}
		seen, ok := sess.chatDelivery.acknowledge(ack)
		if !ok {
			s.disconnectWithComponent(sess, translatable(chatValidationFailed))
			return
		}
		if illegalChatText(text) {
			s.disconnectWithComponent(sess, translatable("multiplayer.disconnect.illegal_characters"))
			return
		}
		if sess.chatSession != nil {
			msg.lastSeen = seen
			if reason := sess.signedChat.verify(sess.getUUID(), sess.chatSession, text, &msg); reason != "" {
				s.sendSystemChatComponent(sess, component{translate: reason, color: "red"})
				return
			}
			signed = &msg
		} else if s.secureProfilesRequired(sess.ver.Protocol) {
			s.sendSystemChatComponent(sess, component{translate: chatMissingProfileKey, color: "red"})
			return
		}
	} else {
		text, err = r.String()
		if err != nil {
			return
		}
		if len(text) > 256 {
			text = text[:256]
		}
	}
	if sess.clientInfoSnapshot().ChatVisibility == chatVisibilityHidden {
		// The server returns this notice even when the sender hides system chat.
		notice := translatable("chat.disabled.options")
		notice.color = "red"
		_ = sess.write(sess.ids().PlaySystemChatCB, systemChatBody(notice))
		return
	}
	s.handleChatText(sess, text, false, signed)
}

type chatAcknowledgement struct {
	offset   int32
	bits     [3]byte
	checksum byte
}

func readChatMessageBody(r *protocol.PacketReader) (signedPlayerMessage, chatAcknowledgement, error) {
	var msg signedPlayerMessage
	var err error
	if msg.stamp, err = r.Long(); err != nil {
		return msg, chatAcknowledgement{}, err
	}
	if msg.salt, err = r.Long(); err != nil {
		return msg, chatAcknowledgement{}, err
	}
	hasSignature, err := r.Byte()
	if err != nil {
		return msg, chatAcknowledgement{}, err
	}
	if hasSignature != 0 {
		raw, err := r.Read(len(chatSignature{}))
		if err != nil {
			return msg, chatAcknowledgement{}, err
		}
		sig := chatSignature(raw)
		msg.signature = &sig
	}
	ack, err := readChatAcknowledgement(r)
	return msg, ack, err
}

func readChatAcknowledgement(r *protocol.PacketReader) (chatAcknowledgement, error) {
	offset, err := r.VarInt()
	if err != nil {
		return chatAcknowledgement{}, err
	}
	body, err := r.Read(4)
	if err != nil {
		return chatAcknowledgement{}, err
	}
	return chatAcknowledgement{
		offset:   offset,
		bits:     [3]byte(body[:3]),
		checksum: body[3],
	}, nil
}

type commandArgumentSignature struct {
	name      string
	signature chatSignature
}

type signedChatCommand struct {
	text      string
	stamp     int64
	salt      int64
	arguments []commandArgumentSignature
}

func readSignedChatCommand(r *protocol.PacketReader) (signedChatCommand, chatAcknowledgement, error) {
	var command signedChatCommand
	var err error
	command.text, err = readJavaString(r, protocol.MaxStringLen)
	if err != nil {
		return command, chatAcknowledgement{}, err
	}
	if command.stamp, err = r.Long(); err != nil {
		return command, chatAcknowledgement{}, err
	}
	if command.salt, err = r.Long(); err != nil {
		return command, chatAcknowledgement{}, err
	}
	count, err := r.VarInt()
	if err != nil {
		return command, chatAcknowledgement{}, err
	}
	if count < 0 || count > 8 {
		return command, chatAcknowledgement{}, errors.New("invalid command argument signature count")
	}
	for range count {
		name, err := readJavaString(r, 16)
		if err != nil {
			return command, chatAcknowledgement{}, err
		}
		raw, err := r.Read(len(chatSignature{}))
		if err != nil {
			return command, chatAcknowledgement{}, err
		}
		command.arguments = append(command.arguments, commandArgumentSignature{name: name, signature: chatSignature(raw)})
	}
	ack, err := readChatAcknowledgement(r)
	if err == nil && r.Remaining() != 0 {
		return command, chatAcknowledgement{}, errors.New("trailing chat acknowledgement data")
	}
	return command, ack, err
}

// signableCommandArgument returns the original argument bytes, including
// spaces Brigadier retains after consuming the argument separator.
func signableCommandArgument(input string, level int) (root, argument, target, text string) {
	root, text, _ = strings.Cut(input, " ")
	switch root {
	case "me":
		argument = "action"
	case "say", "teammsg", "tm":
		argument = "message"
	case "msg", "tell", "w":
		argument = "message"
		if fields := splitCommandArgs(text); len(fields) != 0 {
			target = fields[0]
		}
		var parsed bool
		text, parsed = strings.CutPrefix(text, target+" ")
		if target == "" || !parsed {
			text = ""
		}
	default:
		return root, "", "", ""
	}
	if level < commandLevel(root) || (strings.HasPrefix(target, "@") && level < 2) {
		// A gated command or selector fails to parse before its message argument.
		text = ""
	}
	return root, argument, target, text
}

func (s *Server) handleSignedChatCommandArgument(sess *Session, command signedChatCommand, seen []*chatSignature) bool {
	name := sess.getName()
	level := s.permissionLevel(name)
	root, argument, target, text := signableCommandArgument(command.text, level)
	secureRequired := s.secureProfilesRequired(sess.ver.Protocol)
	if len(command.arguments) == 0 {
		if text == "" {
			return false
		}
		if sess.chatSession != nil || secureRequired {
			s.sendSystemChatComponent(sess, component{translate: chatMissingProfileKey, color: "red"})
			return true
		}
	}
	var msg signedPlayerMessage
	for i := range command.arguments {
		arg := &command.arguments[i]
		if arg.name != argument || text == "" {
			s.rejectSignedCommandArguments(sess)
			return true
		}
		if sess.chatSession != nil {
			msg = signedPlayerMessage{stamp: command.stamp, salt: command.salt, signature: &arg.signature, lastSeen: seen}
			if reason := sess.signedChat.verify(sess.getUUID(), sess.chatSession, text, &msg); reason != "" {
				s.sendSystemChatComponent(sess, component{translate: reason, color: "red"})
				return true
			}
		} else if secureRequired {
			s.sendSystemChatComponent(sess, component{translate: chatMissingProfileKey, color: "red"})
			return true
		}
	}
	if root == "teammsg" || root == "tm" {
		s.sendCommandReply(sess, command.text, s.runTeamMessage(name, text, &msg))
		return true
	}
	content := literal(text)
	if level >= 2 {
		content = s.messageText(name, text)
	}
	switch root {
	case "me":
		s.broadcastDecoratedPlayerChat(sess, text, &msg, "emote_command", &content)
		return true
	case "say":
		s.broadcastDecoratedPlayerChat(sess, text, &msg, "say_command", &content)
		return true
	}

	targets, failure := s.privateMessageTargets(name, target)
	if failure != nil {
		s.sendCommandReply(sess, command.text, *failure)
		return true
	}
	s.relayPrivateChat(sess, targets, text, &msg, &content)
	return true
}

func (s *Server) rejectSignedCommandArguments(sess *Session) {
	sess.signedChat.broken = true
	s.sendSystemChatComponent(sess, component{translate: chatInvalidCommandSignature, color: "red"})
}

func (s *Server) relayPrivateChat(sess *Session, targets []*Session, text string, msg *signedPlayerMessage, content *component) {
	incoming, outgoing := privateChatTypes()
	delivery := s.newPlayerChatDelivery(sess, text, msg, content)
	for _, recipient := range targets {
		targetName := s.teamFormattedName(recipient)
		s.sendPlayerChat(sess, &delivery, outgoing, &targetName)
		s.sendPlayerChat(recipient, &delivery, incoming, nil)
	}
}

func (s *Server) handleChatText(sess *Session, text string, command bool, signed *signedPlayerMessage) {
	legacyChat := sess.ver.Protocol != ProtocolVersion
	if text == "" && (command || legacyChat) {
		return
	}
	name := sess.getName()
	if s.bus != nil {
		s.bus.Publish(event.TopicChat, ChatMessage{Name: name, Text: text, Command: command})
	}
	if !command && (!legacyChat || !strings.HasPrefix(text, "/")) {
		sess.lastPlayerAction = time.Now()
		s.broadcastPlayerChat(sess, text, signed)
		return
	}
	// Preserve the input for vanilla's parse-error context and cursor.
	input := text
	if !command {
		input = text[1:]
	}
	fields := splitCommandArgs(input)
	if len(fields) == 0 {
		return
	}
	displayName := s.teamFormattedName(sess)
	r, ok := s.runChatCommand(sess, name, displayName, input, fields)
	if !ok {
		r = reply{comp: unknownCommand(), styled: true, fail: &failMark{}}
	}
	if command && r.outcome == commandSucceeded {
		sess.lastPlayerAction = time.Now()
	}
	s.sendCommandReplyNamed(sess, displayName, input, r)
}

// broadcastPlayerChat relays chat with recipient-specific signature references.
func (s *Server) broadcastPlayerChat(sender *Session, text string, signed *signedPlayerMessage) {
	s.broadcastDecoratedPlayerChat(sender, text, signed, "chat", nil)
}

func (s *Server) broadcastDecoratedPlayerChat(sender *Session, text string, signed *signedPlayerMessage, msgType string, commandContent *component) {
	chatType := registryEntryID("minecraft:chat_type", "minecraft:"+msgType)
	if chatType < 0 {
		s.broadcastSystemChat("<" + sender.getName() + "> " + text)
		return
	}
	delivery := s.newPlayerChatDelivery(sender, text, signed, commandContent)
	s.sessions.Range(func(_, v any) bool {
		s.sendPlayerChat(v.(*Session), &delivery, chatType, nil)
		return true
	})
}

type playerChatDelivery struct {
	sender          *Session
	text            string
	signed          *signedPlayerMessage
	displayName     component
	senderName      []byte
	commandContent  *component
	unsignedContent []byte
	unsignedStamp   int64
	legacyIndex     int32
}

func (s *Server) newPlayerChatDelivery(sender *Session, text string, signed *signedPlayerMessage, commandContent *component) playerChatDelivery {
	displayName := s.teamFormattedName(sender)
	delivery := playerChatDelivery{
		sender: sender, text: text, signed: signed, displayName: displayName,
		senderName: displayName.content(), commandContent: commandContent,
		unsignedStamp: time.Now().UnixMilli(),
	}
	if commandContent == nil {
		delivery.legacyIndex = sender.chatIndex.Add(1) - 1
	} else if commandContent.text != text || len(commandContent.extra) != 0 {
		delivery.unsignedContent = commandContent.content()
	}
	return delivery
}

func (s *Server) sendPlayerChat(sess *Session, delivery *playerChatDelivery, chatType int32, target *component) {
	legacyChat := sess.ver.Protocol != ProtocolVersion
	if chatType < 0 || sess.state.Load() != StatePlay || (!legacyChat && sess.chatMode() != chatFull) {
		return
	}
	if legacyChat && delivery.commandContent != nil {
		sendDisguisedChat(sess, chatType, delivery.displayName, *delivery.commandContent, target)
		return
	}
	profile, err := sess.javaProfile()
	var wireChatType int32
	if err == nil {
		wireChatType, err = profile.projectRegistryID("minecraft:chat_type", chatType)
	}
	if err != nil {
		sess.closeQueue()
		return
	}
	global := sess.chatGlobal.Add(1) - 1
	var b protocol.Buffer
	b.VarInt(global)
	b.UUID(delivery.sender.getUUID())
	signed := delivery.signed
	useSignature := signed != nil && signed.signature != nil && !legacyChat
	if legacyChat {
		b.VarInt(delivery.legacyIndex)
	} else if useSignature {
		b.VarInt(signed.index)
	} else {
		b.VarInt(0) // unsigned messages have no advancing signature link
	}
	b.Bool(useSignature)
	if useSignature {
		b.Raw(signed.signature[:])
	}
	b.String(delivery.text)
	if useSignature {
		b.Long(signed.stamp)
		b.Long(signed.salt)
		sess.chatDelivery.writeLastSeen(&b, signed.lastSeen)
	} else {
		b.Long(delivery.unsignedStamp)
		b.Long(0)
		b.VarInt(0)
	}
	b.Bool(legacyChat || delivery.unsignedContent != nil)
	if legacyChat {
		b.Raw(textComponentContent(delivery.text))
	} else if delivery.unsignedContent != nil {
		b.Raw(delivery.unsignedContent)
	}
	b.VarInt(0) // filter type: pass through
	b.VarInt(wireChatType + 1)
	if legacyChat {
		b.Raw(textComponentContent(delivery.sender.getName()))
	} else {
		b.Raw(delivery.senderName)
	}
	b.Bool(target != nil)
	if target != nil {
		b.Raw(target.content())
	}
	if err := sess.write(sess.ids().PlayPlayerChat, b.Bytes()); err == nil && useSignature {
		if !sess.chatDelivery.record(signed) {
			s.disconnectWithComponent(sess, translatable("multiplayer.disconnect.too_many_pending_chats"))
		}
	}
}

// splitCommandArgs tokenizes a command line the way brigadier's
// argument readers consume it: whitespace separates arguments, but
// text inside quotes and inside balanced {} / [] stays whole — an
// item token like dirt[custom_name='Cool Dirt'] is one argument.
func splitCommandArgs(text string) []string {
	var fields []string
	for start, end := nextCommandArg(text, 0); start < end; start, end = nextCommandArg(text, end) {
		fields = append(fields, text[start:end])
	}
	return fields
}

// nextCommandArg shares argument boundaries with the parse-error cursor.
func nextCommandArg(text string, start int) (int, int) {
	for start < len(text) && (text[start] == ' ' || text[start] == '\t') {
		start++
	}
	var quote byte
	depth := 0
	for i := start; i < len(text); i++ {
		c := text[i]
		if quote != 0 {
			if c == '\\' && i+1 < len(text) {
				i++
			} else if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
		case '{', '[':
			depth++
		case '}', ']':
			if depth > 0 {
				depth--
			}
		case ' ', '\t':
			if depth == 0 {
				return start, i
			}
		}
	}
	return start, len(text)
}

// playerChatName is the decorated display name vanilla's
// Entity.getDisplayName produces for a player — the literal name plus
// a /tell suggestion click event, shift-click insertion, and a
// show_entity hover. The chat commands (/say, /me, /msg) bind it as
// their sender name.
func playerChatName(sess *Session) component {
	name := sess.getName()
	u := sess.getUUID()
	return component{
		text:      name,
		click:     "/tell " + name + " ",
		insertion: name,
		hover: map[string]any{
			"action": "show_entity",
			"id":     "minecraft:player",
			"name":   name,
			"uuid": []int32{
				int32(u[0])<<24 | int32(u[1])<<16 | int32(u[2])<<8 | int32(u[3]),
				int32(u[4])<<24 | int32(u[5])<<16 | int32(u[6])<<8 | int32(u[7]),
				int32(u[8])<<24 | int32(u[9])<<16 | int32(u[10])<<8 | int32(u[11]),
				int32(u[12])<<24 | int32(u[13])<<16 | int32(u[14])<<8 | int32(u[15]),
			},
		},
	}
}

// sendDisguisedChat emits one Disguised Chat packet to a session —
// vanilla's wire path for the unsigned system-sender messages /say,
// /me and /msg produce. The content travels as a component and the
// chat_type binding (registry ref + sender name + optional target
// name) decorates it on the client.
func sendDisguisedChat(sess *Session, chatType int32, name component, content component, target *component) {
	if !sess.acceptsChatMessages() {
		return
	}
	profile, err := sess.javaProfile()
	var wireChatType int32
	if err == nil {
		wireChatType, err = profile.projectRegistryID("minecraft:chat_type", chatType)
	}
	if err != nil {
		sess.closeQueue()
		return
	}
	var b protocol.Buffer
	b.Raw(content.content())
	b.VarInt(wireChatType + 1) // holder ref: profile registry id + 1
	b.Raw(name.content())
	if target != nil {
		b.Bool(true)
		b.Raw(target.content())
	} else {
		b.Bool(false)
	}
	_ = sess.write(sess.ids().PlayDisguisedChat, b.Bytes())
}

func sendDisguisedChatBytes(sess *Session, chatType int32, nameBytes, contentBytes, targetBytes []byte) {
	wireChatType := chatType
	var err error
	if profile, ok := sess.server.javaProfileFor(sess.ver.Protocol); ok && profile.version.Protocol != ProtocolVersion {
		wireChatType, err = profile.projectRegistryID("minecraft:chat_type", chatType)
	}
	if err != nil {
		sess.closeQueue()
		return
	}
	var b protocol.Buffer
	b.Raw(contentBytes)
	b.VarInt(wireChatType + 1) // holder ref: profile registry id + 1
	b.Raw(nameBytes)
	if targetBytes != nil {
		b.Bool(true)
		b.Raw(targetBytes)
	} else {
		b.Bool(false)
	}
	_ = sess.write(sess.ids().PlayDisguisedChat, b.Bytes())
}

// broadcastDisguisedChat delivers a decorated message to every
// play-state session — the /say and /me shape.
func (s *Server) broadcastDisguisedChat(msgType string, name component, content component) {
	chatType := registryEntryID("minecraft:chat_type", "minecraft:"+msgType)
	if chatType < 0 {
		s.broadcastSystemChat(name.text + " " + content.text)
		return
	}
	var nameBytes, contentBytes []byte
	s.sessions.Range(func(_, v any) bool {
		sess := v.(*Session)
		if sess.state.Load() != StatePlay || !sess.acceptsChatMessages() {
			return true
		}
		if contentBytes == nil {
			nameBytes = name.content()
			contentBytes = content.content()
		}
		sendDisguisedChatBytes(sess, chatType, nameBytes, contentBytes, nil)
		return true
	})
}

// sendSystemChatComponent delivers a component to one session, which
// is how the built-in commands answer: vanilla words their replies as
// translatable components.
func (s *Server) sendSystemChatComponent(sess *Session, c component) {
	sess.writeSystemChat(systemChatBody(c))
}

// systemChatBody encodes one non-overlay System Chat packet body for a
// component, shared by the single-session reply and the admin
// broadcast.
func systemChatBody(c component) []byte {
	var b bytes.Buffer
	if err := c.writeContent(&b); err != nil {
		// A legal 32767-unit command may exceed the 65535-byte NBT
		// limit. The server reports the failed delivery with a short
		// colored preview of the rendered message.
		units := nbt.UTF16Units(c.plain())
		preview := component{text: nbt.StringFromUTF16(units[:min(256, len(units))]), color: "yellow"}
		warning := translatable("multiplayer.message_not_delivered", preview)
		warning.color = "red"
		b.Reset()
		b.Write(warning.content())
	}
	b.WriteByte(0) // overlay
	return b.Bytes()
}

// sendActionBar delivers a component on the action bar: a System Chat
// packet with overlay set. Vanilla 26.2 answers an in-reach use that
// arrives before the client confirmed its teleports with the
// build.tooHigh action bar (see sendBuildTooHigh).
func (s *Server) sendActionBar(sess *Session, c component) {
	var b protocol.Buffer
	b.Raw(c.content())
	b.Bool(true) // overlay: action bar
	_ = sess.write(sess.ids().PlaySystemChatCB, b.Bytes())
}

// sendReply delivers whatever a command produced to its caller.
func (s *Server) sendReply(sess *Session, r reply) {
	s.sendReplyNamed(sess, s.teamFormattedName(sess), r)
}

// sendReplyNamed uses the command source's display name captured before its
// execution, even if the command changed the caller's team or formatting.
func (s *Server) sendReplyNamed(sess *Session, name component, r reply) {
	if r.styled {
		if sess != r.omitFeedbackFor {
			s.sendSystemChatComponent(sess, r.comp)
			for _, c := range r.extra {
				s.sendSystemChatComponent(sess, c)
			}
		}
		if r.opsEcho {
			if r.opsEchoName != nil {
				s.sendOpsEchoNamed(sess, *r.opsEchoName, r.comp, r.omitFeedbackFor)
			} else {
				s.sendOpsEchoNamed(sess, name, r.comp, r.omitFeedbackFor)
			}
		}
		for i, c := range r.extra {
			if i < len(r.extraEcho) && r.extraEcho[i] {
				s.sendOpsEchoNamed(sess, name, c, r.omitFeedbackFor)
			}
		}
		return
	}
	if r.text != "" {
		s.sendSystemChat(sess, r.text)
	}
}

// sendSystemChat delivers a plain-text server message to one session.
func (s *Server) sendSystemChat(sess *Session, text string) {
	var b protocol.Buffer
	b.Raw(textComponentContent(text))
	b.Bool(false) // overlay
	sess.writeSystemChat(b.Bytes())
}

// sendOpsEcho mirrors CommandSourceStack.broadcastToAdmins: a command
// success flagged broadcastToOps reaches every other op as the gray
// italic admin line — chat.type.admin, [<name>: <message>] — while
// send_command_feedback is on. from is the session whose command
// produced the reply; nil is the server's own source, which is what
// the sprint report broadcasts through.
func (s *Server) sendOpsEcho(from *Session, c component, excluded ...*Session) {
	name := component{text: "Server"}
	if from != nil {
		name = s.teamFormattedName(from)
	}
	s.sendOpsEchoNamed(from, name, c, excluded...)
}

// sendOpsEchoNamed is sendOpsEcho with the source name chosen by the
// caller. RCON reports as "Rcon" and the server's own source as "Server".
func (s *Server) sendOpsEchoNamed(from *Session, name, c component, excluded ...*Session) {
	if !s.gameRuleBool("minecraft:send_command_feedback") {
		return
	}
	echo := component{
		translate: "chat.type.admin",
		with:      []any{name, c},
		color:     "gray",
		italic:    true,
	}
	s.sessions.Range(func(_, v any) bool {
		sess := v.(*Session)
		for _, skip := range excluded {
			if sess == skip {
				return true
			}
		}
		if sess.state.Load() != StatePlay || sess == from || !s.isOp(sess.getName()) {
			return true
		}
		s.sendSystemChatComponent(sess, echo)
		return true
	})
}

// isOp reports whether the name holds an ops.json entry — the list
// broadcastToAdmins sends to, regardless of OpsRequired. When the
// server has no ops list at all, command permission isn't gated
// (everyone runs at level 4), so the ops broadcast reaches everyone —
// matching the level every unopped player effectively holds here.
func (s *Server) isOp(name string) bool {
	s.rulesMu.RLock()
	defer s.rulesMu.RUnlock()
	if len(s.ops) == 0 {
		return true
	}
	_, ok := s.ops[name]
	return ok
}

// broadcastSystemChatComponent delivers a component to every play-stage
// session — vanilla's death-message and advancement-announce fan-outs.
func (s *Server) broadcastSystemChatComponent(c component) {
	s.broadcastSystemChatComponentExcept(nil, c)
}

// broadcastSystemChat delivers a plain-text message to every play-stage session.
func (s *Server) broadcastSystemChat(text string) {
	s.broadcastSystemChatExcept(nil, text)
}

// broadcastSystemChatComponentExcept delivers a component to every
// play-stage session except one.
func (s *Server) broadcastSystemChatComponentExcept(except *Session, c component) {
	var body []byte
	s.sessions.Range(func(_, v any) bool {
		sess := v.(*Session)
		if sess == except || sess.state.Load() != StatePlay {
			return true
		}
		if body == nil {
			body = systemChatBody(c)
		}
		sess.writeSystemChat(body)
		return true
	})
}

// broadcastSystemChatExcept delivers to every play-stage session except one.
// Join messages use this: vanilla notifies existing players, not the joiner.
func (s *Server) broadcastSystemChatExcept(except *Session, text string) {
	var b protocol.Buffer
	b.Raw(textComponentContent(text))
	b.Bool(false)
	body := b.Bytes()
	s.sessions.Range(func(_, v any) bool {
		sess := v.(*Session)
		if sess == except || sess.state.Load() != StatePlay {
			return true
		}
		sess.writeSystemChat(body)
		return true
	})
}
