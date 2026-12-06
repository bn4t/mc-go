package blackbox

import (
	"fmt"
	"strings"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestSmallPlayControlFramingParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()
	const decoder = "Internal Exception: io.netty.handler.codec.DecoderException: "
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			for _, shape := range []struct {
				id          int32
				name, class string
				short, good []byte
			}{
				{server.IDPlayAttackSB, "attack", "ServerboundAttackPacket", []byte{0x80}, []byte{0}},
				{server.IDPlayBlockEntityTagQuerySB, "block_entity_tag_query", "ServerboundBlockEntityTagQueryPacket", make([]byte, 8), make([]byte, 9)},
				{server.IDPlayBundleItemSelectedSB, "bundle_item_selected", "ServerboundSelectBundleItemPacket", []byte{0}, []byte{0, 0}},
				{server.IDPlayChangeDifficultySB, "change_difficulty", "ServerboundChangeDifficultyPacket", []byte{0x80}, []byte{0x80, 1}},
				{server.IDPlayChangeGameModeSB, "change_game_mode", "ServerboundChangeGameModePacket", []byte{0x80}, []byte{0x80, 1}},
				{server.IDPlayChunkBatchRecvSB, "chunk_batch_received", "ServerboundChunkBatchReceivedPacket", []byte{0, 0, 0}, []byte{0x7f, 0xc0, 0, 0}},
				{server.IDPlayClientTickEndSB, "client_tick_end", "ServerboundClientTickEndPacket", nil, nil},
				{server.IDPlayContainerButtonClickSB, "container_button_click", "ServerboundContainerButtonClickPacket", []byte{0}, []byte{0, 0x80, 1}},
				{server.IDPlayContainerSlotStateChangedSB, "container_slot_state_changed", "ServerboundContainerSlotStateChangedPacket", []byte{0, 0}, []byte{0, 0, 0xff}},
				{server.IDPlayCloseContainerSB, "container_close", "ServerboundContainerClosePacket", []byte{0x80}, []byte{0x80, 1}},
				{server.IDPlayEditBookSB, "edit_book", "ServerboundEditBookPacket", []byte{0, 0}, []byte{0, 0, 0xff, 0}},
				{server.IDPlayInteractSB, "interact", "ServerboundInteractPacket", []byte{0, 0, 1, 0}, []byte{0, 127, 0, 0xff}},
				{server.IDPlayJigsawGenerateSB, "jigsaw_generate", "ServerboundJigsawGeneratePacket", make([]byte, 9), append(make([]byte, 9), 0xff)},
				{server.IDPlayLockDifficultySB, "lock_difficulty", "ServerboundLockDifficultyPacket", nil, []byte{0xff}},
				{server.IDPlayMoveVehicleSB, "move_vehicle", "ServerboundMoveVehiclePacket", make([]byte, 32), append(make([]byte, 32), 0xff)},
				{server.IDPlayPickItemFromBlockSB, "pick_item_from_block", "ServerboundPickItemFromBlockPacket", make([]byte, 8), append(make([]byte, 8), 0xff)},
				{server.IDPlayPickItemFromEntitySB, "pick_item_from_entity", "ServerboundPickItemFromEntityPacket", []byte{0}, []byte{0, 0xff}},
				{server.IDPlayPlaceRecipeSB, "place_recipe", "ServerboundPlaceRecipePacket", []byte{0, 0}, []byte{0, 0, 0xff}},
				{server.IDPlayPlayerAbilitiesSB, "player_abilities", "ServerboundPlayerAbilitiesPacket", nil, []byte{0xff}},
				{server.IDPlayPlayerActionSB, "player_action", "ServerboundPlayerActionPacket", make([]byte, 10), []byte{4, 0, 0, 0, 0, 0, 0, 0, 0, 0xff, 0}},
				{server.IDPlayPlayerCommandSB, "player_command", "ServerboundPlayerCommandPacket", []byte{0, 0}, []byte{0, 0, 0}},
				{server.IDPlayPlayerInputSB, "player_input", "ServerboundPlayerInputPacket", nil, []byte{0xff}},
				{server.IDPlayPaddleBoatSB, "paddle_boat", "ServerboundPaddleBoatPacket", []byte{0}, []byte{0xff, 2}},
				{server.IDPlayPlayerLoadedSB, "player_loaded", "ServerboundPlayerLoadedPacket", nil, nil},
				{server.IDPlayRecipeBookChangeSettingsSB, "recipe_book_change_settings", "ServerboundRecipeBookChangeSettingsPacket", []byte{0, 0}, []byte{3, 0xff, 2}},
				{server.IDPlayRecipeBookSeenRecipeSB, "recipe_book_seen_recipe", "ServerboundRecipeBookSeenRecipePacket", []byte{0x80}, []byte{0}},
				{server.IDPlayRenameItemSB, "rename_item", "ServerboundRenameItemPacket", []byte{1}, []byte{1, 0xff}},
				{server.IDPlaySeenAdvancementsSB, "seen_advancements", "ServerboundSeenAdvancementsPacket", []byte{0}, []byte{1}},
				{server.IDPlaySelectTradeSB, "select_trade", "ServerboundSelectTradePacket", []byte{0x80}, []byte{0x80, 1}},
				{server.IDPlaySpectatorActionSB, "spectator_action", "ServerboundSpectatorActionPacket", []byte{0x80}, []byte{0xff, 0xff, 0xff, 0xff, 0x0f}},
				{server.IDPlayTeleportToEntitySB, "teleport_to_entity", "ServerboundTeleportToEntityPacket", make([]byte, 15), make([]byte, 16)},
				{server.IDPlaySetCommandBlockSB, "set_command_block", "ServerboundSetCommandBlockPacket", make([]byte, 10), append(make([]byte, 10), 0xff)},
				{server.IDPlaySetCommandMinecartSB, "set_command_minecart", "ServerboundSetCommandMinecartPacket", []byte{0, 0}, []byte{0, 0, 0xff}},
				{server.IDPlaySetJigsawBlockSB, "set_jigsaw_block", "ServerboundSetJigsawBlockPacket", make([]byte, 11), append(make([]byte, 8), 1, 'a', 1, 'b', 1, 'c', 0, 0, 0, 0)},
				{server.IDPlaySetTestBlockSB, "set_test_block", "ServerboundSetTestBlockPacket", make([]byte, 9), append(make([]byte, 8), 127, 0)},
				{server.IDPlayUpdateSignSB, "sign_update", "ServerboundSignUpdatePacket", make([]byte, 12), signFramingBody(192)},
				{server.IDPlayTestInstanceBlockActionSB, "test_instance_block_action", "ServerboundTestInstanceBlockActionPacket", make([]byte, 16), testInstanceFramingBody("probe", []byte{8, 0, 1, 'x'})},
				{server.IDPlaySetBeaconSB, "set_beacon", "ServerboundSetBeaconPacket", []byte{0}, []byte{0xff, 0, 0}},
				{server.IDPlayHeldChangeSB, "set_carried_item", "ServerboundSetCarriedItemPacket", []byte{0}, []byte{0, 8}},
			} {
				t.Run(shape.name, func(t *testing.T) {
					packet := "serverbound/minecraft:" + shape.name
					trailing := fmt.Sprintf("%sjava.io.IOException: Packet play/%s (%s) was larger than I expected, found 1 bytes extra whilst reading packet %s", decoder, packet, shape.class, packet)
					for _, tc := range []struct {
						name   string
						body   []byte
						detail string
					}{
						{"short", shape.short, decoder + "Failed to decode packet '" + packet + "'"},
						{"valid", shape.good, ""},
						{"trailing", append(shape.good, 0), trailing},
					} {
						if tc.name == "short" && len(shape.good) == 0 {
							continue
						}
						t.Run(tc.name, func(t *testing.T) {
							peer := openChatTestPeer(t, target.addr, "SmallFraming")
							sendChatWirePacket(t, peer, shape.id, tc.body)
							assertPlayControlOutcome(t, peer, tc.detail)
						})
					}
				})
			}
		})
	}
}

func signFramingBody(emojiCount int) []byte {
	var body protocol.Buffer
	body.Position(0, 0, 0)
	body.Byte(0xff)
	body.String(strings.Repeat("😀", emojiCount))
	body.String("")
	body.String("")
	body.String("")
	return body.Bytes()
}

func testInstanceFramingBody(name string, message []byte) []byte {
	var body protocol.Buffer
	body.Position(0, 0, 0)
	body.VarInt(127)
	body.Byte(0xff)
	body.String(name)
	body.VarInt(1)
	body.VarInt(-2)
	body.VarInt(3)
	body.VarInt(-1)
	body.Byte(0xff)
	body.VarInt(127)
	body.Byte(0xff)
	body.Raw(message)
	return body.Bytes()
}
