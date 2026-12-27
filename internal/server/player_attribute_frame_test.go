package server

import (
	"encoding/binary"
	"math"
	"testing"

	"mc-go/api/player"
)

func populateAttributeFrame(s *Server, n int) []*Session {
	rows := make([]*Session, n)
	s.players = make(map[player.ID]*playerRecord, n)
	for i := range n {
		var id player.ID
		binary.BigEndian.PutUint64(id[8:], uint64(i+1))
		q := &Session{}
		p := &q.playerRecord
		p.java, p.incarnation, p.core = q, id, s
		p.active.Store(i%11 != 0)
		p.collisionScale = 7
		q.state.Store(StatePlay)
		if i%13 == 0 {
			q.state.Store(StateConfiguration)
		}
		if i%7 == 0 {
			p.java = nil
		}
		q.health = 25
		scale := float64(i%20) + .25
		if i%17 == 0 {
			scale = math.NaN()
		}
		e := s.entities.Spawn(&Entity{
			Type: EntityTypePlayer, Dim: dimOverworld,
			AttrBase: map[string]float64{"scale": scale, "max_health": float64(i%49 + 1)},
			AttrMods: map[string]map[string]attrMod{
				"max_health": {"bonus": {value: 1.75}},
				"scale":      {"multiplier": {op: 2, value: .25}},
			},
		})
		p.entityID.Store(e.ID)
		if i%19 == 0 {
			p.entityID.Store(0)
		}
		rows[i] = q
		s.players[id] = p
	}
	return rows
}

func TestParallelPlayerAttributeFrame(t *testing.T) {
	s := simulationTestServer(t)
	rows := populateAttributeFrame(s, 525)
	for _, workers := range []int{1, 2, 4, 0} {
		s.SimulationWorkers = workers
		for _, q := range rows {
			q.health = 25
			q.healthDirty.Store(false)
			q.collisionScale = 7
		}
		s.simulationAction(s.refreshPlayerAttributesOwned)
		for i, q := range rows {
			p := &q.playerRecord
			health, scale := float32(25), float32(7)
			if p.active.Load() && (p.java == nil || q.gameplayTickReady()) {
				scale = s.playerEffectiveScale(p)
				if p.java != nil {
					health = min(health, s.playerMaxHealth(p))
				}
			}
			if q.collisionScale != scale || q.health != health || q.healthDirty.Load() != (health < 25) {
				t.Fatalf("workers %d record %d got scale=%g health=%g dirty=%t, want %g %g %t", workers, i, q.collisionScale, q.health, q.healthDirty.Load(), scale, health, health < 25)
			}
		}
	}
}
func BenchmarkPlayerAttributeFrame(b *testing.B) {
	s := New("unused")
	b.Cleanup(func() {
		for _, d := range s.dims {
			d.w.Stop()
		}
	})
	rows := populateAttributeFrame(s, 1000)
	b.ReportAllocs()
	for b.Loop() {
		for _, q := range rows {
			q.health = 25
		}
		s.refreshPlayerAttributesOwned()
	}
}
