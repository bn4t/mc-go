package blackbox

import (
	"fmt"
	"testing"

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
				{server.IDPlayBundleItemSelectedSB, "bundle_item_selected", "ServerboundSelectBundleItemPacket", []byte{0}, []byte{0, 0}},
				{server.IDPlayChangeDifficultySB, "change_difficulty", "ServerboundChangeDifficultyPacket", []byte{0x80}, []byte{0x80, 1}},
				{server.IDPlayChangeGameModeSB, "change_game_mode", "ServerboundChangeGameModePacket", []byte{0x80}, []byte{0x80, 1}},
				{server.IDPlayChunkBatchRecvSB, "chunk_batch_received", "ServerboundChunkBatchReceivedPacket", []byte{0, 0, 0}, []byte{0x7f, 0xc0, 0, 0}},
				{server.IDPlayClientTickEndSB, "client_tick_end", "ServerboundClientTickEndPacket", nil, nil},
				{server.IDPlayCloseContainerSB, "container_close", "ServerboundContainerClosePacket", []byte{0x80}, []byte{0x80, 1}},
				{server.IDPlayLockDifficultySB, "lock_difficulty", "ServerboundLockDifficultyPacket", nil, []byte{0xff}},
				{server.IDPlayMoveVehicleSB, "move_vehicle", "ServerboundMoveVehiclePacket", make([]byte, 32), append(make([]byte, 32), 0xff)},
				{server.IDPlayPlayerAbilitiesSB, "player_abilities", "ServerboundPlayerAbilitiesPacket", nil, []byte{0xff}},
				{server.IDPlayPlayerInputSB, "player_input", "ServerboundPlayerInputPacket", nil, []byte{0xff}},
				{server.IDPlayPaddleBoatSB, "paddle_boat", "ServerboundPaddleBoatPacket", []byte{0}, []byte{0xff, 2}},
				{server.IDPlayPlayerLoadedSB, "player_loaded", "ServerboundPlayerLoadedPacket", nil, nil},
				{server.IDPlayRenameItemSB, "rename_item", "ServerboundRenameItemPacket", []byte{1}, []byte{1, 0xff}},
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
