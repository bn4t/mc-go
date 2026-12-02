package blackbox

import (
	"bytes"
	"fmt"
	"io"
	"slices"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const appearanceActor = "ModelActor"
const appearanceObserver = "ModelWatcher"

type appearanceFields struct {
	hand int32
	skin int32
}

func appearanceSettings(skin byte, hand int32) []byte {
	var b protocol.Buffer
	b.String("en_us")
	b.Byte(2)
	b.VarInt(0)
	b.Bool(true)
	b.Byte(skin)
	b.VarInt(hand)
	b.Bool(false)
	b.Bool(true)
	b.VarInt(0)
	return b.Bytes()
}

func appearanceReadMetadata(t *testing.T, p protocol.Packet, target int32) (appearanceFields, bool) {
	t.Helper()
	if p.ID != server.IDPlayEntityMetadata {
		return appearanceFields{}, false
	}
	r := bytes.NewReader(p.Data)
	id, err := protocol.ReadVarInt(r)
	if err != nil || id != target {
		return appearanceFields{}, false
	}
	fields := appearanceFields{-1, -1}
	for {
		index, err := r.ReadByte()
		if err != nil {
			t.Fatalf("unterminated metadata %x: %v", p.Data, err)
		}
		if index == 255 {
			if r.Len() != 0 {
				t.Fatalf("trailing metadata %x", p.Data)
			}
			return fields, fields.hand != -1 || fields.skin != -1
		}
		kind, err := protocol.ReadVarInt(r)
		if err != nil {
			t.Fatal(err)
		}
		switch kind {
		case 0, 8:
			value, err := r.ReadByte()
			if err != nil {
				t.Fatal(err)
			}
			if index == 16 {
				if kind != 0 {
					t.Fatalf("wrong skin serializer %d: %x", kind, p.Data)
				}
				fields.skin = int32(value)
			}
		case 1, 12, 14, 15, 19, 20, 42:
			value, err := protocol.ReadVarInt(r)
			if err != nil {
				t.Fatal(err)
			}
			if index == 15 {
				if kind != 42 {
					t.Fatalf("wrong hand serializer %d: %x", kind, p.Data)
				}
				fields.hand = value
			}
		case 3:
			var value [4]byte
			if _, err := io.ReadFull(r, value[:]); err != nil {
				t.Fatal(err)
			}
		case 17:
			count, err := protocol.ReadVarInt(r)
			if err != nil || count != 0 {
				t.Fatalf("unexpected particle list %x", p.Data)
			}
		default:
			t.Fatalf("unhandled player metadata accessor %d serializer %d: %x", index, kind, p.Data)
		}
	}
}

func appearanceWrite(t *testing.T, client playSession, id int32, data []byte) {
	t.Helper()
	if err := client.pw.WritePacket(id, data); err != nil {
		t.Fatal(err)
	}
}

func appearanceReadUntil(t *testing.T, client playSession, match func(protocol.Packet) bool) {
	t.Helper()
	readUntil(t, "appearance", client, func(p protocol.Packet) bool {
		switch p.ID {
		case server.IDPlaySyncPos:
			id, err := protocol.NewPacketReader(p.Data).VarInt()
			if err != nil {
				t.Fatal(err)
			}
			appearanceWrite(t, client, server.IDPlayTeleportConfirmSB, protocol.AppendVarInt(nil, id))
		case server.IDPlayDisconnect:
			t.Fatalf("play disconnect: %s", chatTextBlackbox(t, p.Data))
		}
		return match(p)
	})
}

func appearanceJoin(t *testing.T, addr, name string, older, latest []byte, observe func(int32, protocol.Packet)) (playSession, int32) {
	t.Helper()
	conn, pr, pw := loginStart(t, addr, name)
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(90 * time.Second))
	client := playSession{conn: conn, pr: pr, pw: pw}
	readLoginSuccess(t, pr, pw, name)
	appearanceWrite(t, client, server.IDLoginAcknowledged, nil)
	appearanceWrite(t, client, server.IDConfigClientInformation, older)
	scanConfigForKnownPacks(t, name, pr)
	appearanceWrite(t, client, server.IDConfigKnownPacks, []byte{0})
	for {
		p, err := pr.ReadPacket()
		if err != nil {
			t.Fatal(err)
		}
		if p.ID == server.IDConfigFinish {
			break
		}
		if p.ID == server.IDConfigDisconnect {
			t.Fatal("configuration disconnect")
		}
		if p.ID == server.IDConfigKeepAliveCB {
			appearanceWrite(t, client, server.IDConfigKeepAliveSB, p.Data)
		}
	}
	if latest != nil {
		appearanceWrite(t, client, server.IDConfigClientInformation, latest)
	}
	appearanceWrite(t, client, server.IDConfigFinishAck, nil)
	var id int32
	appearanceReadUntil(t, client, func(p protocol.Packet) bool {
		if p.ID == server.IDPlayJoinGame {
			var err error
			id, err = protocol.NewPacketReader(p.Data).Int()
			if err != nil || id == 0 {
				t.Fatalf("Join Game ID %d: %v", id, err)
			}
		}
		if observe != nil {
			observe(id, p)
		}
		if p.ID == server.IDPlayUpdateAttributes {
			eid, err := protocol.NewPacketReader(p.Data).VarInt()
			return err == nil && id != 0 && eid == id
		}
		return false
	})
	appearanceWrite(t, client, server.IDPlayPlayerLoadedSB, nil)
	return client, id
}

func appearanceFence(t *testing.T, client playSession, marker string, observe func(protocol.Packet)) {
	t.Helper()
	sendCommand(t, client.pw, "tellraw @s "+fmt.Sprintf("%q", marker))
	appearanceReadUntil(t, client, func(p protocol.Packet) bool {
		if observe != nil {
			observe(p)
		}
		return p.ID == server.IDPlaySystemChatCB && chatTextBlackbox(t, p.Data) == marker
	})
}

func appearanceWaitFrames(t *testing.T, client playSession, marker string, observe func(protocol.Packet)) {
	t.Helper()
	capture := func(end string) []string {
		var lines []string
		appearanceReadUntil(t, client, func(p protocol.Packet) bool {
			observe(p)
			if p.ID != 0x21 { // Disguised Chat from /say.
				return false
			}
			lines = append(lines, fmt.Sprintf("%#x:%s", p.ID, p.Data))
			return structureSaidBB(lines[len(lines)-1:], end)
		})
		return lines
	}
	waitPlayerTicksBB(t, client.pw, capture, marker, 2)
}

func TestConfigurationPlayerAppearanceParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{
		"ops.json": opsJSONFor(appearanceActor, appearanceObserver),
	}, func(s *server.Server) { s.ViewDistance, s.SimulationDistance = 2, 2 })
	defer tg.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			observer, _ := appearanceJoin(t, target.addr, appearanceObserver, appearanceSettings(0, 1), nil, nil)
			appearanceFence(t, observer, "watcher-ready", nil)
			var owner, watched []appearanceFields
			collect := func(entries *[]appearanceFields, id int32, p protocol.Packet) {
				if fields, found := appearanceReadMetadata(t, p, id); found {
					*entries = append(*entries, fields)
				}
			}
			actor, actorID := appearanceJoin(t, target.addr, appearanceActor, appearanceSettings(0x2a, 1), appearanceSettings(0x55, 0), func(id int32, p protocol.Packet) {
				collect(&owner, id, p)
			})
			ownerRead := func(p protocol.Packet) { collect(&owner, actorID, p) }
			observerRead := func(p protocol.Packet) { collect(&watched, actorID, p) }

			paired := false
			appearanceReadUntil(t, observer, func(p protocol.Packet) bool {
				observerRead(p)
				if p.ID == server.IDPlaySpawnEntity {
					id, err := protocol.NewPacketReader(p.Data).VarInt()
					paired = err == nil && id == actorID
				}
				return paired && p.ID == 0
			})
			if !slices.Equal(watched, []appearanceFields{{0, 0x55}}) {
				t.Errorf("pairing metadata = %v, want hand 0 and skin 0x55 inside actor's bundle", watched)
			}
			watched = nil
			setupPlayerTickBarrierBB(t, actor.pw)
			appearanceWaitFrames(t, actor, "modelJoin", ownerRead)
			appearanceFence(t, observer, "watcher-joined", observerRead)
			check := func(phase string, expectedOwner, expectedWatcher []appearanceFields) {
				t.Helper()
				t.Logf("%s actor %d owner=%v watcher=%v", phase, actorID, owner, watched)
				if !slices.Equal(owner, expectedOwner) || !slices.Equal(watched, expectedWatcher) {
					t.Errorf("%s: want owner=%v watcher=%v", phase, expectedOwner, expectedWatcher)
				}
				owner, watched = nil, nil
			}
			t.Logf("late Configuration dirty state actor %d owner=%v watcher=%v", actorID, owner, watched)
			if !slices.Equal(owner, []appearanceFields{{0, 0x55}}) {
				t.Errorf("late Configuration owner=%v, want one hand 0 and skin 0x55 update", owner)
			}
			for _, observed := range watched {
				if observed != (appearanceFields{0, 0x55}) {
					t.Errorf("late Configuration watcher saw %v after pairing", observed)
				}
			}
			owner, watched = nil, nil
			for _, sample := range []struct {
				label string
				skin  byte
				hand  int32
				want  []appearanceFields
			}{
				{"update", 0x33, 1, []appearanceFields{{1, 0x33}}},
				{"repeat", 0x33, 1, nil},
				{"clear", 0, 1, []appearanceFields{{-1, 0}}},
			} {
				appearanceWrite(t, actor, server.IDPlayClientInfoSB, appearanceSettings(sample.skin, sample.hand))
				appearanceWaitFrames(t, actor, sample.label, ownerRead)
				appearanceFence(t, observer, "watcher-"+sample.label, observerRead)
				check(sample.label, sample.want, sample.want)
			}
		})
	}
}
