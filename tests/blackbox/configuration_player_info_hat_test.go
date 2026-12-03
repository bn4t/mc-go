package blackbox

import (
	"bytes"
	"fmt"
	"math"
	"slices"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type tabHatTrace struct {
	initial []bool
	updates []bool
}

func (trace *tabHatTrace) observe(t *testing.T, p protocol.Packet, actor [16]byte) {
	t.Helper()
	actions, rows := readTabListRows(t, p)
	if actions != tabListFull && actions != tabListUpdateHat {
		return
	}
	for _, row := range rows {
		if row.uuid != actor {
			continue
		}
		if actions == tabListFull {
			trace.initial = append(trace.initial, row.hat)
		} else {
			trace.updates = append(trace.updates, row.hat)
		}
	}
}

const (
	tabListFull          = 0xff
	tabListUpdateHat     = 0x80
	tabListUpdateLatency = 0x10
)

type tabListRow struct {
	uuid    [16]byte
	name    string
	mode    int32
	latency int32
	hat     bool
}

func readTabListRows(t *testing.T, p protocol.Packet) (byte, []tabListRow) {
	t.Helper()
	if p.ID != server.IDPlayPlayerInfoUpdate {
		return 0, nil
	}
	r := bytes.NewReader(p.Data)
	actions, err := r.ReadByte()
	if err != nil {
		t.Fatal(err)
	}
	if actions != tabListFull && actions != tabListUpdateHat && actions != tabListUpdateLatency {
		return actions, nil
	}
	readVarInt := func() int32 {
		t.Helper()
		n, err := protocol.ReadVarInt(r)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	readText := func() string {
		t.Helper()
		name, err := protocol.ReadString(r)
		if err != nil {
			t.Fatal(err)
		}
		return name
	}
	readBool := func() bool {
		t.Helper()
		b, err := r.ReadByte()
		if err != nil || b > 1 {
			t.Fatalf("invalid Player Info boolean %d: %v", b, err)
		}
		return b != 0
	}
	count := readVarInt()
	if count < 0 || int64(count)*17 > int64(r.Len()) || actions == tabListUpdateHat && count != 1 {
		t.Fatalf("invalid Player Info row count %d for actions %#x", count, actions)
	}
	rows := make([]tabListRow, 0, count)
	for range count {
		uuid, err := protocol.ReadUUID(r)
		if err != nil {
			t.Fatal(err)
		}
		row := tabListRow{uuid: uuid}
		if actions == tabListFull {
			row.name = readText()
			properties := readVarInt()
			if properties < 0 || int64(properties)*3 > int64(r.Len()) {
				t.Fatalf("invalid Player Info property count %d", properties)
			}
			for range properties {
				readText() // name
				readText() // value
				if readBool() {
					readText() // signature
				}
			}
			if readBool() {
				t.Fatal("unexpected chat key data for the offline fixture")
			}
			row.mode = readVarInt()
			readBool() // listed
			row.latency = readVarInt()
			if readBool() {
				if _, err := nbt.ReadUnnamed(r); err != nil {
					t.Fatalf("invalid display-name component: %v", err)
				}
			}
			readVarInt() // list priority
		}
		if actions == tabListUpdateLatency {
			row.latency = readVarInt()
		} else {
			row.hat = readBool()
		}
		rows = append(rows, row)
	}
	if r.Len() != 0 {
		t.Fatalf("Player Info actions %#x has %d trailing bytes", actions, r.Len())
	}
	return actions, rows
}

func tabHatAbsoluteX(t *testing.T, p protocol.Packet) float64 {
	t.Helper()
	r := protocol.NewPacketReader(p.Data)
	if _, err := r.VarInt(); err != nil {
		t.Fatal(err)
	}
	var positionAndVelocity [6]float64
	for i := range positionAndVelocity {
		value, err := r.Double()
		if err != nil {
			t.Fatal(err)
		}
		positionAndVelocity[i] = value
	}
	for range 2 {
		if _, err := r.Float(); err != nil {
			t.Fatal(err)
		}
	}
	flags, err := r.Int()
	if err != nil || r.Remaining() != 0 || flags&1 != 0 {
		t.Fatalf("expected a Sync Position with absolute X, got %x", p.Data)
	}
	return positionAndVelocity[0]
}

func TestConfigurationPlayerInfoHatParity(t *testing.T) {
	const actorName, observerName = "HatActor", "HatWatcher"
	const observerX = 512.5
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{
		"ops.json": opsJSONFor(actorName, observerName),
	}, func(s *server.Server) {
		s.ViewDistance, s.SimulationDistance = 2, 2
	})
	defer targets.cleanup()

	actorUUID := offlineUUIDBlackbox(actorName)
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			observer, _ := appearanceJoin(t, target.addr, observerName, appearanceSettings(0, 1), nil, nil)
			sendCommand(t, observer.pw, fmt.Sprintf("tp @s %g -60 0.5", observerX))
			appearanceReadUntil(t, observer, func(p protocol.Packet) bool {
				return p.ID == server.IDPlaySyncPos && tabHatAbsoluteX(t, p) == observerX
			})
			appearanceFence(t, observer, "hat-observer-staged", nil)

			var ownerTrace, observerTrace tabHatTrace
			ownerObserve := func(p protocol.Packet) { ownerTrace.observe(t, p, actorUUID) }
			observerObserve := func(p protocol.Packet) { observerTrace.observe(t, p, actorUUID) }
			var actorX float64
			haveActorX := false
			actor, actorID := appearanceJoin(t, target.addr, actorName, appearanceSettings(0x01, 1), appearanceSettings(0x41, 1), func(_ int32, p protocol.Packet) {
				ownerObserve(p)
				if p.ID == server.IDPlaySyncPos {
					actorX = tabHatAbsoluteX(t, p)
					haveActorX = true
				}
			})
			if !haveActorX || math.Abs(observerX-actorX) < 256 {
				t.Fatalf("expected separated actor and observer, got actor=%g present=%t observer=%g", actorX, haveActorX, observerX)
			}
			appearanceFence(t, actor, "hat-owner-joined", ownerObserve)
			appearanceFence(t, observer, "hat-observer-joined", observerObserve)
			t.Logf("late Configuration full rows owner=%v observer=%v (distance %g)", ownerTrace.initial, observerTrace.initial, math.Abs(observerX-actorX))
			if !slices.Equal(ownerTrace.initial, []bool{true}) || !slices.Equal(observerTrace.initial, []bool{true}) {
				t.Errorf("late Configuration should list the actor with its hat visible")
			}
			ownerTrace, observerTrace = tabHatTrace{}, tabHatTrace{}

			for _, step := range []struct {
				name string
				skin byte
				want []bool
			}{
				{"hide", 0x01, []bool{false}},
				{"change-other-part", 0x02, nil},
				{"show", 0x42, []bool{true}},
			} {
				appearanceWrite(t, actor, server.IDPlayClientInfoSB, appearanceSettings(step.skin, 1))
				// The skin metadata proves application of the same settings
				// packet before checking the tab stream.
				appearanceReadUntil(t, actor, func(p protocol.Packet) bool {
					ownerObserve(p)
					fields, found := appearanceReadMetadata(t, p, actorID)
					return found && fields.skin == int32(step.skin)
				})
				appearanceFence(t, actor, "hat-owner-"+step.name, ownerObserve)
				appearanceFence(t, observer, "hat-observer-"+step.name, observerObserve)
				t.Logf("%s hat updates owner=%v observer=%v", step.name, ownerTrace.updates, observerTrace.updates)
				if !slices.Equal(ownerTrace.updates, step.want) || !slices.Equal(observerTrace.updates, step.want) ||
					len(ownerTrace.initial)+len(observerTrace.initial) != 0 {
					t.Errorf("%s expected updates %v to both recipients and no full rows", step.name, step.want)
				}
				ownerTrace, observerTrace = tabHatTrace{}, tabHatTrace{}
			}
		})
	}
}
