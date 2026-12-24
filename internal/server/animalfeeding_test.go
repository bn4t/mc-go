package server

import (
	"testing"

	"mc-go/internal/data"
)

func TestFeedingGrowthThresholds(t *testing.T) {
	for remaining, want := range map[int32]int32{
		0: 0, 1: 0, 19: 0, 20: 0, 199: 0, 200: 20, 201: 20, 399: 20, 400: 40,
		9930: 980, 23999: 2380, 24000: 2400,
	} {
		if got := feedingAgeGain(remaining); got != want {
			t.Fatalf("%d ticks left, gained %d, want %d", remaining, got, want)
		}
	}
}

func TestAnimalFeedingTags(t *testing.T) {
	for _, tc := range []struct{ kind, food string }{
		{"armadillo", "spider_eye"}, {"axolotl", "tropical_fish_bucket"}, {"bee", "dandelion"},
		{"chicken", "pitcher_pod"}, {"cow", "wheat"}, {"fox", "glow_berries"},
		{"frog", "slime_ball"}, {"goat", "wheat"}, {"hoglin", "crimson_fungus"},
		{"mooshroom", "wheat"}, {"ocelot", "cod"}, {"panda", "bamboo"},
		{"pig", "beetroot"}, {"rabbit", "golden_carrot"}, {"sheep", "wheat"},
		{"sniffer", "torchflower_seeds"}, {"strider", "warped_fungus"}, {"turtle", "seagrass"}, {"wolf", "rotten_flesh"},
	} {
		foods := animalFood[tc.kind]
		if !foods[tc.food] || foods["stone"] {
			t.Fatalf("%s %s not in %v", tc.kind, tc.food, foods)
		}
		tag := tc.kind + "_food"
		if tc.kind == "mooshroom" {
			tag = "cow_food"
		}
		if len(foods) != len(data.ItemTags[tag]) {
			t.Fatalf("%s has %d foods, want %d", tc.kind, len(foods), len(data.ItemTags[tag]))
		}
		for _, item := range data.ItemTags[tag] {
			if !foods[item] {
				t.Fatalf("%s missing %s", tc.kind, item)
			}
		}
	}
	if animalFood["wolf"]["bone"] || animalFood["goat"]["carrot"] || animalFood["pig"]["wheat"] {
		t.Fatal("unexpected breeding item")
	}
}
