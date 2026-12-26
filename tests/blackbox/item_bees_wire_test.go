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

func TestOccupantCommandsParity(t *testing.T) {
	inputs := []string{
		`beehive[bees=[]]`,
		`beehive[bees=[{entity_data:{id:"bee"},ticks_in_hive:5,min_ticks_in_hive:10}]]`,
		`bee_nest[bees=[{entity_data:{id:"minecraft:bee"},ticks_in_hive:5,min_ticks_in_hive:10}]]`,
		`beehive[bees=[{entity_data:{id:"cow"},ticks_in_hive:5,min_ticks_in_hive:10}]]`,
		`bee_nest[bees=[{entity_data:{id:"player"},ticks_in_hive:5,min_ticks_in_hive:10}]]`,
		`beehive[bees=[{entity_data:{id:"item"},ticks_in_hive:5,min_ticks_in_hive:10}]]`,
		`beehive[bees=[{entity_data:{id:"pig"},ticks_in_hive:5,min_ticks_in_hive:10}]]`,
		`bee_nest[bees=[{entity_data:{id:"armor_stand"},ticks_in_hive:5,min_ticks_in_hive:10}]]`,
		`beehive[bees=[{entity_data:{id:"arrow"},ticks_in_hive:5,min_ticks_in_hive:10}]]`,
		`bee_nest[bees=[{entity_data:{id:"villager"},ticks_in_hive:5,min_ticks_in_hive:10}]]`,
		`beehive[bees=[{entity_data:{id:"bee"},ticks_in_hive:0,min_ticks_in_hive:600}]]`,
		`bee_nest[bees=[{entity_data:{id:"bee"},ticks_in_hive:-1,min_ticks_in_hive:-2}]]`,
		`beehive[bees=[{entity_data:{id:"bee"},ticks_in_hive:1,min_ticks_in_hive:0}]]`,
		`bee_nest[bees=[{entity_data:{id:"bee"},ticks_in_hive:0,min_ticks_in_hive:0}]]`,
		`beehive[bees=[{entity_data:{id:"bee"},ticks_in_hive:3b,min_ticks_in_hive:12s}]]`,
		`bee_nest[bees=[{entity_data:{id:"bee"},ticks_in_hive:3.75f,min_ticks_in_hive:6.5d}]]`,
		`beehive[bees=[{entity_data:{id:"bee"},ticks_in_hive:2147483648L,min_ticks_in_hive:-9223372036854775808L}]]`,
		`beehive[bees=[{entity_data:{id:"bee"},ticks_in_hive:2147483647,min_ticks_in_hive:2147483647}]]`,
		`bee_nest[bees=[{entity_data:{id:"bee",HasNectar:1b,Age:9,CustomName:"N",foo:{k:15}},ticks_in_hive:42,min_ticks_in_hive:500}]]`,
		`beehive[bees=[{entity_data:{id:"bee",Pos:[0d,1d,2d],UUID:[I;1,2,3,4],Motion:[1d,2d,3d],Health:8f},ticks_in_hive:1,min_ticks_in_hive:10}]]`,
		`bee_nest[bees=[{entity_data:{id:"bee"},ticks_in_hive:0,min_ticks_in_hive:600},{entity_data:{id:"bee"},ticks_in_hive:8,min_ticks_in_hive:2}]]`,
		`beehive[bees=[{entity_data:{id:"bee"},ticks_in_hive:0,min_ticks_in_hive:600},{entity_data:{id:"cow"},ticks_in_hive:0,min_ticks_in_hive:600},{entity_data:{id:"bee"},ticks_in_hive:8,min_ticks_in_hive:2}]]`,
		`bee_nest[bees=[{entity_data:{id:"bee"},ticks_in_hive:0,min_ticks_in_hive:600},{entity_data:{id:"bee"},ticks_in_hive:0,min_ticks_in_hive:600},{entity_data:{id:"bee"},ticks_in_hive:0,min_ticks_in_hive:600},{entity_data:{id:"bee"},ticks_in_hive:0,min_ticks_in_hive:600}]]`,
		`stone[bees=[{entity_data:{id:"bee"},ticks_in_hive:5,min_ticks_in_hive:10}]]`,
		`beehive[bees=[{entity_data:{id:"bee"},ticks_in_hive:0,min_ticks_in_hive:600}],block_state={honey_level:"3"}]`,
		`bee_nest[block_state={honey_level:"5"},bees=[{entity_data:{id:"bee",Age:-123},ticks_in_hive:13,min_ticks_in_hive:900}]]`,
		`stick[bees=[]]`,
		`bee_nest[!bees]`,
		`beehive[bees=[],custom_name="Hive"]`,
	}
	runStorageCommandCases(t, "HiveEntries", inputs, "4663cef4d0aad1f4f5dacc11d52f9fe224e5e7af454fcca2b37ae88310e7d9a1")
}

func TestRejectedOccupantCommandsParity(t *testing.T) {
	inputs := []string{
		`bee_nest[bees=[{}]]`,
		`beehive[bees=[{entity_data:{}}]]`,
		`bee_nest[bees=[{entity_data:{id:"bee"}}]]`,
		`beehive[bees=[{entity_data:{id:"bee"},ticks_in_hive:5}]]`,
		`bee_nest[bees=[{entity_data:{id:"bee"},min_ticks_in_hive:6}]]`,
		`beehive[bees=[{ticks_in_hive:5,min_ticks_in_hive:6}]]`,
		`bee_nest[bees=[{entity_data:{},ticks_in_hive:5,min_ticks_in_hive:6}]]`,
		`bee_nest[bees=[{entity_data:{id:"demo:bee"},ticks_in_hive:5,min_ticks_in_hive:10}]]`,
		`beehive[bees=[{entity_data:{id:"bad id"},ticks_in_hive:5,min_ticks_in_hive:10}]]`,
		`bee_nest[bees=[{entity_data:{id:"missing"},ticks_in_hive:5,min_ticks_in_hive:10}]]`,
		`bee_nest[bees=[{entity_data:{id:"bee"},ticks_in_hive:"1",min_ticks_in_hive:"2"}]]`,
		`beehive[bees=[{entity_data:{id:"bee"},ticks_in_hive:0,min_ticks_in_hive:600},{},{entity_data:{id:"bee"},ticks_in_hive:2,min_ticks_in_hive:5}]]`,
		`bee_nest[bees=[{entity_data:{id:"bee"},ticks_in_hive:0,min_ticks_in_hive:600},1,{entity_data:{id:"bee"},ticks_in_hive:2,min_ticks_in_hive:5}]]`,
		`beehive[bees={}]`,
		`bee_nest[bees=false]`,
		`beehive[bees=[1,2]]`,
		`bee_nest[bees=[I;1,2]]`,
	}
	runRejectedStorageCommands(t, "BadHiveEntries", inputs, "7129c8905094a60a48cd56dae046ad3e578b8f5d3a43714c996c3599de3b0e87")
}

func TestOccupantDataParity(t *testing.T) {
	inputs := []string{
		`stone[bees=[{entity_data:{id:":bee"},ticks_in_hive:1,min_ticks_in_hive:2}]]`,
		`stone[bees=[{entity_data:{id:"bee"},ticks_in_hive:true,min_ticks_in_hive:false,flag:1b}]]`,
		`stone[bees=[{entity_data:{id:"bee",Note:"quoted",Same:3},ticks_in_hive:1f,min_ticks_in_hive:1e27d}]]`,
		`stone[bees=[{entity_data:{id:"bee",extra:1},ticks_in_hive:10,min_ticks_in_hive:22}]]`,
		`stone[!bees]`,
		`chest[container=[{slot:0,item:{id:"beehive",components:{"minecraft:bees":[]}}}]]`,
		`chest[container=[{slot:1,item:{id:"stone",components:{"!minecraft:bees":{}}}}]]`,
		`chest[container=[{slot:0,item:{id:"beehive",components:{"minecraft:bees":[{entity_data:{id:"bee",extra:1},ticks_in_hive:10,min_ticks_in_hive:22}]}}}]]`,
		`chest[container=[{slot:1,item:{id:"beehive",components:{"!minecraft:bees":{}}}}]]`,
	}
	runStorageCommandCases(t, "HiveDetails", inputs, "d0b25dba4a076cf3ec0aa1d7f5211a98508f3132e5de0da6ec12b1a3a69797d4")
}

func TestRejectedOccupantDataParity(t *testing.T) {
	inputs := []string{
		`stone[bees=[{entity_data:1,ticks_in_hive:1,min_ticks_in_hive:2}]]`,
		`stone[bees=[{entity_data:"string",ticks_in_hive:1,min_ticks_in_hive:2}]]`,
		`stone[bees=[{entity_data:{a:"b"},ticks_in_hive:1,min_ticks_in_hive:2}]]`,
		`stone[bees=[{entity_data:{id:1},ticks_in_hive:1,min_ticks_in_hive:2}]]`,
		`stone[bees=[{entity_data:{id:""},ticks_in_hive:1,min_ticks_in_hive:2}]]`,
		`stone[bees=[{entity_data:{id:"BEE"},ticks_in_hive:1,min_ticks_in_hive:2}]]`,
		`stone[bees=[{entity_data:{id:"demo:xx"},ticks_in_hive:1,min_ticks_in_hive:2}]]`,
		`stone[bees=[{entity_data:{Age:5,CustomName:"Hi"},ticks_in_hive:1,min_ticks_in_hive:2}]]`,
		`stone[bees=[{entity_data:[1,2],ticks_in_hive:1,min_ticks_in_hive:2}]]`,
		`stone[bees=[1,{},false]]`,
		`stone[bees=[1,2,3]]`,
		`stone[bees=[{entity_data:2,ticks_in_hive:"1"}]]`,
	}
	runRejectedStorageCommands(t, "BadHiveDetails", inputs, "50498e45e5c4e17fe1bfc9400d704df2dfaf839e4d20ea99c2ded9474dae8a60")
}

func TestOccupantOrderParity(t *testing.T) {
	inputs := []string{
		`bee_nest[bees=[{entity_data:{id:"bee",Pos:[0d,1d,2d],Health:8f},ticks_in_hive:1,min_ticks_in_hive:10}]]`,
		`bee_nest[bees=[{entity_data:{id:"bee",Health:8f,Pos:[0d,1d,2d]},ticks_in_hive:1,min_ticks_in_hive:10}]]`,
		`bee_nest[bees=[{entity_data:{id:"bee",Age:10,CustomName:"Hello",Health:8f,Pos:[0d,1d,2d],Motion:[1d,0d,1d]},ticks_in_hive:1,min_ticks_in_hive:10}]]`,
		`bee_nest[bees=[{entity_data:{id:"bee",Pos:[0d,1d,2d],Health:8f,Age:10,CustomName:"Hello",Motion:[1d,0d,1d]},ticks_in_hive:1,min_ticks_in_hive:10}]]`,
		`bee_nest[bees=[{entity_data:{id:"bee",a:1,q:2},ticks_in_hive:1,min_ticks_in_hive:10}]]`,
		`bee_nest[bees=[{entity_data:{id:"bee",q:2,a:1},ticks_in_hive:1,min_ticks_in_hive:10}]]`,
		`bee_nest[bees=[{entity_data:{id:"bee",q:1,a:2,u:3,e:4},ticks_in_hive:1,min_ticks_in_hive:10}]]`,
		`bee_nest[bees=[{entity_data:{id:"bee",e:4,q:1,u:3,a:2},ticks_in_hive:1,min_ticks_in_hive:10}]]`,
		`bee_nest[bees=[{entity_data:{id:"bee",outer:{q:1,a:2},inner:{a:2,q:1}},ticks_in_hive:1,min_ticks_in_hive:10}]]`,
		`bee_nest[bees=[{entity_data:{id:"bee",foo:32,Bar:3,hey:"Hi"},ticks_in_hive:1,min_ticks_in_hive:10}]]`,
		`beehive[bees=[{entity_data:{id:"bee",a:1,q:2},ticks_in_hive:2,min_ticks_in_hive:20},{entity_data:{id:"bee",q:2,a:1},ticks_in_hive:2,min_ticks_in_hive:20}]]`,
		`bee_nest[bees=[{entity_data:'{id:"bee",q:2,a:1}',ticks_in_hive:2,min_ticks_in_hive:20}]]`,
	}
	runStorageCommandCases(t, "HiveOrder", inputs, "2cf162a815db833574a36ee72816d0fa4013ced95c5d9b15862c552b8041efc0")
}

func TestRejectedOccupantOrderParity(t *testing.T) {
	inputs := []string{
		`beehive[bees=[{entity_data:{id:"bee"},ticks_in_hive:3}]]`,
		`beehive[bees=[{entity_data:{Age:3,Health:4f},ticks_in_hive:3,min_ticks_in_hive:6}]]`,
	}
	runRejectedStorageCommands(t, "BadHiveOrder", inputs, "09119b098b44e16537c0cee656a07bf9b96cd2e4858057578ddeb79adc80a0ae")
}

func TestCreativeOccupantsParity(t *testing.T) {
	runEntityReach(t, "HiveCreative", func(m *entityReachProbe) {
		t := m.t
		enableInventoryClock(m)
		sum := sha256.New()
		for _, name := range []string{"beehive", "stone"} {
			// An empty string is a removal, 00 is an explicit empty list.
			for i, encoded := range []string{
				"",
				"00",
				"010b0a00050a",
				"011e0a00050a",
				"019c010a00050a",
				"01470a00050a",
				"01640a00050a",
				"01050a00050a",
				"01060a00050a",
				"018c010a00050a",
				"010b0a0000d804",
				"010b0a00ffffffff0ffeffffff0f",
				"010b0a000100",
				"010b0a000000",
				"010b0a00030c",
				"010b0a000306",
				"010b0a00808080800800",
				"010b0a00ffffffff07ffffffff07",
				"010b0a08000a437573746f6d4e616d6500014e0100094861734e6563746172010a0003666f6f0300016b0000000f0003000341676500000009002af403",
				"010b0a0900064d6f74696f6e06000000033ff000000000000040000000000000004008000000000000090003506f73060000000300000000000000003ff000000000000040000000000000000500064865616c7468410000000b000455554944000000040000000100000002000000030000000400010a",
				"020b0a0000d8040b0a000802",
				"030b0a0000d8041e0a0000d8040b0a000802",
				"040b0a0000d8040b0a0000d8040b0a0000d8040b0a0000d804",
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
					p.VarInt(77)
				} else {
					p.VarInt(1)
					p.VarInt(0)
					p.VarInt(77)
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
		if got := fmt.Sprintf("%x", sum.Sum(nil)); got != "3c33b4fbc68730dc72e8d88031a43e2fad3aa1bc28d183c8862d475233ac70a4" {
			t.Fatalf("creative occupants SHA-256 %s", got)
		}
	})
}
