package server

import "testing"

func TestEmptyScoreboardFeeds(t *testing.T) {
	s := simulationTestServer(t)
	q := &Session{server: s, health: 20}
	q.setName("Track")
	s.sessions.Store(int32(1), q)
	defer s.sessions.Delete(int32(1))
	id, ok := CustomStatID("play_time")
	if !ok {
		t.Fatal("missing play_time")
	}
	key := statKey{statCustom, id}
	s.criteriaFeed(q, "health", "air", "food", "armor")
	q.awardStat(statCustom, id, 100)
	if q.stats.counts[key] != 100 || !q.stats.dirty[key] || len(q.criteriaLast) != 0 {
		t.Fatal("stat store or empty board")
	}
	command := func(args ...string) {
		t.Helper()
		out := s.runScoreboard("RCON", args)
		if out.outcome != commandSucceeded || out.fail != nil {
			t.Fatalf("%v: %v", args, out)
		}
	}
	check := func(name string, want int32, exists bool) {
		t.Helper()
		s.board.mu.Lock()
		defer s.board.mu.Unlock()
		v := s.board.scores["Track"][name]
		if (v != nil) != exists || v != nil && v.value != want {
			t.Fatalf("%s score %+v want %d present %t", name, v, want, exists)
		}
	}
	command("objectives", "add", "hp", "health")
	command("objectives", "add", "clock", statCriteriaName(statCustom, id))
	s.criteriaFeed(q, "health")
	check("hp", 0, false)
	check("clock", 0, false)
	q.health = 18
	s.criteriaFeed(q, "health")
	check("hp", 18, true)
	q.awardStat(statCustom, id, 7)
	check("clock", 7, true)
	if q.stats.counts[key] != 107 {
		t.Fatal("lost prior awards")
	}
	s.resetStatCriteria(q, statCustom, id)
	check("clock", 0, true)
	command("objectives", "remove", "clock")
	command("objectives", "remove", "hp")
	q.health = 15
	s.criteriaFeed(q, "health")
	q.awardStat(statCustom, id, 13)
	if q.stats.counts[key] != 120 || s.board.hasObjectives() {
		t.Fatal("post-removal")
	}
	command("objectives", "add", "hp", "health")
	s.criteriaFeed(q, "health")
	check("hp", 0, false)
	q.health = 18
	s.criteriaFeed(q, "health")
	check("hp", 18, true)
}
