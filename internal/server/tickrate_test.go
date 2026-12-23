package server

import (
	"strings"
	"testing"
)

func TestTickRateGrammarAndPrecision(t *testing.T) {
	s := New("unused")
	s.SetTickRate(17.25)
	s.SetFrozen(true)
	for _, tc := range []struct {
		arg, key      string
		token, offset int
	}{
		{"NaN", "parsing.float.expected", 2, 0},
		{"Infinity", "parsing.float.expected", 2, 0},
		{"+20", "parsing.float.expected", 2, 0},
		{"1.2.3", "parsing.float.invalid", 2, 0},
		{"1e2", "command.expected.separator", 2, 1},
		{"10.75t extra", "command.expected.separator", 2, 5},
		{"0.99f", "argument.float.low", 2, 0},
		{"10000.001", "argument.float.big", 2, 0},
		{"3 extra", "command.unknown.argument", 3, 0},
	} {
		r := runTestTickCommand(s, strings.Fields("rate "+tc.arg))
		if r.fail == nil || r.fail.token != tc.token || r.fail.off != tc.offset || len(r.comp.extra) != 1 || r.comp.extra[0].translate != tc.key || s.clock.tickRate() != 17.25 || !s.clock.isFrozen() {
			t.Fatalf("%q: error %+v, clock %+v", tc.arg, r.fail, s.clock.status())
		}
	}
	for _, tc := range []struct {
		arg     string
		rate    float32
		display string
	}{
		{"0.99999999", 1, "1.0"},
		{"10000.0001", 10000, "10000.0"},
		{"17.25", 17.25, "17.3"},
		{"19.65", 19.65, "19.6"},
		{"19.85", 19.85, "19.9"},
	} {
		r := s.runTickOwned("", []string{"rate", tc.arg})
		rate := s.clock.tickRate()
		if rate != float64(tc.rate) || formatRate(rate) != tc.display || r.fail != nil || !r.hasResult || r.result != int(tc.rate) {
			t.Errorf("%s: rate %v, display %s, result %d", tc.arg, rate, formatRate(rate), r.result)
		}
	}
}

func TestTickCommandResultAndFeedback(t *testing.T) {
	s := New("unused")
	for _, tc := range []struct {
		cmd     string
		result  int
		refusal bool
	}{
		{"rate 23.75", 23, false},
		{"query", 23, false},
		{"step 5", 1, true},
		{"step stop", 0, true},
		{"sprint stop", 0, true},
		{"freeze", 1, false},
		{"unfreeze", 0, false},
	} {
		r := runTestTickCommand(s, strings.Fields(tc.cmd))
		if r.fail != nil || !r.hasResult || r.result != tc.result || r.outcome != commandSucceeded || r.comp.commandFailure || (r.comp.color == "red") != tc.refusal {
			t.Errorf("%s: result %d, outcome %d, color %s", tc.cmd, r.result, r.outcome, r.comp.color)
		}
	}
}

func runTestTickCommand(s *Server, args []string) reply {
	var result reply
	s.simulationAction(func() { result = s.runTickOwned("", args) })
	return result
}
