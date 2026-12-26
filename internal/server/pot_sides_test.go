package server

import (
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestPotSidesTemplates(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	for _, name := range []string{"decorated_pot", "stone"} {
		plain := ItemStack{ID: world.ItemIDs[name], Count: 1}
		for _, tag := range []string{"pot_decorations=[]", "pot_decorations=[brick,brick,brick,brick]", "!pot_decorations", "pot_decorations=[paper]", "pot_decorations=[air,torch]"} {
			for _, inner := range []bool{false, true} {
				input := name + "[" + tag + "]"
				if inner {
					field := "!minecraft:pot_decorations"
					value := "{}"
					if tag[0] != '!' {
						field = "minecraft:pot_decorations"
						value = tag[len("pot_decorations="):]
					}
					input = `chest[container=[{slot:1,item:{id:"` + name + `",components:{"` + field + `":` + value + `}}}]]`
				}
				it, _, ok := s.parseItemStack([]string{input}, 1)
				if !ok {
					t.Fatalf("rejected %s", input)
				}
				selected := it
				if inner {
					selected = it.containedAt(1)
				}
				sides := plainPotSides
				removed := false
				switch tag {
				case "!pot_decorations":
					sides = ""
					removed = inner || name == "decorated_pot"
				case "pot_decorations=[paper]":
					sides = "paper,brick,brick,brick"
				case "pot_decorations=[air,torch]":
					sides = "air,torch,brick,brick"
				default:
					if !inner && name == "decorated_pot" {
						sides = ""
					}
				}
				if selected.PotDeco != sides || selected.PotDecoRemoved != removed {
					t.Fatalf("%s got %q removed=%v", input, selected.PotDeco, selected.PotDecoRemoved)
				}
				if !inner {
					same := sides == "" && !removed
					if samePickItem(plain, it) != same || plain.Stackable(it) != same || jukeboxSameDisc(plain, it) != same {
						t.Fatalf("%s wrong identity", input)
					}
					if itemComponentPresent(it.ID, potComponent, itemComponentsNBT(it)) != (tag[0] != '!') {
						t.Fatalf("%s component presence", input)
					}
				}
				if saved := itemFromNBT(itemNBT(it)); !samePickItem(it, saved) {
					t.Fatalf("native %s got %v want %v", input, itemNBT(saved), itemNBT(it))
				}
				for _, version := range []int32{775, 776} {
					profile, _ := javaProfileFor(version)
					var b protocol.Buffer
					if err := profile.writeSlot(&b, it); err != nil {
						t.Fatal(err)
					}
					for _, framed := range []bool{false, true} {
						raw := b.Bytes()
						if framed {
							raw = untrustedSlotForTest(t, profile, it)
						}
						r := protocol.NewPacketReader(raw)
						got, err := profile.readSlotInput(r, framed)
						if err != nil || r.Remaining() != 0 || !samePickItem(it, got) {
							t.Fatalf("%s v%d framed=%v got %v err=%v", input, version, framed, itemNBT(got), err)
						}
					}
				}
			}
		}
	}
}

func TestPotSidesSlotBounds(t *testing.T) {
	profile, _ := javaProfileFor(776)
	for _, raw := range [][]int32{{-1}, {1}, {2, 1}, {1, -1}, {1, 1 << 20}, {5, 1, 1, 1, 1, 1}} {
		var b protocol.Buffer
		for _, v := range raw {
			b.VarInt(v)
		}
		var item ItemStack
		if err := readSlotComponent(protocol.NewPacketReader(b.Bytes()), &item, compPotDeco); err == nil || item.PotDeco != "" {
			t.Fatalf("accepted %v", raw)
		}
	}
	for _, value := range []string{"brick", "brick,brick,bad,brick", "brick,brick,brick,brick,brick", plainPotSides} {
		it := ItemStack{ID: world.ItemIDs["stone"], Count: 1, PotDeco: value, PotDecoRemoved: value == plainPotSides}
		var b protocol.Buffer
		if err := profile.writeSlot(&b, it); err == nil || len(b.Bytes()) != 0 {
			t.Fatalf("wrote invalid decoration %s %x", value, b.Bytes())
		}
	}
}
