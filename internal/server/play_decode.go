package server

import (
	"errors"

	"mc-go/internal/protocol"
)

// Vanilla decodes a packet on its network thread and queues only the result.
// A body that does not decode disconnects at once, also ahead of the player's
// packets that still wait for their tick, and nothing after it is read.
//
// The checks here run on the connection reader and touch no player state. A
// malformed packet skips the queue, and its ordinary handler then reports it.

type bodyField func(*protocol.PacketReader) bool

func fixedBytes(n int) bodyField {
	return func(r *protocol.PacketReader) bool { _, err := r.Read(n); return err == nil }
}

func varIntField(r *protocol.PacketReader) bool { _, err := r.VarInt(); return err == nil }

// ordinalField is an enumeration that fails on an unknown value.
func ordinalField(size int32) bodyField {
	return func(r *protocol.PacketReader) bool {
		v, err := r.VarInt()
		return err == nil && v >= 0 && v < size
	}
}

func textField(limit int32) bodyField {
	return func(r *protocol.PacketReader) bool { _, err := readJavaString(r, limit); return err == nil }
}

func directionField(r *protocol.PacketReader) bool {
	_, _, _, err := r.ReadLpVec3()
	return err == nil
}

func editField[T any](read func(*protocol.PacketReader, int32) (T, error)) bodyField {
	return func(r *protocol.PacketReader) bool { _, err := read(r, ProtocolVersion); return err == nil }
}

const (
	boolBytes     = 1
	positionBytes = 8
	uuidBytes     = 16
)

// playBodies describes the protocol 776 packets that wait for a tick.
var playBodies = map[int32][]bodyField{
	IDPlayTeleportConfirmSB:           {varIntField},
	IDPlayAttackSB:                    {varIntField},
	IDPlayBlockEntityTagQuerySB:       {varIntField, fixedBytes(positionBytes)},
	IDPlayBundleItemSelectedSB:        {varIntField, bundleIndexField},
	IDPlayChangeDifficultySB:          {varIntField},
	IDPlayChangeGameModeSB:            {varIntField},
	IDPlayChatSessionUpdateSB:         {chatSessionField},
	IDPlayChunkBatchRecvSB:            {fixedBytes(4)},
	IDPlayClientStatusSB:              {ordinalField(3)},
	IDPlayClientTickEndSB:             {},
	IDPlayClientInfoSB:                {clientInfoField},
	IDPlayCommandSuggestionSB:         {varIntField, textField(32500)},
	IDPlayContainerButtonClickSB:      {varIntField, varIntField},
	IDPlayCloseContainerSB:            {varIntField},
	IDPlayContainerSlotStateChangedSB: {varIntField, varIntField, fixedBytes(boolBytes)},
	IDPlayDebugSubscriptionRequestSB:  {debugSubscriptionField},
	IDPlayEntityTagQuerySB:            {varIntField, varIntField},
	IDPlayInteractSB:                  {varIntField, varIntField, directionField, fixedBytes(boolBytes)},
	IDPlayJigsawGenerateSB:            {fixedBytes(positionBytes), varIntField, fixedBytes(boolBytes)},
	IDPlayLockDifficultySB:            {fixedBytes(boolBytes)},
	IDPlayMovePosSB:                   {fixedBytes(3*8 + 1)},
	IDPlayMovePosRotSB:                {fixedBytes(3*8 + 2*4 + 1)},
	IDPlayMoveRotSB:                   {fixedBytes(2*4 + 1)},
	IDPlayMoveStatusSB:                {fixedBytes(1)},
	IDPlayMoveVehicleSB:               {fixedBytes(3*8 + 2*4 + boolBytes)},
	IDPlayPaddleBoatSB:                {fixedBytes(2 * boolBytes)},
	IDPlayPickItemFromBlockSB:         {fixedBytes(positionBytes + boolBytes)},
	IDPlayPickItemFromEntitySB:        {varIntField, fixedBytes(boolBytes)},
	IDPlayPlaceRecipeSB:               {varIntField, varIntField, fixedBytes(boolBytes)},
	IDPlayPlayerAbilitiesSB:           {fixedBytes(1)},
	IDPlayPlayerActionSB:              {ordinalField(8), fixedBytes(positionBytes + 1), varIntField},
	IDPlayPlayerCommandSB:             {varIntField, ordinalField(7), varIntField},
	IDPlayPlayerInputSB:               {fixedBytes(1)},
	IDPlayPlayerLoadedSB:              {},
	IDPlayRecipeBookChangeSettingsSB:  {ordinalField(4), fixedBytes(2 * boolBytes)},
	IDPlayRecipeBookSeenRecipeSB:      {varIntField},
	IDPlayRenameItemSB:                {textField(protocol.MaxStringLen)},
	IDPlayResourcePackSB:              {fixedBytes(uuidBytes), ordinalField(resourcePackDiscarded + 1)},
	IDPlaySeenAdvancementsSB:          {seenAdvancementsField},
	IDPlaySelectTradeSB:               {varIntField},
	IDPlaySetBeaconSB:                 {beaconEffectField, beaconEffectField},
	IDPlayHeldChangeSB:                {fixedBytes(2)},
	IDPlaySetCommandBlockSB:           {fixedBytes(positionBytes), textField(protocol.MaxStringLen), ordinalField(3), fixedBytes(1)},
	IDPlaySetCommandMinecartSB:        {varIntField, textField(protocol.MaxStringLen), fixedBytes(boolBytes)},
	IDPlaySetGameRuleSB:               {editField(func(r *protocol.PacketReader, _ int32) ([]gameRuleEdit, error) { return readGameRuleEdits(r) })},
	IDPlaySetJigsawBlockSB:            {editField(readJigsawEdit)},
	IDPlaySetStructureBlockSB:         {editField(readStructureBlockEdit)},
	IDPlaySetTestBlockSB:              {editField(readTestBlockEdit)},
	IDPlaySpectatorActionSB:           {varIntField},
	IDPlaySwingArmSB:                  {ordinalField(2)},
	IDPlayTeleportToEntitySB:          {fixedBytes(uuidBytes)},
	IDPlayTestInstanceBlockActionSB:   {editField(readTestInstanceEdit)},
	IDPlayUseItemOnSB:                 {ordinalField(2), fixedBytes(positionBytes), ordinalField(6), fixedBytes(3*4 + 2*boolBytes), varIntField},
	IDPlayUseItemSB:                   {ordinalField(2), varIntField, fixedBytes(2 * 4)},
	IDPlayCustomClickActionSB:         {customClickField},
}

// malformedPlayBody reports a protocol 776 body that vanilla fails to decode.
func malformedPlayBody(p protocol.Packet, profile *javaProfile) bool {
	r := protocol.NewPacketReader(p.Data)
	switch p.ID {
	case IDPlayClickContainerSB:
		return !containerClickDecodes(r, profile)
	case IDPlayCreativeSlotSB:
		return !creativeSlotDecodes(r, profile)
	}
	fields, known := playBodies[p.ID]
	if !known {
		return false
	}
	for _, field := range fields {
		if !field(r) {
			return true
		}
	}
	return r.Remaining() != 0
}

func bundleIndexField(r *protocol.PacketReader) bool {
	v, err := r.VarInt()
	return err == nil && v >= -1
}

func beaconEffectField(r *protocol.PacketReader) bool {
	present, err := readPlayBool(r, ProtocolVersion)
	if err != nil || !present {
		return err == nil
	}
	id, err := r.VarInt()
	d := builtinDomain(ProtocolVersion, "minecraft:mob_effect")
	return err == nil && d != nil && id >= 0 && int(id) < len(d.to776) && d.to776[id] >= 0
}

func seenAdvancementsField(r *protocol.PacketReader) bool {
	action, err := r.VarInt()
	if err != nil || action != 0 {
		return err == nil && action == 1
	}
	tab, err := readJavaString(r, protocol.MaxStringLen)
	return err == nil && validJavaIdentifier(tab)
}

func debugSubscriptionField(r *protocol.PacketReader) bool {
	domain := builtinDomain(ProtocolVersion, "minecraft:debug_subscription")
	n, err := r.VarInt()
	if err != nil || n < 0 || n > 32 || domain == nil {
		return false
	}
	for range n {
		if id, err := r.VarInt(); err != nil || id < 0 || int(id) >= len(domain.names) {
			return false
		}
	}
	return true
}

// wholeBody adapts a decoder that reads the packet to its end.
func wholeBody(r *protocol.PacketReader, decodes func([]byte) bool) bool {
	data, err := r.Read(r.Remaining())
	return err == nil && decodes(data)
}

func clientInfoField(r *protocol.PacketReader) bool {
	return wholeBody(r, func(b []byte) bool {
		_, trailing, valid := parseClientInfo(b, true)
		return valid && trailing == 0
	})
}

func customClickField(r *protocol.PacketReader) bool {
	return wholeBody(r, func(b []byte) bool {
		trailing, valid := readCustomClickAction(b)
		return valid && trailing == 0
	})
}

func chatSessionField(r *protocol.PacketReader) bool {
	return wholeBody(r, func(b []byte) bool { _, ok := decodeChatSession(b, true); return ok })
}

func containerClickDecodes(r *protocol.PacketReader, profile *javaProfile) bool {
	// Container and state IDs, the slot with its button, and the click type.
	if !varIntField(r) || !varIntField(r) || !fixedBytes(3)(r) || !varIntField(r) {
		return false
	}
	n, err := r.VarInt()
	if err != nil || n < 0 || n > 128 {
		return false
	}
	for range n {
		if _, err := r.Short(); err != nil {
			return false
		}
		if _, ok := profile.readHashedSlot(r); !ok {
			return false
		}
	}
	_, ok := profile.readHashedSlot(r)
	return ok && r.Remaining() == 0
}

func creativeSlotDecodes(r *protocol.PacketReader, profile *javaProfile) bool {
	if _, err := r.Short(); err != nil {
		return false
	}
	projected, err := profile.projectCreativeStack(r)
	if errors.Is(err, errUnmodeledSlotComponent) {
		return true
	}
	if err != nil || r.Remaining() != 0 {
		return false
	}
	stack, err := readCanonicalSlot(protocol.NewPacketReader(projected.Bytes()), 0)
	var failure *componentFailure
	return !errors.As(err, &failure) && stack.RepairCost >= 0
}
