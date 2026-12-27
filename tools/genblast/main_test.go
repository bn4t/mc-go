package main

import (
	"strings"
	"testing"
)

func TestResistanceFacts(t *testing.T) {
	data := "0\tminecraft:air\t0.0\n1\tminecraft:white_wool\t0.8\n"
	names := []string{"white_wool", "air"}
	rows, err := decode([]byte(data), names)
	if err != nil || len(rows) != 2 || rows[0] != (block{"air", 0}) || rows[1] != (block{"white_wool", .8}) {
		t.Fatal(rows, err)
	}
	report := `{"minecraft:block":{"entries":{"minecraft:white_wool":{"protocol_id":1},"minecraft:air":{"protocol_id":0}}}}`
	if err := checkIDs([]byte(report), rows); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		strings.Replace(report, "protocol_id", "id", 1),
		strings.Replace(report, "\":1", "\":2", 1),
		strings.Replace(report, "white_wool", "red_wool", 1),
		"{}",
	} {
		if checkIDs([]byte(bad), rows) == nil {
			t.Errorf("accepted bad registry %s", bad)
		}
	}
	for _, bad := range []string{
		data[:strings.Index(data, "1")], data + data,
		strings.Replace(data, "white_wool", "air", 1),
		strings.Replace(data, "white_wool", "orange_wool", 1),
		strings.Replace(data, "1\t", "2\t", 1),
		strings.Replace(data, "0.8", "-1", 1),
		strings.Replace(data, "0.8", "NaN", 1),
		strings.Replace(data, "0.8", "+Inf", 1),
		strings.Replace(data, "0.8", "1e100", 1),
		strings.Replace(data, "0.8", "0.8\textra", 1),
	} {
		if _, err := decode([]byte(bad), names); err == nil {
			t.Errorf("accepted invalid input %q", bad)
		}
	}
}
