package server

import (
	"time"

	"mc-go/internal/protocol"
)

// playHandler handles one decoded serverbound play packet under simulation
// ownership. Handlers must not block on the socket (sess.write enqueues).
type playHandler func(*Server, *Session, protocol.Packet)

// playServerbound is the pinned 776 routing table. The admitted Java profile
// captures its own immutable dispatcher; candidates do not inherit it merely
// because packet numbers match. Every one of the 69 ids the 776 client sends appears
// here exactly once; TestServerboundPlayCoverage pins the key set
// against the vanilla server's own --reports packet table, so a packet
// can never be silently dropped by an added or removed case.
//
// ignoreServerbound includes both deliberate no-ops and placeholders for
// unimplemented privileged editor workflows. Coverage requires an explicit
// registration; it does not establish behavior parity for ignored packets.
//
// The connection reader admits Configuration Acknowledged after Start
// Configuration. The normal Play route handles unsolicited acknowledgments.
var playServerbound map[int32]playHandler

func init() {
	playServerbound = map[int32]playHandler{
		IDPlayTeleportConfirmSB: (*Server).routeTeleportConfirm,
		IDPlayAttackSB:          (*Server).handleAttack,

		IDPlayBlockEntityTagQuerySB: (*Server).handleBlockEntityTagQuery,
		IDPlayBundleItemSelectedSB:  (*Server).handleBundleItemSelected,
		IDPlayChangeDifficultySB:    (*Server).handleChangeDifficulty,
		IDPlayChangeGameModeSB:      (*Server).handleChangeGameMode,

		IDPlayChatAckSB:           (*Server).handleChatAck,
		IDPlayChatCommandSB:       (*Server).routeChatCommand,
		IDPlayChatCommandSignedSB: (*Server).routeChatCommandSigned,
		IDPlayChatMessageSB:       (*Server).handleChatMessage,
		IDPlayChatSessionUpdateSB: (*Server).handleChatSessionUpdate,

		IDPlayChunkBatchRecvSB:            (*Server).handleChunkBatchReceived,
		IDPlayClientStatusSB:              (*Server).handleClientStatus,
		IDPlayClientTickEndSB:             (*Server).handleClientTickEnd,
		IDPlayClientInfoSB:                (*Server).handleClientInfo,
		IDPlayCommandSuggestionSB:         (*Server).handleCommandSuggestion,
		IDPlayConfigurationAcknowledgedSB: (*Server).handleUnexpectedConfigurationAcknowledgment,

		IDPlayContainerButtonClickSB:      (*Server).handleContainerButtonClick,
		IDPlayClickContainerSB:            (*Server).routeClickContainer,
		IDPlayCloseContainerSB:            (*Server).handleCloseContainer,
		IDPlayContainerSlotStateChangedSB: (*Server).handleContainerSlotStateChanged,

		IDPlayCookieResponseSB:           (*Server).handleCookieResponse,
		IDPlayCustomPayloadSB:            (*Server).handleCustomPayload,
		IDPlayDebugSubscriptionRequestSB: (*Server).handleDebugSubscriptionRequest,
		IDPlayEditBookSB:                 (*Server).handleEditBook,
		IDPlayEntityTagQuerySB:           (*Server).handleEntityTagQuery,
		IDPlayInteractSB:                 (*Server).handleInteract,
		IDPlayJigsawGenerateSB:           (*Server).handleJigsawGenerate,

		IDPlayKeepAliveSB:      (*Server).routeKeepAlive,
		IDPlayLockDifficultySB: (*Server).handleLockDifficulty,

		IDPlayMovePosSB:     (*Server).handleMove,
		IDPlayMovePosRotSB:  (*Server).handleMove,
		IDPlayMoveRotSB:     (*Server).handleMove,
		IDPlayMoveStatusSB:  (*Server).handleMove,
		IDPlayMoveVehicleSB: (*Server).handleMoveVehicle,
		IDPlayPaddleBoatSB:  (*Server).handlePaddleBoat,

		IDPlayPickItemFromBlockSB:  (*Server).handlePickItemFromBlock,
		IDPlayPickItemFromEntitySB: (*Server).handlePickItemFromEntity,
		IDPlayPingRequestSB:        (*Server).handlePingRequest,
		IDPlayPlaceRecipeSB:        (*Server).handlePlaceRecipe,

		IDPlayPlayerAbilitiesSB: (*Server).handlePlayerAbilities,
		IDPlayPlayerActionSB:    (*Server).routePlayerAction,
		IDPlayPlayerCommandSB:   (*Server).handlePlayerCommand,
		IDPlayPlayerInputSB:     (*Server).handlePlayerInput,
		IDPlayPlayerLoadedSB:    (*Server).handlePlayerLoaded,
		IDPlayPongSB:            (*Server).handlePong,

		IDPlayRecipeBookChangeSettingsSB: (*Server).handleRecipeBookChangeSettings,
		IDPlayRecipeBookSeenRecipeSB:     (*Server).handleRecipeBookSeenRecipe,
		IDPlayRenameItemSB:               (*Server).handleRenameItem,
		IDPlayResourcePackSB:             (*Server).handleResourcePackResponse,
		IDPlaySeenAdvancementsSB:         (*Server).handleSeenAdvancements,
		IDPlaySelectTradeSB:              (*Server).handleSelectTrade,
		IDPlaySetBeaconSB:                (*Server).handleSetBeacon,

		IDPlayHeldChangeSB:         (*Server).handleHeld,
		IDPlaySetCommandBlockSB:    (*Server).handleSetCommandBlock,
		IDPlaySetCommandMinecartSB: (*Server).handleSetCommandMinecart,
		IDPlayCreativeSlotSB:       (*Server).handleCreativeSlot,
		IDPlaySetGameRuleSB:        (*Server).handleSetGameRule,
		IDPlaySetJigsawBlockSB:     (*Server).handleSetJigsawBlock,
		IDPlaySetStructureBlockSB:  (*Server).handleSetStructureBlock,
		IDPlaySetTestBlockSB:       (*Server).handleSetTestBlock,
		IDPlayUpdateSignSB:         (*Server).handleUpdateSign,

		IDPlaySpectatorActionSB:         (*Server).handleSpectatorAction,
		IDPlaySwingArmSB:                (*Server).handleSwing,
		IDPlayTeleportToEntitySB:        (*Server).handleTeleportToEntity,
		IDPlayTestInstanceBlockActionSB: (*Server).handleTestInstanceBlockAction,
		IDPlayUseItemOnSB:               (*Server).handleUseItem,
		IDPlayUseItemSB:                 (*Server).handleUseItemPacket,
		IDPlayCustomClickActionSB:       (*Server).handleCustomClickAction,
	}
}

// ignoreServerbound explicitly consumes packets whose behavior is not
// modeled here. Some are no-ops; test editor actions still
// include placeholder registrations for missing privileged behavior.
// The coverage test tracks this list so omissions remain visible.
func (s *Server) ignoreServerbound(sess *Session, p protocol.Packet) {}

// routeKeepAlive consumes the client's echo for the timeout watchdog
// and records its round trip.
func (s *Server) routeKeepAlive(sess *Session, p protocol.Packet) {
	s.handleKeepAliveReply(sess, p.Data, StatePlay)
}

func (s *Server) handleKeepAliveReply(sess *Session, data []byte, phase int32) bool {
	r := protocol.NewPacketReader(data)
	id, err := r.Long()
	if extra := r.Remaining(); err != nil || extra != 0 {
		if sess.ver.Protocol == ProtocolVersion && phase == StatePlay {
			s.disconnectPlayDecodeError(sess, IDPlayKeepAliveSB, "ServerboundKeepAlivePacket", extra)
		} else {
			s.disconnectKeepAlive(sess, phase, translatable("disconnect.genericReason", "Invalid Keep Alive reply"))
		}
		return false
	}
	probe := sess.keepAlive.Load()
	if probe == nil || probe.id != id || !probe.writing.Load() || !sess.keepAlive.CompareAndSwap(probe, nil) {
		s.disconnectKeepAlive(sess, phase, translatable("disconnect.timeout"))
		return false
	}
	sess.recordKeepAliveRoundTrip(time.Since(probe.queued))
	close(probe.answered)
	return true
}

func (s *Server) disconnectKeepAlive(sess *Session, phase int32, reason component) {
	if phase == StateConfiguration {
		sess.sendConfigurationDisconnect(reason)
		return
	}
	s.disconnectWithComponent(sess, reason)
}

// routeTeleportConfirm records the confirmation for the latest teleport.
func (s *Server) routeTeleportConfirm(sess *Session, p protocol.Packet) {
	id, ok := s.readPlayVarIntBody(sess, p, "ServerboundAcceptTeleportationPacket", 0)
	if !ok {
		return
	}
	if sess.ver.Protocol == ProtocolVersion {
		if id != sess.teleportNext.Load()-1 {
			return
		}
		if id == sess.teleportAck.Load() {
			s.disconnectWithComponent(sess, translatable("multiplayer.disconnect.invalid_player_movement"))
			return
		}
	}
	sess.teleportAck.Store(id)
	if sess.changingDimension && !teleportPending(sess) {
		sess.changingDimension = false
	}
}

// readPlayVarIntBody handles packets whose complete 776 body is a VarInt.
// A positive enumSize restricts its value to the defined enum ordinals.
func (s *Server) readPlayVarIntBody(sess *Session, p protocol.Packet, packetType string, enumSize int32) (int32, bool) {
	r := protocol.NewPacketReader(p.Data)
	value, err := r.VarInt()
	if err == nil && sess.ver.Protocol == ProtocolVersion && enumSize > 0 && (value < 0 || value >= enumSize) {
		s.disconnectPlayDecodeError(sess, p.ID, packetType, 0)
		return 0, false
	}
	return value, s.checkDecodedPlayBody(sess, p, packetType, err, r.Remaining())
}

func (s *Server) checkDecodedPlayBody(sess *Session, p protocol.Packet, packetType string, err error, remaining int) bool {
	if sess.ver.Protocol != ProtocolVersion {
		return err == nil
	}
	if err != nil {
		remaining = -1
	}
	if remaining != 0 {
		s.disconnectPlayDecodeError(sess, p.ID, packetType, remaining)
	}
	return remaining == 0
}

func (s *Server) checkFixedPlayBody(sess *Session, p protocol.Packet, packetType string, size int) bool {
	if extra := len(p.Data) - size; sess.ver.Protocol == ProtocolVersion && extra != 0 {
		s.disconnectPlayDecodeError(sess, p.ID, packetType, extra)
		return false
	}
	return true
}

func readPlayString(r *protocol.PacketReader, version int32) (string, error) {
	if version == ProtocolVersion {
		return readJavaString(r, protocol.MaxStringLen)
	}
	return r.String()
}

func readPlayBool(r *protocol.PacketReader, version int32) (bool, error) {
	if version != ProtocolVersion {
		return r.Bool()
	}
	b, err := r.Byte()
	return b != 0, err
}

func (s *Server) disconnectPlayDecodeError(sess *Session, id int32, packetType string, extra int) {
	packet, _ := officialName(PacketStatePlay, PacketDirServerbound, id)
	detail := javaPacketDecodeDetail(PacketStatePlay, packet, packetType, extra)
	s.disconnectWithComponent(sess, translatable("disconnect.genericReason", "Internal Exception: "+detail))
}

// routeChatCommand is the unsigned Chat Command (0x07).
func (s *Server) routeChatCommand(sess *Session, p protocol.Packet) {
	r := protocol.NewPacketReader(p.Data)
	if sess.ver.Protocol != ProtocolVersion {
		if text, err := r.String(); err == nil {
			s.handleChatText(sess, text, true, nil)
		}
		return
	}
	text, err := readJavaString(r, protocol.MaxStringLen)
	if err != nil || r.Remaining() != 0 {
		s.disconnectWithComponent(sess, translatable("disconnect.genericReason", "Invalid Chat Command"))
		return
	}
	if illegalChatText(text) {
		s.disconnectWithComponent(sess, translatable("multiplayer.disconnect.illegal_characters"))
		return
	}
	if s.secureProfilesRequired(sess.ver.Protocol) {
		_, _, _, message := signableCommandArgument(text, sess.opLevel())
		if message != "" {
			s.sendSystemChatComponent(sess, component{translate: chatInvalidCommandSignature, color: "red"})
			return
		}
	}
	s.handleChatText(sess, text, true, nil)
}

// routePlayerAction runs the survival action extras first (drop/swap)
// and falls back to the digging state machine.
func (s *Server) routePlayerAction(sess *Session, p protocol.Packet) {
	if sess.ver.Protocol == ProtocolVersion {
		const packetType = "ServerboundPlayerActionPacket"
		r := protocol.NewPacketReader(p.Data)
		action, err := r.VarInt()
		if err == nil && (action < 0 || action > 7) {
			s.disconnectPlayDecodeError(sess, p.ID, packetType, 0)
			return
		}
		if err == nil {
			// Packed position and one unsigned direction byte.
			_, err = r.Read(9)
		}
		if err == nil {
			_, err = r.VarInt()
		}
		if !s.checkDecodedPlayBody(sess, p, packetType, err, r.Remaining()) {
			return
		}
		if sess.interactionsOpen(s.TickCount()) {
			sess.recordPlayerAction()
		}
		switch action {
		case actionDropStack, actionDropItem, actionSwapHands:
			if !sess.clientTerrainReady() || sess.mode() == GameModeSpectator {
				return
			}
		}
	}
	if !s.handlePlayerActionExtras(sess, p) {
		s.handleDig(sess, p)
	}
}

// routeClickContainer handles a container click; any equipment slots
// it moved are picked up by the tick-time detectEquipmentUpdates.
func (s *Server) routeClickContainer(sess *Session, p protocol.Packet) {
	if sess.ver.Protocol == ProtocolVersion {
		var ok bool
		p, ok = s.decodeContainerClickBody(sess, p)
		if !ok {
			return
		}
		sess.recordPlayerAction()
		s.handleContainerClick776(sess, p)
		return
	}
	s.handleClickContainer(sess, p)
}

func (s *Server) handleContainerClick776(sess *Session, p protocol.Packet) {
	r := protocol.NewPacketReader(p.Data)
	windowID, _ := r.VarInt()
	clientState, _ := r.VarInt()

	sess.windowMu.Lock()
	window, current := sess.window, sess.windowState
	sess.windowMu.Unlock()
	if window == nil {
		current = sess.invState.Load()
	}
	if window != nil && window.merchant != nil && s.merchantForMenu(sess, window) == nil {
		return
	}
	sameWindow := (window == nil && windowID == 0) || (window != nil && window.id == windowID)
	// A spectator receives the current contents even for a matching
	// revision. No click gesture or client prediction takes effect.
	if sess.mode() == GameModeSpectator {
		if sameWindow {
			s.resyncClickWindow(sess, window, current)
		}
		return
	}
	if sameWindow && window != nil && !blockMenuStillValid(sess, window) {
		return
	}
	if !sameWindow || clientState == current {
		s.handleClickContainer(sess, p)
		return
	}

	payload := p.Data[len(p.Data)-r.Remaining():]
	// The table emits result previews before reconciling even a stale
	// click. Preserve the original revision so the table sends the final
	// snapshot after those state changes.
	slot, _ := r.Short()
	button, _ := r.Byte()
	mode, _ := r.VarInt()
	table := window != nil && window.craft != nil
	if table && !sess.quickCraft.active && tableMove(int(slot), mode) {
		s.handleClickContainer(sess, p)
		return
	}

	// Apply the click against the current menu, then send its authoritative
	// snapshot in place of the deltas that a matching state normally gets.
	var normalized protocol.Buffer
	normalized.VarInt(windowID)
	normalized.VarInt(current)
	normalized.Raw(payload)
	p.Data = normalized.Bytes()

	// A bundle override on the player inventory publishes its crafting
	// result even on a stale click. An active drag must still retire first.
	if window == nil && !sess.quickCraft.active && s.handleBundleClickPacket(sess, p, true) {
		return
	}
	if window == nil || table {
		slots := slotCount
		if table {
			slots = craftTableSlots
		}
		if mode == 5 {
			s.handleQuickCraftPacket(sess, p, true)
			return
		}
		if mode == 6 && slot >= 0 && int(slot) < slots && !sess.quickCraft.active {
			s.handlePickupAllPacket(sess, p, true)
			return
		}
		if window == nil && !sess.quickCraft.active && s.handlePlayerPickup776(sess, slot, button, mode, r, true) {
			return
		}
	}
	sess.suppressContainerUpdates.Store(true)
	s.handleClickContainer(sess, p)
	sess.suppressContainerUpdates.Store(false)
	s.resyncClickWindow(sess, window, current)
}

func (s *Server) resyncClickWindow(sess *Session, window *openWindow, current int32) {
	next := (current + 1) & 32767
	sess.windowMu.Lock()
	if sess.window != window {
		sess.windowMu.Unlock()
		return
	}
	if window != nil {
		sess.windowState = next
	}
	sess.windowMu.Unlock()
	if window == nil {
		sess.invState.Store(next)
		_ = s.sendContainerContent(sess)
	} else {
		s.sendClickWindowContent(sess, window)
		if window.crafterPreview != nil {
			s.sendCrafterProperties(sess, window)
		}
		if window.furnace != nil {
			s.sendFurnaceProperties(sess, window, true)
		}
	}
}

func (s *Server) decodeContainerClickBody(sess *Session, p protocol.Packet) (protocol.Packet, bool) {
	const packetType = "ServerboundContainerClickPacket"
	r := protocol.NewPacketReader(p.Data)
	for range 2 { // container and state IDs
		if _, err := r.VarInt(); err != nil {
			s.disconnectPlayDecodeError(sess, p.ID, packetType, 0)
			return p, false
		}
	}
	if _, err := r.Read(3); err != nil { // slot short and button byte
		s.disconnectPlayDecodeError(sess, p.ID, packetType, 0)
		return p, false
	}
	modeStart := len(p.Data) - r.Remaining()
	mode, err := r.VarInt()
	if err != nil {
		s.disconnectPlayDecodeError(sess, p.ID, packetType, 0)
		return p, false
	}
	modeEnd := len(p.Data) - r.Remaining()
	if _, ok := sess.readChangedSlots(r); !ok {
		s.disconnectPlayDecodeError(sess, p.ID, packetType, 0)
		return p, false
	}
	if _, ok := sess.readHashedSlot(r); !ok {
		s.disconnectPlayDecodeError(sess, p.ID, packetType, 0)
		return p, false
	}
	if !s.checkDecodedPlayBody(sess, p, packetType, nil, r.Remaining()) {
		return p, false
	}
	if mode < 0 || mode > 6 {
		// The 26.2 enumeration maps unrecognized ordinals to PICKUP.
		var normalized protocol.Buffer
		normalized.Raw(p.Data[:modeStart])
		normalized.VarInt(0)
		normalized.Raw(p.Data[modeEnd:])
		p.Data = normalized.Bytes()
	}
	return p, true
}

// routeChatCommandSigned is the signed Chat Command (0x08).
func (s *Server) routeChatCommandSigned(sess *Session, p protocol.Packet) {
	r := protocol.NewPacketReader(p.Data)
	if sess.ver.Protocol != ProtocolVersion {
		if text, err := r.String(); err == nil {
			s.dispatchCommandText(sess, text)
		}
		return
	}
	command, ack, err := readSignedChatCommand(r)
	if err != nil {
		s.disconnectWithComponent(sess, translatable("disconnect.genericReason", "Invalid Signed Chat Command"))
		return
	}
	seen, ok := sess.chatDelivery.acknowledge(ack)
	if !ok {
		s.disconnectWithComponent(sess, translatable(chatValidationFailed))
		return
	}
	if illegalChatText(command.text) {
		s.disconnectWithComponent(sess, translatable("multiplayer.disconnect.illegal_characters"))
		return
	}
	if s.handleSignedChatCommandArgument(sess, command, seen) {
		return
	}
	s.dispatchCommandText(sess, command.text)
}
