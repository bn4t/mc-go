package server

import (
	"math"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
)

func TestArmorStandPoseValues(t *testing.T) {
	e := &Entity{Type: mustEntityType("armor_stand")}
	input := map[string]any{
		"NoBasePlate": int8(1),
		"Pose": map[string]any{
			"Head":     nbt.List{Elem: nbt.TagFloat, Items: []any{float32(-360), float32(550), float32(-370)}},
			"Body":     nbt.List{Elem: nbt.TagDouble, Items: []any{math.Inf(1), math.NaN(), math.MaxFloat64}},
			"LeftArm":  []int32{-10, 0, -10},
			"RightArm": []int32{1, 2},
			"LeftLeg":  []int64{2, 3, 4, 5},
			"RightLeg": []byte{254, 0, 1},
		},
	}
	armorStandLoadFields(e, input)
	if encodeArmorStandFlags(e) != 8 || !e.MetaDirty || e.standPose == nil {
		t.Fatal("missing stand settings")
	}
	want := standPose{{0, 190, -10}, {}, {-10, 0, -10}, {-15, 0, 10}, {2, 3, 4}, {-2, 0, 1}}
	if *e.standPose != want || !math.Signbit(float64(e.standPose[0][0])) {
		t.Fatalf("loaded %v", *e.standPose)
	}
	m := map[string]any{}
	armorStandSavedFields(e, m)
	saved := m["Pose"].(map[string]any)
	if len(saved) != 3 || m["NoBasePlate"] != int8(1) {
		t.Fatalf("saved %#v", m)
	}
	for _, key := range []string{"Head", "LeftLeg", "RightLeg"} {
		l, ok := saved[key].(nbt.List)
		if !ok || l.Elem != nbt.TagFloat || len(l.Items) != 3 {
			t.Fatalf("%s: %#v", key, saved)
		}
		if key == "Head" && math.Float32bits(l.Items[0].(float32)) != 0 {
			t.Fatal("stored signed zero")
		}
	}
	old := e.standPose
	e.MetaDirty = false
	e.loadStandPose(input["Pose"])
	if e.standPose != old || e.MetaDirty {
		t.Fatal("identical angles marked dirty")
	}
	e.loadStandPose(nil)
	if e.standPose != old || e.MetaDirty {
		t.Fatal("omitted compound cleared the pose")
	}
	e.loadStandPose(map[string]any{})
	if e.standPose != nil || !e.MetaDirty || len(e.standPose.save()) != 0 {
		t.Fatalf("explicit reset: %#v", e.standPose)
	}
	if *old != want {
		t.Fatal("edit mutated the tracker snapshot")
	}
	var b protocol.Buffer
	e.standPose.writeChanges(&b, old)
	if got := b.Bytes(); len(got) != 42 || got[0] != 16 || got[14] != 20 || got[28] != 21 {
		t.Fatalf("reset packet %x", got)
	}
	restored := &Entity{Type: e.Type}
	armorStandLoadFields(restored, m)
	again := map[string]any{}
	armorStandSavedFields(restored, again)
	if !reflect.DeepEqual(m, again) {
		t.Fatalf("reload got %#v want %#v", again, m)
	}
}
