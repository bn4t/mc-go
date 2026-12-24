package blackbox

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type frozenMountSpawn struct {
	eid, typ int32
	uuid     [16]byte
	x, y, z  float64
}

type frozenMountTrace struct {
	t                        *testing.T
	phase                    string
	fresh                    []frozenMountSpawn
	rootPos                  [3]float64
	rootMoves, rootPeriodics int
	wire                     map[string][]string
	ageMetadata              map[string][]bool
	watch                    map[int32]string
	links                    map[int32][]int32
}

func newFrozenMountTrace(t *testing.T) *frozenMountTrace {
	return &frozenMountTrace{t: t, phase: "setup", wire: map[string][]string{}, ageMetadata: map[string][]bool{}, watch: map[int32]string{}, links: map[int32][]int32{}}
}

func (v *frozenMountTrace) fold(lines []string) []string {
	t, phase := v.t, v.phase
	for _, line := range lines {
		prefix, raw, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		id, err := strconv.ParseInt(prefix, 0, 32)
		if err != nil {
			continue
		}
		r := protocol.NewPacketReader([]byte(raw))
		switch int32(id) {
		case server.IDPlaySpawnEntity:
			var sp frozenMountSpawn
			var b, c, d, e, f error
			sp.eid, err = r.VarInt()
			sp.uuid, b = r.UUID()
			sp.typ, c = r.VarInt()
			sp.x, d = r.Double()
			sp.y, e = r.Double()
			sp.z, f = r.Double()
			if err != nil || b != nil || c != nil || d != nil || e != nil || f != nil {
				t.Fatal("invalid spawn prefix")
			}
			v.fresh = append(v.fresh, sp)
			if phase == "babyAgeTransition" && sp.typ == mustEType(t, "cow") {
				v.watch[sp.eid] = "Baby"
			}
		case server.LatestVersion().IDs.PlayMoveEntityPos, server.LatestVersion().IDs.PlayMoveEntityPosRot:
			e, a := r.VarInt()
			x, b := r.Short()
			y, c := r.Short()
			z, d := r.Short()
			if a != nil || b != nil || c != nil || d != nil {
				t.Fatalf("malformed movement packet %#x in %s", id, phase)
			}
			if v.watch[e] != "" {
				v.wire[phase] = append(v.wire[phase], fmt.Sprintf("%s move %d %d %d", v.watch[e], x, y, z))
				if v.watch[e] == "Root" {
					if x == 0 && y == 0 && z == 0 {
						v.rootPeriodics++
					} else {
						if (phase != "scaleCommand" && phase != "directScale") || x != 0 || y != -2432 || z != 0 {
							t.Errorf("%s unexpected root delta %d %d %d", phase, x, y, z)
						}
						v.rootMoves++
						v.rootPos[0] += float64(x) / 4096
						v.rootPos[1] += float64(y) / 4096
						v.rootPos[2] += float64(z) / 4096
					}
				}
			}
		case server.LatestVersion().IDs.PlayEntityTeleportCB:
			e, a := r.VarInt()
			x, b := r.Double()
			y, c := r.Double()
			z, d := r.Double()
			if a != nil || b != nil || c != nil || d != nil {
				t.Fatalf("malformed movement packet %#x in %s", id, phase)
			}
			if v.watch[e] != "" {
				v.wire[phase] = append(v.wire[phase], fmt.Sprintf("%s absolute %.12f %.12f %.12f", v.watch[e], x, y, z))
				if v.watch[e] == "Root" {
					// A camel sends 19 periodic moves at 60-frame intervals.
					// After 400 tracker updates a stationary camel can send
					// an absolute refresh. The cadence test pins its exact grid.
					// A refresh cannot replace the scale delta or change the pose.
					if pos := [3]float64{x, y, z}; pos != v.rootPos || v.rootPeriodics < 19 || r.Remaining() != 33 {
						t.Errorf("%s root refresh %v after %d periodic moves, last position %v, tail %d", phase, pos, v.rootPeriodics, v.rootPos, r.Remaining())
					}
					v.rootPeriodics = 0
				}
			}
		case server.IDPlayRemoveEntity:
			n, err := r.VarInt()
			if err == nil && n >= 0 && n <= 4096 {
				for i := int32(0); i < n; i++ {
					eid, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if v.watch[eid] != "" {
						t.Logf("TRACK_REMOVE phase%s id%d %s", phase, eid, v.watch[eid])
					}
				}
			}
		case server.IDPlayEntityMetadata:
			eid, entries := fwDecodeMeta([]byte(raw))
			if v.watch[eid] == "Baby" {
				for _, entry := range entries {
					if entry.idx == 16 && entry.typ == 8 {
						v.ageMetadata[phase] = append(v.ageMetadata[phase], entry.b)
					}
				}
			}
		case server.LatestVersion().IDs.PlaySetPassengers:
			e, a := r.VarInt()
			n, b := r.VarInt()
			if a != nil || b != nil || n < 0 || n > 16 {
				t.Fatal("bad passengers")
			}
			row := make([]int32, n)
			for i := range row {
				row[i], err = r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
			}
			if r.Remaining() != 0 {
				t.Fatalf("trailing passenger data for %d: %d bytes", e, r.Remaining())
			}
			v.links[e] = row
		}
	}
	return lines
}

func (v *frozenMountTrace) observeSummon(e frozenMountSpawn, tag string) {
	v.watch[e.eid] = tag
	if tag == "Root" {
		v.rootPos = [3]float64{e.x, e.y, e.z}
		if v.rootPos != [3]float64{.5, 162, .5} {
			v.t.Fatalf("root spawn %v", v.rootPos)
		}
	}
}

func (v *frozenMountTrace) checkRoot(addr string) {
	v.t.Helper()
	v.t.Logf("%s wire %v", addr, v.wire)
	if v.rootMoves != 1 || v.rootPos != [3]float64{.5, 161.40625, .5} {
		v.t.Errorf("root callback count %d, position %v", v.rootMoves, v.rootPos)
	}
}

type frozenMountSnapshot struct {
	nums      map[string]float64
	positions map[string][3]float64
}

func readFrozenMountSnapshot(t *testing.T, cmd func(string) []string, label string, extra ...string) frozenMountSnapshot {
	t.Helper()
	lines := cmd("function fm:snapshot")
	if !structureSaidBB(lines, "FM_SNAPSHOT") {
		t.Fatal("snapshot receipt absent")
	}
	out := frozenMountSnapshot{map[string]float64{}, map[string][3]float64{}}
	fields := []string{"observer", "playerA", "playerB", "world", "RootWide", "ChildWide", "FreeWide"}
	keys := append([]string{"Age", "Fire", "PortalCooldown", "Scale", "Pos", "Live"}, extra...)
	for _, tag := range []string{"Root", "Child", "Free", "NPCRoot", "NPCChild"} {
		for _, f := range keys {
			fields = append(fields, tag+f)
		}
	}

	// Read the whole function result before the next window.
	// Dozens of independent round trips can outlast a living timer.
	var values map[string]any
	for _, line := range cmd("data get storage fm:probe") {
		if !strings.Contains(line, "data.storage.query") {
			continue
		}
		v, ok := parseSNBT(line)
		if !ok || values != nil {
			t.Fatalf("%s invalid storage snapshot %q", label, chatTextPieces(line))
		}
		values, _ = v.(map[string]any)
	}
	for _, field := range fields {
		value, ok := values[field]
		if !ok {
			t.Fatalf("%s snapshot %s absent, got %v", label, field, values)
		}
		if strings.HasSuffix(field, "Pos") || strings.HasSuffix(field, "Live") {
			row, yes := value.([]any)
			if !yes || len(row) != 3 {
				t.Fatalf("missing position %s %v", field, value)
			}
			var pos [3]float64
			for i := range pos {
				n, ok := hrNum(row[i])
				if !ok {
					t.Fatal("bad coordinate", field, row[i])
				}
				pos[i] = n
			}
			out.positions[field] = pos
		} else {
			n, ok := hrNum(value)
			if !ok || n < 0 {
				t.Fatal("bad scalar", field, value)
			}
			out.nums[field] = n
		}
	}
	return out
}

// Vehicle-driven movement does not seed the generic sink's cached teleport
// coordinates. This observer acknowledges teleports without inventing a
// client movement echo from a packet-relative coordinate.
func fmConfirmOnlySink(pr *protocol.Reader, pw *protocol.Writer) *chatSink {
	s := &chatSink{ids: map[int32]int{}, cap: 4096}
	go func() {
		for {
			p, err := pr.ReadPacket()
			if err != nil {
				s.mu.Lock()
				s.err = err
				s.mu.Unlock()
				return
			}
			s.mu.Lock()
			s.total++
			s.ids[p.ID]++
			if len(p.Data) < s.cap || p.ID == server.IDPlaySystemChatCB {
				s.chat = append(s.chat, fmt.Sprintf("%#x:%s", p.ID, string(p.Data)))
			}
			s.mu.Unlock()
			switch p.ID {
			case server.IDPlayKeepAliveCB:
				err = pw.WritePacket(server.IDPlayKeepAliveSB, p.Data)
			case server.IDPlayChunkBatchDone:
				err = ackChunkBatch(pw)
			case server.IDPlaySyncPos:
				r := protocol.NewPacketReader(p.Data)
				var id int32
				id, err = r.VarInt()
				if err == nil {
					var b protocol.Buffer
					b.VarInt(id)
					err = pw.WritePacket(server.IDPlayTeleportConfirmSB, b.Bytes())
				}
			}
			if err != nil {
				s.mu.Lock()
				s.err = err
				s.mu.Unlock()
				return
			}
		}
	}()
	return s
}
