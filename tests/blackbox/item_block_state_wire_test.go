//go:build blackbox

package blackbox

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestCreativeBlockStatesParity(t *testing.T) {
	runEntityReach(t, "StateCreative", func(m *entityReachProbe) {
		t := m.t
		enableInventoryClock(m)
		sum := sha256.New()
		for _, name := range []string{"beehive", "stone", "light", "test_block", "copper_golem_statue"} {
			// An empty string is a removal, 00 is an explicit empty map.
			for i, encoded := range []string{
				"",
				"00",
				"01056c6576656c0130",
				"01046d6f6465036c6f67",
				"010b686f6e65795f6c6576656c0135",
				"0111636f707065725f676f6c656d5f706f73650772756e6e696e67",
				"010b686f6e65795f6c6576656c0130",
				"0206666163696e6705736f7574680b686f6e65795f6c6576656c0130",
				"0206666163696e6704776573740b686f6e65795f6c6576656c0135",
				"020161036f6e6501710374776f",
				"0201710374776f0161036f6e65",
				"010b686f6e65795f6c6576656c03303035",
				"010b686f6e65795f6c6576656c022d31",
				"010b686f6e65795f6c6576656c0136",
				"010b686f6e65795f6c6576656c00",
				"0203613d6203312c32046e616d6505706c61696e",
				"01016105622c633d64",
				"02026c6f0341424301580156",
				"040171017601610178016501790175017a",
			} {
				m.command("clear @s")
				body, err := hex.DecodeString(encoded)
				if err != nil {
					t.Fatal(err)
				}
				var p protocol.Buffer
				p.Short(36)
				p.VarInt(1)
				p.VarInt(world.ItemIDs[name])
				if encoded == "" {
					p.VarInt(0)
					p.VarInt(1)
					p.VarInt(76)
				} else {
					p.VarInt(1)
					p.VarInt(0)
					p.VarInt(76)
					p.VarInt(int32(len(body)))
					p.Raw(body)
				}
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
				fmt.Fprintf(sum, "%s\t%s\t%v\n", name, encoded, after["Inventory"])
			}
		}
		if got := fmt.Sprintf("%x", sum.Sum(nil)); got != "2abc396c7b1476173de78093f4b7e4a582db5c8e12e54999f12af2624cff9eb9" {
			t.Fatalf("creative block state inventory %s", got)
		}
	})
}

func TestBlockStateValuesParity(t *testing.T) {
	inputs := []string{
		`beehive[block_state={honey_level:"0",facing:"south"}]`,
		`beehive[block_state={honey_level:"5",facing:"west"}]`,
		`beehive[block_state={facing:"west",honey_level:"5"}]`,
		`beehive[block_state={a:"one",q:"two"}]`,
		`beehive[block_state={q:"two",a:"one"}]`,
		`beehive[block_state={honey_level:"005"}]`,
		`beehive[block_state={honey_level:"-1"}]`,
		`beehive[block_state={honey_level:"6"}]`,
		`beehive[block_state={honey_level:""}]`,
		`beehive[block_state={"a=b":"1,2",name:"plain"}]`,
		`beehive[block_state={a:"b,c=d"}]`,
		`beehive[block_state={X:"V",lo:"ABC"}]`,
		`beehive[block_state={q:"v",a:"x",e:"y",u:"z"}]`,
		`chest[container=[{slot:0,item:{id:"beehive",components:{"minecraft:block_state":{honey_level:"0"}}}}]]`,
		`chest[container=[{slot:0,item:{id:"stone",components:{"!minecraft:block_state":{}}}}]]`,
		`chest[container=[{slot:0,item:{id:"light",components:{"minecraft:block_state":{}}}}]]`,
		`stone[block_state={}]`,
		`chest[container=[{slot:0,item:{id:"bee_nest",components:{"!minecraft:block_state":{}}}}]]`,
	}
	runStorageCommandCases(t, "StateStrings", inputs, "2e90d007c49ca64e8297242d62129978e7460bfb0cc56e44a77e99494c19c05c")
}

func TestRejectedBlockStateValuesParity(t *testing.T) {
	inputs := []string{
		`beehive[block_state={honey_level:0}]`,
		`beehive[block_state={honey_level:5b}]`,
		`beehive[block_state={honey_level:false}]`,
		`beehive[block_state={"":"blank"}]`,
		`beehive[block_state={a:[],b:1,c:{}}]`,
		`beehive[block_state=1]`,
		`beehive[block_state=[]]`,
		`beehive[block_state="{}"]`,
		`beehive[block_state={honey_level:1,other:true}]`,
		`beehive[block_state={honey_level:"3",err:0}]`,
		`beehive[block_state={"honey_level":5.0d}]`,
	}
	runRejectedStorageCommands(t, "BadStateStrings", inputs, "be8aedec7c7ea3e3d78ac4fd12fca435a6d96acb95ff4b0672f91c0b7adba0c2")
}

func TestBlockStateDefaultsParity(t *testing.T) {
	inputs := []string{
		`light[block_state={level:"15"}]`,
		`light[block_state={level:"0"}]`,
		`light[block_state={}]`,
		`light[!block_state]`,
		`test_block[block_state={mode:"start"}]`,
		`test_block[block_state={mode:"log"}]`,
		`test_block[block_state={}]`,
		`test_block[!block_state]`,
		`bee_nest[block_state={honey_level:"0"}]`,
		`bee_nest[block_state={honey_level:"5"}]`,
		`bee_nest[block_state={}]`,
		`bee_nest[!block_state]`,
		`beehive[block_state={honey_level:"0"}]`,
		`beehive[block_state={honey_level:"5"}]`,
		`beehive[block_state={}]`,
		`beehive[!block_state]`,
		`copper_golem_statue[block_state={copper_golem_pose:"standing"}]`,
		`copper_golem_statue[block_state={copper_golem_pose:"running"}]`,
		`copper_golem_statue[block_state={}]`,
		`copper_golem_statue[!block_state]`,
		`exposed_copper_golem_statue[block_state={copper_golem_pose:"standing"}]`,
		`exposed_copper_golem_statue[block_state={copper_golem_pose:"running"}]`,
		`exposed_copper_golem_statue[block_state={}]`,
		`exposed_copper_golem_statue[!block_state]`,
		`weathered_copper_golem_statue[block_state={copper_golem_pose:"standing"}]`,
		`weathered_copper_golem_statue[block_state={copper_golem_pose:"running"}]`,
		`weathered_copper_golem_statue[block_state={}]`,
		`weathered_copper_golem_statue[!block_state]`,
		`oxidized_copper_golem_statue[block_state={copper_golem_pose:"standing"}]`,
		`oxidized_copper_golem_statue[block_state={copper_golem_pose:"running"}]`,
		`oxidized_copper_golem_statue[block_state={}]`,
		`oxidized_copper_golem_statue[!block_state]`,
		`waxed_copper_golem_statue[block_state={copper_golem_pose:"standing"}]`,
		`waxed_copper_golem_statue[block_state={copper_golem_pose:"running"}]`,
		`waxed_copper_golem_statue[block_state={}]`,
		`waxed_copper_golem_statue[!block_state]`,
		`waxed_exposed_copper_golem_statue[block_state={copper_golem_pose:"standing"}]`,
		`waxed_exposed_copper_golem_statue[block_state={copper_golem_pose:"running"}]`,
		`waxed_exposed_copper_golem_statue[block_state={}]`,
		`waxed_exposed_copper_golem_statue[!block_state]`,
		`waxed_weathered_copper_golem_statue[block_state={copper_golem_pose:"standing"}]`,
		`waxed_weathered_copper_golem_statue[block_state={copper_golem_pose:"running"}]`,
		`waxed_weathered_copper_golem_statue[block_state={}]`,
		`waxed_weathered_copper_golem_statue[!block_state]`,
		`waxed_oxidized_copper_golem_statue[block_state={copper_golem_pose:"standing"}]`,
		`waxed_oxidized_copper_golem_statue[block_state={copper_golem_pose:"running"}]`,
		`waxed_oxidized_copper_golem_statue[block_state={}]`,
		`waxed_oxidized_copper_golem_statue[!block_state]`,
		`stone[block_state={honey_level:"0"}]`,
		`stone[block_state={honey_level:"5"}]`,
		`stone[block_state={}]`,
		`stone[!block_state]`,
	}
	runStorageCommandCases(t, "StateDefaults", inputs, "166286aad12c40d03042fc0dd2d622cd0af90862d0141a693aecd48bcd2b0822")
}

func TestBlockStateKeysParity(t *testing.T) {
	inputs := []string{
		`stone[block_state={a:"1",a:"2"}]`,
		`stone[block_state={a:"1",q:"2",a:"3"}]`,
		`stone[block_state={q:"1",a:"x",q:"2",e:"3",u:"0"}]`,
		`stone[block_state={"a=b":"1",a:"b=1"}]`,
		`stone[block_state={"x,y":"v",z:"v,foo=b"}]`,
		`stone[block_state={facing:"east,waterlogged=true"}]`,
		`stone[block_state={"facing=east,waterlogged":"true"}]`,
		`stone[block_state={z:"v",a:"x",b:"z",k:"v",x:"v",g:"a",q:"b",s:"c",t:"x",m:"a",u:"p",r:"a",e:"v"}]`,
		`stone[block_state={b:"v",x:"v",z:"v",f:"v",a:"v",i:"v",m:"v",x:"v"}]`,
		`stone[block_state={A:"1",Aa:"2",BB:"3",Q:"v","1":"1"}]`,
		`stone[block_state={"\u0000":"","😃":"x,y=b"}]`,
	}
	runStorageCommandCases(t, "MapKeys", inputs, "4093ea7e519e162c2d60a8863a74cba64bad702f878542e7885a46226850c6d8")
}

func TestRejectedBlockStateKeysParity(t *testing.T) {
	inputs := []string{
		`stone[block_state={a:"v","":"xyz",a:"3"}]`,
		`stone[block_state={a:"v","":123,q:"3"}]`,
		`stone[block_state={bad:33,"":""}]`,
		`stone[block_state={"":""}]`,
		`stone[block_state={k:1,z:false,a:0b,q:2,e:[],u:{}}]`,
		`stone[block_state={q:1,a:2,u:3,e:4}]`,
	}
	runRejectedStorageCommands(t, "BadMapKeys", inputs, "489b139a96ff0233ecaa95288c78c927ae58a503a246ec143cbc66e73197f259")
}

func TestBlockStateMixParity(t *testing.T) {
	inputs := []string{
		`light[block_state={level:"15"},custom_name="Light",!max_damage]`,
		`beehive[bees=[],block_state={honey_level:"0"},custom_name="Empty"]`,
		`bee_nest[!bees,!block_state]`,
		`beehive[!block_state,!bees]`,
		`beehive[!block_state,bees=[{entity_data:{id:"bee"},ticks_in_hive:1,min_ticks_in_hive:2}],custom_name="Nest"]`,
		`light[custom_name="L",block_state={level:"12"},custom_data={n:1}]`,
		`beehive[block_state={facing:"north",honey_level:"5"},bees=[{entity_data:{id:"bee",Age:2},ticks_in_hive:42,min_ticks_in_hive:60}]]`,
		`beehive[block_state={level:"4"},!custom_name]`,
		`bee_nest[!block_state,custom_name="Hive",!bees]`,
		`chest[container=[{slot:0,item:{id:"beehive",components:{"minecraft:block_state":{q:"Q",a:"A"}}}}]]`,
		`chest[container=[{slot:0,item:{id:"beehive",components:{"minecraft:block_state":{a:"A",q:"Q"}}}}]]`,
		`chest[container=[{slot:1,item:{id:"beehive",components:{"minecraft:block_state":{honey_level:"5",facing:"east"},"minecraft:bees":[]}}}]]`,
		`bee_nest[block_state={a:"",b:"",c:"",d:"",e:"",f:"",g:"",h:"",i:"",j:"",k:"",l:"",m:"",n:"",o:"",p:"",q:""}]`,
	}
	runStorageCommandCases(t, "MixValues", inputs, "ebd85d54d3ce5997140084e311252b4659890c4382fae4002c5d956ab5a690b8")
}

func TestRejectedBlockStateMixParity(t *testing.T) {
	inputs := []string{
		`beehive[block_state={},block_state={}]`,
		`light[block_state={level:"15"},!block_state]`,
		`light[!block_state,!minecraft:block_state]`,
		`light[!block_state,minecraft:block_state={}]`,
		`stone[block_state={a:true,b:"ok",z:3.0f}]`,
		`stone[block_state={a:"1","":false}]`,
		`stone[block_state={"":0b}]`,
		`stone[block_state={a:"",q:"b","":5.0d}]`,
	}
	runRejectedStorageCommands(t, "BadMixValues", inputs, "5db2c77924a9e134ad5ffa0c14664711552c825e32765aa896e946d51b3108e8")
}
