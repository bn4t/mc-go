package server

import "testing"

func TestLlamaFirstHurtRetaliation(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	player := entityViewer(t, s, 776, "FirstHurt")
	attacker := player.entityID.Load()
	for _, kind := range []string{"llama", "trader_llama"} {
		for _, tc := range []struct {
			name               string
			age                int32
			noAI, owned, armed bool
		}{
			{"just summoned", 0, false, false, false},
			{"one tick", 1, false, false, true},
			{"older", 10, false, false, true},
			{"no AI", 10, true, false, false},
			{"owner", 10, false, true, false},
		} {
			t.Run(kind+"/"+tc.name, func(t *testing.T) {
				e, ok := s.summonMobRawSpawn(s.dims[dimOverworld], kind, .5, -60, 3.5, false, false)
				if !ok {
					t.Fatal("summon failed")
				}
				e.NoAI, e.TickCount = tc.noAI, tc.age
				if tc.owned {
					e.Tamed = true
					e.ownerUUID = player.uuid
				}
				initial := e.Health
				dealt, graced, died := s.damageMob(e, 1, "player_attack", player, &damageInfo{typeName: "player_attack", cause: attacker, direct: attacker})
				if dealt != 1 || graced || died || e.Health != initial-1 || e.LastHurtByPlayerUUID != player.uuid {
					t.Fatalf("punch dealt %g health %g to %g graced %t died %t", dealt, initial, e.Health, graced, died)
				}
				if tc.armed {
					if e.LlamaSpitTicks != 42-((e.ID+tc.age)&1) || e.LlamaSpitTarget != player.uuid {
						t.Fatalf("retaliation %d target %x", e.LlamaSpitTicks, e.LlamaSpitTarget)
					}
				} else if e.LlamaSpitTicks != 0 || e.LlamaSpitTarget != ([16]byte{}) {
					t.Fatalf("armed retaliation at age %d", tc.age)
				}
			})
		}
	}
}
