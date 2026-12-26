//go:build blackbox

package blackbox

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestCreativeProfilesParity(t *testing.T) {
	runEntityReach(t, "HeadCreative", func(m *entityReachProbe) {
		t := m.t
		enableInventoryClock(m)
		sum := sha256.New()
		for i, encoded := range []string{
			"00010653696d706c65000000000000",
			"0000000000000000",
			"0001024d65000000000000",
			"000100000000000000",
			"000001000000010000000200000003000000040000000000",
			"01000000010000000200000003000000040750726f66696c650000000000",
			"0100000000000000000000000000000000000000000000",
			"00000001087465787475726573036162630000000000",
			"000000020874657874757265730361626300087465787475726573036465660000000000",
			"0001024d6500020474657374034f6e65010373696704746573740354776f0000000000",
			"0001054775657374000000010964656d6f3a63617065010b64656d6f3a656c797472610101",
			"00010547756573740000010864656d6f3a6f6e6500000101",
			"0001045573657200000000000100",
			"00000000010f6d696e6563726166743a7368697274010b6d696e6563726166743a61010b6d696e6563726166743a620100",
			"0100000001fffffffe00000003fffffffc024d6500010664656d6f3a61010664656d6f3a62010664656d6f3a630101",
			"000000030178036f6e650001780574687265650001790374776f0000000000",
			"0001045465737400020178036f6e65000178036f6e650000000000",
			"01000000010000000200000003000000040454657374020178036f6e65000178036f6e650000000000",
			"000000030161026869000162036865790001620574686572650000000000",
			"00000001054c6162656c00010000000000",
			"0001013f0000010a6d696e6563726166743a00000100",
			"000107412e425b405d21000000000000",
			"0100000001000000020000000300000004024d650103746167017601026f6b00000000",
		} {
			m.command("clear @s")
			body, err := hex.DecodeString(encoded)
			if err != nil {
				t.Fatal(err)
			}
			var p protocol.Buffer
			p.Short(36)
			p.VarInt(1)
			p.VarInt(world.ItemIDs["player_head"])
			p.VarInt(1)
			p.VarInt(0)
			p.VarInt(70)
			p.VarInt(int32(len(body)))
			p.Raw(body)
			watch := func(q conformance.Packet) {
				switch q.ID {
				case server.IDPlaySetHeldItemCB, server.IDPlayContainerSlot, server.IDPlayContainerContent, server.IDPlaySetCursorItem, server.IDPlaySetPlayerInventory, server.IDPlayDisconnect:
					t.Fatalf("unexpected packet after edit %d %x %x", i, q.ID, q.Data)
				}
			}
			sendChatWirePacket(t, m.client, server.IDPlayCreativeSlotSB, p.Bytes())
			waitInventoryFrames(m, watch)
			after := m.query(m.client.EntityID, watch)
			if after["SelectedItemSlot"] != int32(0) {
				t.Fatalf("edit %d changed selected slot", i)
			}
			fmt.Fprintf(sum, "%s\t%v\n", encoded, after["Inventory"])
		}
		if got := fmt.Sprintf("%x", sum.Sum(nil)); got != "48f26b432b2690909bab7f619a9a9ce7e22a4904f2b41c82043268b80a55d6bb" {
			t.Fatalf("profile edit digest %s", got)
		}
	})
}

func TestProfileCommandsParity(t *testing.T) {
	inputs := []string{
		`player_head[profile="Simple"]`,
		`player_head[profile={}]`,
		`player_head[profile={name:"Me"}]`,
		`player_head[profile={name:""}]`,
		`player_head[profile={name:"SixteenLetterNam"}]`,
		`player_head[profile={id:[I;1,2,3,4]}]`,
		`player_head[profile={name:"Profile",id:[I;1,2,3,4]}]`,
		`player_head[profile={name:"",id:[I;0,0,0,0]}]`,
		`player_head[profile={properties:[{name:"textures",value:"abc"}]}]`,
		`player_head[profile={properties:{textures:["abc","def"]}}]`,
		`player_head[profile={name:"Me",properties:[{name:"test",value:"One",signature:"sig"},{name:"test",value:"Two"}]}]`,
		`player_head[profile={name:"Guest",skin:"demo:skin",cape:"demo:cape",elytra:"demo:elytra",model:"slim"}]`,
		`player_head[profile={name:"Guest",skin:{texture:"demo:one",model:"slim"}}]`,
		`player_head[profile={name:"Guest",texture:"demo:one",model:"slim"}]`,
		`player_head[profile={name:"Me",bad:1}]`,
		`stone[profile="Guest"]`,
		`creeper_head[profile={id:[I;0,0,0,1],name:"Test"},custom_name="Head",note_block_sound="block.note_block.harp"]`,
		`player_head[!profile]`,
		`player_head[!note_block_sound]`,
		`stone[note_block_sound=""]`,
		`stone[note_block_sound="demo:sound"]`,
	}
	runStorageCommandCases(t, "FaceData", inputs, "2868040fd02f3e72149fd1af6007d8c5fa546644674a026933522ac5d9f99de3")
}

func TestRejectedProfileCommandsParity(t *testing.T) {
	inputs := []string{
		`player_head[profile={name:"Invalid Name"}]`,
		`player_head[profile={name:"MoreThanSixteenLetters"}]`,
		`player_head[profile={id:"00000001-0000-0002-0000-000300000004"}]`,
		`player_head[profile={name:"Guest",texture:{texture:"demo:one",model:"slim"}}]`,
		`player_head[profile={name:"Test",properties:[{name:"bad"}]}]`,
		`player_head[profile={id:[I;1,2,3]}]`,
		`player_head[profile={id:42}]`,
		`player_head[profile={name:5}]`,
		`player_head[profile=5]`,
		`player_head[profile={name:"é"}]`,
		`stone[note_block_sound="bad id"]`,
	}
	runRejectedStorageCommands(t, "BadFaceData", inputs, "03df8e3ec71177b3822d525a755fd796d5811288eabf6a418f43791bf6a4f0c6")
}

func TestProfilePropertiesParity(t *testing.T) {
	inputs := []string{
		`player_head[profile=""]`,
		`player_head[profile={name:"User",model:"wide"}]`,
		`player_head[profile={texture:"shirt",cape:"a",elytra:"b",model:"wide"}]`,
		`player_head[profile={texture:"demo:a",name:"Me",id:[I;1,-2,3,-4],model:"slim",cape:"demo:b",elytra:"demo:c"}]`,
		`player_head[profile={properties:[]}]`,
		`player_head[profile={properties:{}}]`,
		`player_head[profile={properties:[{name:"x",value:"one"},{name:"y",value:"two"},{name:"x",value:"three"}]}]`,
		`player_head[profile={name:"Test",properties:[{name:"x",value:"one"},{name:"x",value:"one"}]}]`,
		`player_head[profile={name:"Test",id:[I;1,2,3,4],properties:[{name:"x",value:"one"},{name:"x",value:"one"}]}]`,
		`player_head[profile={properties:{b:["hey","there"],a:["hi"]}}]`,
		`player_head[profile={id:[1,2,3,4]}]`,
		`player_head[profile={id:[B;1b,2b,3b,4b]}]`,
		`player_head[profile={id:[L;1L,2L,3L,4L]}]`,
		`player_head[profile={properties:[{name:"Label",value:"",signature:""}]}]`,
		`player_head[profile={name:"?",texture:"",model:"wide"}]`,
		`player_head[profile={name:"A.B[@]!"}]`,
		`player_head[profile={name:"!#$%&*()+={}" }]`,
		`player_head[profile={name:"Me",id:[I;1,2,3,4],properties:[{name:"tag",value:"v",signature:"ok"}]}]`,
		`stone[note_block_sound=":hello"]`,
		`stone[!note_block_sound]`,
		`stone[!profile]`,
	}
	runStorageCommandCases(t, "FaceProp", inputs, "b879b1528f2cb9d88c16855dfd10d1530ded8171d7dba5d7591471414c017924")
}

func TestRejectedProfilePropertiesParity(t *testing.T) {
	inputs := []string{
		`player_head[profile="bad name"]`,
		`player_head[profile="0123456789abcdefg"]`,
		`player_head[profile={model:"old"}]`,
		`player_head[profile={name:"Name",model:1}]`,
		`player_head[profile={texture:"bad id"}]`,
		`player_head[profile={id:["a","b","c","d"]}]`,
		`player_head[profile={id:[I;1,2,3,4],name:"Bad Name"}]`,
		`player_head[profile={name:"Guest",id:[I;1,2]}]`,
		`player_head[profile={name:"User",properties:{a:"test"}}]`,
		`player_head[profile={properties:[{value:"missing"}]}]`,
		`player_head[profile={properties:{a:[1,2]}}]`,
		`player_head[profile={name:"😀"}]`,
		`player_head[profile={properties:[{name:"x",value:"x",signature:1}]}]`,
		`player_head[profile={name:"short",properties:[{name:"x",value:1}]}]`,
		`player_head[note_block_sound=5]`,
		`stone[note_block_sound="DEMO:test"]`,
	}
	runRejectedStorageCommands(t, "BadFaceProp", inputs, "fdaf80d080ccee69aa2ae9d03db4470eb0db6213e4064616ce19c82bf3fdbde3")
}

func TestProfilePropertyLimitsParity(t *testing.T) {
	inputs := []string{
		`player_head[profile={name:"Seq",properties:[{name:"z",value:"a"},{name:"a",value:"b"},{name:"z",value:"c"},{name:"test",value:"d"}]}]`,
		`player_head[profile={name:"Seq",id:[I;1,2,3,4],properties:[{name:"z",value:"a"},{name:"a",value:"b"},{name:"z",value:"c"},{name:"test",value:"d"}]}]`,
		`player_head[profile={properties:{z:["a","b"],a:["c","d"]}}]`,
		`player_head[profile={properties:[{name:"a",value:"aaa"},{name:"a",value:"aaa"},{name:"z",value:"zzz"}]}]`,
		`player_head[profile={name:"A",properties:[{name:"prop",value:"y",unused:1}]}]`,
		`player_head[profile={properties:[{name:"prop",value:"x",signature:"hello"}],texture:"a",model:"slim"}]`,
		`player_head[profile={id:[I;1,2,3,4],texture:"a",model:"slim"}]`,
		`player_head[profile={properties:{"profile":["A"],"textures":["B"]}}]`,
		`player_head[profile={name:"ab",id:[I;1,2,3,4],properties:{"profile":["A"],"textures":["B"]}}]`,
	}
	runStorageCommandCases(t, "FaceBound", inputs, "7a1d6364fcc9eae9d2327def5415cd822266c55ed987635db2882ae3645154cc")
}

func TestRejectedProfilePropertyLimitsParity(t *testing.T) {
	inputs := []string{
		`player_head[profile={properties:[{name:"` + strings.Repeat("a", 65) + `",value:"V"}]}]`,
		`player_head[profile={properties:[{name:"prop",value:"V",signature:"` + strings.Repeat("0", 1025) + `"}]}]`,
		`player_head[profile={properties:[{name:"x",value:"0"},{name:"x",value:"1"},{name:"x",value:"2"},{name:"x",value:"3"},{name:"x",value:"4"},{name:"x",value:"5"},{name:"x",value:"6"},{name:"x",value:"7"},{name:"x",value:"8"},{name:"x",value:"9"},{name:"x",value:"10"},{name:"x",value:"11"},{name:"x",value:"12"},{name:"x",value:"13"},{name:"x",value:"14"},{name:"x",value:"15"},{name:"x",value:"16"}]}]`,
		`player_head[profile={name:1,id:2,properties:"bad"}]`,
		`player_head[profile={id:[I;1,2,3],name:"Too Long and spaces",properties:[{}]}]`,
		`player_head[profile={name:"A",properties:5}]`,
		`player_head[profile={properties:[5]}]`,
		`player_head[profile={name:"A",properties:[{name:2,value:3}]}]`,
		`player_head[profile={name:"\u007f"}]`,
		`player_head[profile={texture:1,cape:2,elytra:3,model:"legacy"}]`,
		`player_head[profile={texture:"missing demo",name:"bad name"}]`,
	}
	runRejectedStorageCommands(t, "BadFaceBound", inputs, "d9e426be759ecf58df4df4e1111527b998e5b030d278b317f836fa957218e779")
}
