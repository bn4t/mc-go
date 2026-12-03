//go:build blackbox

package blackbox

import (
	"context"
	"os"
	"reflect"
	"strconv"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestLiveDefaultGameModeParity(t *testing.T) {
	if os.Getenv(targetProp) != "" {
		t.Skip("live default game mode comparison requires local server properties")
	}
	jar := blackboxJar(t)
	for _, force := range []bool{false, true} {
		t.Run("force="+strconv.FormatBool(force), func(t *testing.T) {
			for _, leg := range []struct{ name, jar string }{{"vanilla", jar}, {"mc-go", ""}} {
				t.Run(leg.name, func(t *testing.T) {
					addr, stop := startForceGameModeWorld(t, leg.jar, t.TempDir(), force)
					defer stop()
					checkLiveDefaultGameMode(t, addr, force)
				})
			}
		})
	}
}

func checkLiveDefaultGameMode(t *testing.T, addr string, force bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	actor := compactSaveOpen(t, ctx, addr, 776, forceGameModeActor)
	defer actor.Close()
	peer := compactSaveOpen(t, ctx, addr, 776, "ModePeer")
	defer peer.Close()
	operator := movingBorderDriver{t: t, ctx: ctx, client: actor}
	checkMode := func(name string, want int32) {
		t.Helper()
		got := readEndReturnInteger(t, &operator, "data get entity "+name+" playerGameType", "commands.data.entity.query")
		if got != want {
			t.Errorf("%s authoritative mode = %d, want %d", name, got, want)
		}
	}

	checkMode(actor.Username(), server.GameModeSurvival)
	checkMode(peer.Username(), server.GameModeSurvival)
	movingBorderReply(t, operator.command("gamemode creative "+peer.Username()), "commands.gamemode.success.other")
	movingBorderReply(t, operator.command("scoreboard objectives add live_default dummy"), "commands.scoreboard.objectives.add.success")
	movingBorderReply(t, operator.command("scoreboard players set #changed live_default 99"), "commands.scoreboard.players.set.success.single")
	checkMode(actor.Username(), server.GameModeSurvival)
	checkMode(peer.Username(), server.GameModeCreative)
	liveDefaultModeFence(t, ctx, actor, peer, "prepared", nil)

	if err := actor.Command("execute store result score #changed live_default run defaultgamemode creative"); err != nil {
		t.Fatal(err)
	}
	var ownerUpdates, peerUpdates, replies []conformance.Packet
	liveDefaultModeFence(t, ctx, actor, actor, "owner", func(p conformance.Packet) {
		if isLiveDefaultModeUpdate(p) {
			ownerUpdates = append(ownerUpdates, p)
		}
		if p.ID == server.IDPlaySystemChatCB {
			replies = append(replies, p)
		}
	})
	liveDefaultModeFence(t, ctx, actor, peer, "peer", func(p conformance.Packet) {
		if isLiveDefaultModeUpdate(p) {
			peerUpdates = append(peerUpdates, p)
		}
	})
	feedback := movingBorderReply(t, replies, "commands.defaultgamemode.success")
	if want := []any{map[string]any{"translate": "gameMode.creative"}}; !reflect.DeepEqual(feedback, want) {
		t.Errorf("default mode feedback = %#v, want %#v", feedback, want)
	}

	creativeAbilities := [9]byte{0x0d, 0x3d, 0x4c, 0xcc, 0xcd, 0x3d, 0xcc, 0xcc, 0xcd}
	var wantOwner, wantPeer []conformance.Packet
	wantMode, wantChanged := int32(server.GameModeSurvival), int32(0)
	if force {
		wantMode, wantChanged = server.GameModeCreative, 1
		var info protocol.Buffer
		info.Byte(0x04)
		info.VarInt(1)
		info.UUID(offlineUUIDBlackbox(actor.Username()))
		info.VarInt(server.GameModeCreative)
		modeUpdate := conformance.Packet{ID: server.IDPlayPlayerInfoUpdate, Data: info.Bytes()}
		abilities := conformance.Packet{ID: server.IDPlayAbilitiesCB, Data: creativeAbilities[:]}
		gameEvent := conformance.Packet{ID: server.IDPlayGameEvent, Data: []byte{0x03, 0x3f, 0x80, 0, 0}}
		wantOwner = []conformance.Packet{abilities, modeUpdate, gameEvent, abilities}
		wantPeer = []conformance.Packet{modeUpdate}
	}
	if !reflect.DeepEqual(ownerUpdates, wantOwner) {
		t.Errorf("owner mode packets = %+v, want %+v", ownerUpdates, wantOwner)
	}
	if !reflect.DeepEqual(peerUpdates, wantPeer) {
		t.Errorf("peer mode packets = %+v, want %+v", peerUpdates, wantPeer)
	}
	args := movingBorderReply(t, operator.command("scoreboard players get #changed live_default"), "commands.scoreboard.players.get.success")
	if len(args) != 3 {
		t.Fatalf("changed count receipt arguments = %#v", args)
	}
	wrapped, _ := args[1].(map[string]any)
	if changed, ok := wrapped[""].(int32); len(wrapped) != 1 || !ok || changed != wantChanged {
		t.Errorf("changed count = %#v, want TAG_Int %d", args[1], wantChanged)
	}
	checkMode(actor.Username(), wantMode)
	checkMode(peer.Username(), server.GameModeCreative)

	fresh := compactSaveOpen(t, ctx, addr, 776, "ModeDefaultNew")
	defer fresh.Close()
	join := observeForceGameModeJoin(t, ctx, fresh, fresh.Username())
	wantJoin := forceGameModeJoin{
		modes:     forceGameModePair{server.GameModeCreative, -1},
		abilities: creativeAbilities,
		tabMode:   server.GameModeCreative,
	}
	if join != wantJoin {
		t.Errorf("fresh Join = %+v, want %+v", join, wantJoin)
	}
	liveDefaultModeFence(t, ctx, actor, fresh, "fresh", nil)
	checkMode(fresh.Username(), server.GameModeCreative)
}

func liveDefaultModeFence(t *testing.T, ctx context.Context, actor, recipient *conformance.PlayClient, marker string, observe func(conformance.Packet)) {
	t.Helper()
	marker = "live-default-" + marker
	if err := actor.Command("tellraw " + recipient.Username() + " " + strconv.Quote(marker)); err != nil {
		t.Fatal(err)
	}
	deadline, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if _, err := recipient.WaitPacket(deadline, func(p conformance.Packet) bool {
		if observe != nil {
			observe(p)
		}
		return compactSaveLiteralToken(p, marker)
	}); err != nil {
		t.Fatalf("%s receipt on %s: %v", marker, recipient.Username(), err)
	}
}

func isLiveDefaultModeUpdate(p conformance.Packet) bool {
	switch p.ID {
	case server.IDPlayAbilitiesCB:
		return true
	case server.IDPlayGameEvent:
		return len(p.Data) > 0 && p.Data[0] == 0x03
	case server.IDPlayPlayerInfoUpdate:
		return len(p.Data) > 0 && p.Data[0]&0x04 != 0
	default:
		return false
	}
}
