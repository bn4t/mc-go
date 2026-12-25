//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const (
	idleOperator  = "IdleProbeOp"
	idleTransport = "IdleTransport"
	idlePing      = "IdlePing"
	idleCommand   = "IdleCommand"
	idleMovement  = "IdleMovement"
)

func TestJavaPlayerIdleTimeoutParity(t *testing.T) {
	runJavaIdleProbe(t, checkIdlePolicy)
}

func runJavaIdleProbe(t *testing.T, probe func(*testing.T, string, string)) {
	t.Helper()
	runJavaIdleProbeLimit(t, 8, probe)
}

func runJavaIdleProbeLimit(t *testing.T, limit int, probe func(*testing.T, string, string)) {
	t.Helper()
	props := map[string]string{
		"player-idle-timeout": "1", "view-distance": "2", "simulation-distance": "2",
		"max-players": strconv.Itoa(limit), "network-compression-threshold": "-1", "gamemode": "survival",
	}
	files := map[string]string{"ops.json": opsJSONFor(idleOperator)}
	port := func(t *testing.T) int {
		t.Helper()
		p, ok := freePort()
		if !ok {
			t.Skip("loopback binds blocked in this environment")
		}
		return p
	}
	t.Run("official", func(t *testing.T) {
		jar := blackboxJar(t)
		dir := t.TempDir()
		addr, _ := startVanillaInDir(t, jar, port(t), props, files, dir)
		probe(t, addr, filepath.Join(dir, "server.properties"))
	})
	t.Run("mc-go", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "server.properties")
		config := "online-mode=false\nlevel-type=minecraft:flat\nlevel-seed=1\n"
		for _, key := range []string{"player-idle-timeout", "view-distance", "simulation-distance", "max-players", "network-compression-threshold", "gamemode"} {
			config += key + "=" + props[key] + "\n"
		}
		if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "ops.json"), []byte(files["ops.json"]), 0o600); err != nil {
			t.Fatal(err)
		}
		loaded, err := server.LoadServerProperties(path)
		if err != nil {
			t.Fatal(err)
		}
		addr := startMcGoCfg(t, port(t), func(s *server.Server) {
			if err := s.ApplyProperties(loaded, dir, map[string]bool{"server-port": true, "level-name": true}); err != nil {
				t.Fatal(err)
			}
			s.ServerDir, s.OpsRequired = dir, true
			if err := s.LoadAdminFiles(); err != nil {
				t.Fatal(err)
			}
		})
		probe(t, addr, path)
	})
}

type idleProbePeer struct {
	client                *conformance.PlayClient
	packets               chan conformance.Packet
	done                  chan struct{}
	keepalives            atomic.Int32
	pongs                 int
	lastPong              []byte
	disconnect, following conformance.Packet
	err                   error
}

func idleProbeOpen(t *testing.T, ctx context.Context, addr, name string) *idleProbePeer {
	t.Helper()
	c := compactSaveOpen(t, ctx, addr, 776, name)
	mixedSend(t, c, server.IDPlayClientInfoSB, appearanceSettings(0x7f, 1))
	peer := &idleProbePeer{client: c, packets: make(chan conformance.Packet, 64), done: make(chan struct{})}
	go func() {
		defer close(peer.done)
		for {
			p, err := c.ReadPacket(ctx)
			if err != nil {
				peer.err = err
				return
			}
			switch p.ID {
			case server.IDPlayKeepAliveCB:
				peer.keepalives.Add(1) // PlayClient already echoed its validated long.
			case server.IDPlaySystemChatCB, server.IDPlayPongResponseCB, server.IDPlayPlayerChatCB:
				select {
				case peer.packets <- p:
				case <-ctx.Done():
					peer.err = ctx.Err()
					return
				}
			case server.IDPlayDisconnect:
				peer.disconnect = p
				closeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
				peer.following, peer.err = c.ReadPacket(closeCtx)
				cancel()
				return
			}
		}
	}()
	t.Logf("%s entered Play as entity %d", name, c.EntityID)
	return peer
}

func (peer *idleProbePeer) connected() bool {
	select {
	case <-peer.done:
		return false
	default:
		return true
	}
}

func (peer *idleProbePeer) read(t *testing.T, allowClosed bool, match func(conformance.Packet) bool) bool {
	t.Helper()
	deadline := time.NewTimer(6 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case p := <-peer.packets:
			if match(p) {
				return true
			}
		case <-peer.done:
			if !allowClosed {
				t.Fatalf("%s closed while awaiting control reply: %v", peer.client.Username(), peer.err)
			}
			return false
		case <-deadline.C:
			t.Fatalf("%s no matching control reply while still connected", peer.client.Username())
		}
	}
}

func (peer *idleProbePeer) ping(t *testing.T, nonce int64) {
	t.Helper()
	if !peer.connected() {
		return
	}
	var body protocol.Buffer
	body.Long(nonce)
	if err := peer.client.SendPacket(server.IDPlayPingRequestSB, body.Bytes()); err != nil {
		select {
		case <-peer.done:
			return
		case <-time.After(time.Second):
			t.Fatalf("%s sending Play Ping: %v", peer.client.Username(), err)
		}
	}
	if peer.read(t, true, func(p conformance.Packet) bool {
		return p.ID == server.IDPlayPongResponseCB && bytes.Equal(p.Data, body.Bytes())
	}) {
		peer.pongs++
		peer.lastPong = append(peer.lastPong[:0], body.Bytes()...)
	}
}

func idleProbeCommand(t *testing.T, peer *idleProbePeer, command, translation string) map[string]any {
	t.Helper()
	if err := peer.client.Command(command); err != nil {
		t.Fatal(err)
	}
	var receipt map[string]any
	peer.read(t, false, func(p conformance.Packet) bool {
		if p.ID != server.IDPlaySystemChatCB {
			return false
		}
		component, err := compactSaveComponent(p)
		if err != nil {
			t.Fatal(err)
		}
		if component["translate"] != translation {
			return false
		}
		receipt = component
		return true
	})
	return receipt
}

func idleProbeMove(t *testing.T, mover, op *idleProbePeer) {
	t.Helper()
	var pos [3]float64
	var known [3]bool
	for _, p := range mover.client.InitialPackets() {
		if p.ID == server.IDPlaySyncPos {
			_, next, nextKnown, valid := resolveSinkTeleport(p.Data, pos, known)
			if !valid {
				t.Fatalf("malformed initial mover Sync Position %x", p.Data)
			}
			pos, known = next, nextKnown
		}
	}
	if known != [3]bool{true, true, true} {
		t.Fatal("no absolute initial position for mover")
	}
	target := pos
	target[0] += 0.25
	if err := mover.client.Move(target[0], target[1], target[2], 0, 0, true); err != nil {
		t.Fatal(err)
	}
	query := "data get entity " + mover.client.Username() + " Pos"
	var snbt string
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		receipt := idleProbeCommand(t, op, query, "commands.data.entity.query")
		args := nbtArgs(receipt)
		if len(args) != 2 {
			t.Fatalf("unexpected movement position receipt %#v", receipt)
		}
		snbt = mobKBComponentTextBB(args[1])
		values := strings.Split(strings.Trim(snbt, "[]"), ",")
		if len(values) != 3 {
			t.Fatalf("unexpected position component %q", snbt)
		}
		var observed [3]float64
		for i, value := range values {
			var err error
			observed[i], err = strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(value), "d"), 64)
			if err != nil {
				t.Fatalf("invalid position component %q: %v", snbt, err)
			}
		}
		if math.Abs(observed[0]-target[0]) < .001 && math.Abs(observed[1]-target[1]) < .001 && math.Abs(observed[2]-target[2]) < .001 {
			t.Logf("%s valid movement changed %v to %v, separately queried from the operator", mover.client.Username(), pos, observed)
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("movement target %v had no observed receipt, last position %q", target, snbt)
}

func checkIdlePolicy(t *testing.T, addr, path string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	if got := idleProbeProperty(t, path); got != "1" {
		t.Fatalf("configured player-idle-timeout = %q, want 1", got)
	}
	t.Log("startup server.properties specifies player-idle-timeout=1")
	op := idleProbeOpen(t, ctx, addr, idleOperator)
	transport := idleProbeOpen(t, ctx, addr, idleTransport)
	pinger := idleProbeOpen(t, ctx, addr, idlePing)
	command := idleProbeOpen(t, ctx, addr, idleCommand)
	mover := idleProbeOpen(t, ctx, addr, idleMovement)
	all := []*idleProbePeer{op, transport, pinger, command, mover}
	checkIdleProbeRoster(t, addr, "initial Play", all)

	pingTick := time.NewTicker(10 * time.Second)
	defer pingTick.Stop()
	var nonce int64 = 9600
	doPings := func() {
		for _, peer := range []*idleProbePeer{op, pinger, command, mover} {
			nonce++
			peer.ping(t, nonce)
		}
	}
	doPings()
	pulse := time.NewTimer(28 * time.Second)
	defer pulse.Stop()
	enabled := time.NewTimer(74 * time.Second)
	defer enabled.Stop()
	var lastActivity time.Time
enabledWindow:
	for {
		select {
		case <-pingTick.C:
			doPings()
		case <-pulse.C:
			receipt := idleProbeCommand(t, command, "list", "commands.list.players")
			t.Logf("%s ordinary list command received typed %v", idleCommand, receipt["translate"])
			idleProbeMove(t, mover, op)
			lastActivity = time.Now()
		case <-enabled.C:
			break enabledWindow
		}
	}
	if lastActivity.IsZero() {
		t.Fatal("activity controls did not execute within the enabled window")
	}
	doPings()
	active := []*idleProbePeer{op, command, mover}
	for _, peer := range active {
		checkIdleProbePeer(t, peer, "enabled window", true)
	}
	checkIdleProbePeer(t, transport, "enabled window", false)
	checkIdleProbePeer(t, pinger, "enabled window", false)
	if pinger.pongs == 0 {
		t.Error("idle Play Ping control never received a matching Pong")
	}
	checkIdleProbeRoster(t, addr, "enabled window", active)
	receipt := idleProbeCommand(t, op, "setidletimeout 0", "commands.setidletimeout.success.disabled")
	if value := idleProbeProperty(t, path); value != "0" {
		t.Errorf("live disable received %v with on-disk player-idle-timeout=%s, want 0", receipt["translate"], value)
	} else {
		t.Logf("live disable received %v and persisted player-idle-timeout=0", receipt["translate"])
	}

	disabled := time.NewTimer(time.Until(lastActivity.Add(70 * time.Second)))
	defer disabled.Stop()
disabledWindow:
	for {
		select {
		case <-pingTick.C:
			doPings()
		case <-disabled.C:
			break disabledWindow
		}
	}
	doPings()
	for _, peer := range active {
		checkIdleProbePeer(t, peer, "disabled window after more than one minute since activity pulse", true)
	}
	checkIdleProbeRoster(t, addr, "disabled window", active)
	if value := idleProbeProperty(t, path); value != "0" {
		t.Errorf("final on-disk player-idle-timeout=%s, want 0", value)
	}
}

func checkIdleProbeRoster(t *testing.T, addr, phase string, peers []*idleProbePeer) {
	t.Helper()
	var rows []statusSampleJSON
	for _, peer := range peers {
		rows = append(rows, offlineStatusSample(peer.client.Username()))
	}
	checkReentryStatus(t, addr, phase, rows...)
}

func checkIdleProbePeer(t *testing.T, peer *idleProbePeer, phase string, wantConnected bool) {
	t.Helper()
	name := peer.client.Username()
	keepalives := peer.keepalives.Load()
	if keepalives == 0 {
		t.Errorf("%s %s never echoed a Keep Alive", phase, name)
	}
	connected := peer.connected()
	if connected != wantConnected {
		t.Errorf("%s %s connected=%v want %v", phase, name, connected, wantConnected)
	}
	if connected {
		t.Logf("%s %s still in Play, %d keepalives echoed, %d matching Pongs, last Pong %x", phase, name, keepalives, peer.pongs, peer.lastPong)
		return
	}
	r := bytes.NewReader(peer.disconnect.Data)
	reason, err := nbt.ReadUnnamed(r)
	component, ok := reason.(map[string]any)
	if peer.disconnect.ID != server.IDPlayDisconnect || err != nil || r.Len() != 0 ||
		!ok || len(component) != 1 || component["translate"] != "multiplayer.disconnect.idling" {
		t.Errorf("%s %s wanted the typed idle Play Disconnect, got %#x %#v raw %x, error %v", phase, name, peer.disconnect.ID, reason, peer.disconnect.Data, peer.err)
		return
	}
	if !errors.Is(peer.err, io.EOF) && !errors.Is(peer.err, syscall.ECONNRESET) {
		t.Errorf("%s %s Disconnect followed by packet %#x and error %v, want EOF or connection reset", phase, name, peer.following.ID, peer.err)
	}
	t.Logf("%s %s Play Disconnect %#x reason %#v raw %x closure %v after %d keepalive echoes, %d matching Pongs, last Pong %x",
		phase, name, peer.disconnect.ID, reason, peer.disconnect.Data, peer.err, keepalives, peer.pongs, peer.lastPong)
}

func idleProbeProperty(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "player-idle-timeout="); ok {
			return value
		}
	}
	t.Fatalf("player-idle-timeout missing from %s", filepath.Base(path))
	return ""
}
