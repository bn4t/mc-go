package server

import (
	"testing"

	"mc-go/internal/nbt"
)

func TestTaggedRiderChain(t *testing.T) {
	s := nativeSaveTestServer(t)
	enforceSession(t, s, "P")
	first := s.entities.nextID.Load()
	s.runSummon("P", []string{"cow", "7", "-59", "8", `{UUID:[I;9,8,7,6],NoAI:1b,Passengers:[{id:llama,Tame:1b,ChestedHorse:1b,Strength:8,Variant:2,Temper:13,Owner:[I;9,8,7,6],NoAI:1b,Passengers:[{id:cat,Owner:[I;9,8,7,6],Sitting:1b,CollarColor:3b,NoAI:1b},{id:chicken,IsChickenJockey:1b,EggLayTime:731,Age:-31,ForcedAge:11,Rotation:[44f,55f],Silent:1b,NoGravity:1b}]}]}`})
	root, ok := s.entities.GetPtr(first)
	if !ok || len(root.Passengers) != 1 {
		t.Fatal("missing root or llama")
	}
	llama, ok := s.entities.GetPtr(root.Passengers[0])
	if !ok || llama.Riding != root.ID || len(llama.Passengers) != 2 || llama.Strength != 5 || llama.LlamaVariant != 2 || !llama.Tamed || llama.Temper != 13 {
		t.Fatal("llama fields or seats")
	}
	cat, ok := s.entities.GetPtr(llama.Passengers[0])
	if !ok || cat.Riding != llama.ID || !cat.Sitting || !cat.tamed {
		t.Fatal("cat seat or pose")
	}
	for _, rider := range []*Entity{llama, cat} {
		owner := s.executeRelated(&dataEntity{mob: rider}, "owner")
		if len(owner) != 1 || owner[0].mob != root {
			t.Fatal("owner did not resolve to grandparent or parent")
		}
	}
	chicken, ok := s.entities.GetPtr(llama.Passengers[1])
	if !ok || !chicken.ChickenJockey || chicken.EggLayTime != 731 || chicken.Age != -31 || chicken.ForcedAge != 11 || chicken.Yaw != 0 || chicken.Pitch != 0 || chicken.HeadYaw != 44 || !chicken.NoGravity || !chicken.Silent {
		t.Fatal("nested chicken lost age, timer, orientation or flags")
	}
	child := entitySaveMap(root, s.clock.count, s.entities).m["Passengers"].(nbt.List).Items[0].(map[string]any)
	if child["ChestedHorse"] != int8(1) || child["Strength"] != int32(5) {
		t.Fatal("saved llama fields")
	}
	leaf := child["Passengers"].(nbt.List).Items
	if leaf[0].(map[string]any)["CollarColor"] != int8(3) || leaf[1].(map[string]any)["EggLayTime"] != int32(731) {
		t.Fatal("saved leaf fields")
	}
}
