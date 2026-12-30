package server

import (
	"bytes"
	"maps"
	"math/rand/v2"
	"slices"
	"testing"

	"mc-go/internal/protocol"
)

func varInts(values ...int32) []byte {
	var b []byte
	for _, v := range values {
		b = protocol.AppendVarInt(b, v)
	}
	return b
}

func joined(parts ...[]byte) []byte {
	var b []byte
	for _, p := range parts {
		b = append(b, p...)
	}
	return b
}

func wireText(text string) []byte {
	var b protocol.Buffer
	b.String(text)
	return b.Bytes()
}

// validPlayBodies holds one accepted body for every packet that waits for a
// tick.
func validPlayBodies() map[int32][]byte {
	zeros := func(n int) []byte { return make([]byte, n) }
	return map[int32][]byte{
		IDPlayTeleportConfirmSB:           varInts(3),
		IDPlayAttackSB:                    varInts(9),
		IDPlayBlockEntityTagQuerySB:       joined(varInts(300), zeros(8)),
		IDPlayBundleItemSelectedSB:        varInts(4, -1),
		IDPlayChangeDifficultySB:          varInts(2),
		IDPlayChangeGameModeSB:            varInts(1),
		IDPlayChunkBatchRecvSB:            zeros(4),
		IDPlayClickContainerSB:            joined(varInts(0, 1), zeros(3), varInts(0, 1), []byte{0, 5, 1}, varInts(1, 1, 0, 0), []byte{0}),
		IDPlayClientInfoSB:                joined(wireText("en_us"), []byte{8}, varInts(0), []byte{1, 0x7f}, varInts(1), []byte{0, 1}, varInts(0)),
		IDPlayClientStatusSB:              varInts(1),
		IDPlayClientTickEndSB:             nil,
		IDPlayCommandSuggestionSB:         joined(varInts(7), wireText("/list x")),
		IDPlayContainerButtonClickSB:      varInts(1, 2),
		IDPlayCloseContainerSB:            varInts(1),
		IDPlayContainerSlotStateChangedSB: joined(varInts(1, 2), []byte{1}),
		IDPlayCreativeSlotSB:              joined([]byte{0, 36}, varInts(1, 1, 0, 0)),
		IDPlayCustomClickActionSB:         joined(wireText("a:b"), varInts(1), []byte{0}),
		IDPlayDebugSubscriptionRequestSB:  varInts(1, 0),
		IDPlayEntityTagQuerySB:            varInts(1, 200),
		IDPlayInteractSB:                  joined(varInts(200, 0), zeros(1), []byte{0}),
		IDPlayJigsawGenerateSB:            joined(zeros(8), varInts(3), []byte{1}),
		IDPlayLockDifficultySB:            zeros(1),
		IDPlayMovePosSB:                   zeros(25),
		IDPlayMovePosRotSB:                zeros(33),
		IDPlayMoveRotSB:                   zeros(9),
		IDPlayMoveStatusSB:                zeros(1),
		IDPlayMoveVehicleSB:               zeros(33),
		IDPlayPaddleBoatSB:                zeros(2),
		IDPlayPickItemFromBlockSB:         zeros(9),
		IDPlayPickItemFromEntitySB:        joined(varInts(200), []byte{1}),
		IDPlayPlaceRecipeSB:               joined(varInts(0, 300), []byte{1}),
		IDPlayPlayerAbilitiesSB:           zeros(1),
		IDPlayPlayerActionSB:              joined(varInts(2), zeros(9), varInts(5)),
		IDPlayPlayerCommandSB:             varInts(1, 3, 0),
		IDPlayPlayerInputSB:               zeros(1),
		IDPlayPlayerLoadedSB:              nil,
		IDPlayRecipeBookChangeSettingsSB:  joined(varInts(3), zeros(2)),
		IDPlayRecipeBookSeenRecipeSB:      varInts(12),
		IDPlayRenameItemSB:                wireText("name"),
		IDPlayResourcePackSB:              joined(zeros(16), varInts(0)),
		IDPlaySeenAdvancementsSB:          joined(varInts(0), wireText("story/root")),
		IDPlaySelectTradeSB:               varInts(1),
		IDPlaySetBeaconSB:                 joined([]byte{1}, varInts(1), []byte{0}),
		IDPlayHeldChangeSB:                zeros(2),
		IDPlaySetCommandBlockSB:           joined(zeros(8), wireText("say x"), varInts(1), []byte{1}),
		IDPlaySetCommandMinecartSB:        joined(varInts(300), wireText("say x"), []byte{1}),
		IDPlaySetGameRuleSB:               joined(varInts(1), wireText("a:b"), wireText("true")),
		IDPlaySetJigsawBlockSB:            joined(zeros(8), wireText("a:b"), wireText("a:b"), wireText("a:b"), wireText("air"), wireText("aligned"), varInts(0, 0)),
		IDPlaySetStructureBlockSB:         joined(zeros(8), varInts(0, 0), wireText("a"), zeros(6), varInts(0, 0), wireText(""), zeros(4), varInts(0), zeros(1)),
		IDPlaySetTestBlockSB:              joined(zeros(8), varInts(0), wireText("")),
		IDPlaySpectatorActionSB:           varInts(0),
		IDPlaySwingArmSB:                  varInts(1),
		IDPlayTeleportToEntitySB:          zeros(16),
		IDPlayTestInstanceBlockActionSB:   joined(zeros(8), varInts(2), []byte{0}, varInts(0, 0, 0, 0), []byte{0}, varInts(0), []byte{0}),
		IDPlayUseItemOnSB:                 joined(varInts(0), zeros(8), varInts(1), zeros(14), varInts(5)),
		IDPlayUseItemSB:                   joined(varInts(0, 5), zeros(8)),
	}
}

// The check on arrival and the packet's own handler must agree on every body.
// If the reader queues a body that its handler rejects, the disconnect comes a
// tick late. If it holds back a good one, that packet overtakes the queue.
func TestMalformedPlayBodyMatchesHandlers(t *testing.T) {
	bodies := validPlayBodies()
	for id := range playServerbound {
		if _, ok := bodies[id]; !ok && !handledBetweenTicks(id) && id != IDPlayChatSessionUpdateSB {
			name, _ := officialName(PacketStatePlay, PacketDirServerbound, id)
			t.Errorf("%s (%#x) has no body check", name, id)
		}
	}
	s := simulationTestServer(t)
	players := make([]*Session, len(bodies))
	s.MaxPlayers = len(players)
	admitTestCrowd(t, s, players, func(i int) (float64, float64) { return 8.5 + 16*float64(i), 8.5 })
	sess := players[0]
	profile, err := sess.javaProfile()
	if err != nil {
		t.Fatal(err)
	}
	drain := func() (reason []byte) {
		for {
			select {
			case p := <-sess.sendCh:
				sess.retireOutbound(p)
				if p.id == IDPlayDisconnect {
					reason = p.data
				}
			default:
				return reason
			}
		}
	}
	drain()
	random := rand.New(rand.NewPCG(5, 7))
	accepted, refused := 0, 0
	compare := func(id int32, body []byte, want string) {
		t.Helper()
		if sess.gone() {
			t.Fatalf("player lost before %#x %x", id, body)
		}
		p := protocol.Packet{ID: id, Data: body}
		malformed := malformedPlayBody(p, profile)
		s.simulationStepPacket(nil, sess, protocol.Packet{ID: id, Data: slices.Clone(body)}, playServerbound[id])
		reason := drain()
		sess.closing.Store(false)
		rejected := bytes.Contains(reason, []byte("DecoderException"))
		name, _ := officialName(PacketStatePlay, PacketDirServerbound, id)
		if malformed != rejected {
			t.Errorf("%s %x: arrival check rejects %v, handler rejects %v", name, body, malformed, rejected)
		}
		if want == "good" && malformed || want == "bad" && !malformed {
			t.Errorf("%s %x: rejected %v, want a %s body", name, body, malformed, want)
		}
		if malformed {
			refused++
		} else {
			accepted++
		}
	}
	for i, id := range slices.Sorted(maps.Keys(bodies)) {
		sess = players[i]
		drain()
		body := bodies[id]
		compare(id, body, "good")
		compare(id, joined(body, []byte{0x7f}), "bad")
		for n := range body {
			compare(id, body[:n], "bad")
		}
		for range 200 {
			changed := slices.Clone(body)
			for range 1 + random.IntN(2) {
				if len(changed) > 0 {
					changed[random.IntN(len(changed))] = byte(random.Uint32())
				}
			}
			compare(id, changed, "")
		}
	}
	t.Logf("%d accepted, %d refused", accepted, refused)
}
