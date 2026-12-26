package server

import "testing"

// A disabled hit must not take up the invulnerability window. A smaller
// hit on the very same frame can still hurt after the rule is restored.
func TestPlayerDamageRuleHurtWindow(t *testing.T) {
	for _, tc := range []struct {
		rule   string
		source damageSource
	}{
		{"fall_damage", srcFall}, {"fire_damage", srcLava}, {"freeze_damage", srcFreeze}, {"drowning_damage", srcDrown},
	} {
		t.Run(tc.rule, func(t *testing.T) {
			s := New("unused")
			s.GameMode = GameModeSurvival
			sess := survivalSession(t, s, "RulePilot")
			set := func(value string) {
				s.rulesMu.Lock()
				s.gameRules["minecraft:"+tc.rule] = value
				s.rulesMu.Unlock()
			}
			set("false")
			if hit := s.damageWith(sess, 19, literal("blocked"), tc.source); hit != 0 || sess.health != 20 || sess.invulnTicks != 0 || sess.lastHurt != 0 || sess.exhaustion != 0 {
				t.Fatalf("suppressed hit %v, health %v, grace %d, last hurt %v, exhaustion %v", hit, sess.health, sess.invulnTicks, sess.lastHurt, sess.exhaustion)
			}
			set("true")
			if hit := s.damageWith(sess, 2, literal("enabled"), tc.source); hit != 2 || sess.health != 18 || sess.invulnTicks != 20 || sess.lastHurt != 2 {
				t.Fatalf("enabled hit %v, health %v, grace %d, last hurt %v", hit, sess.health, sess.invulnTicks, sess.lastHurt)
			}
			set("false")
			s.damageWith(sess, 9, literal("blocked"), tc.source)
			if sess.health != 18 || sess.invulnTicks != 20 || sess.lastHurt != 2 {
				t.Fatalf("suppressed hit overwrote grace %d, health %v, last hurt %v", sess.invulnTicks, sess.health, sess.lastHurt)
			}
		})
	}
}
