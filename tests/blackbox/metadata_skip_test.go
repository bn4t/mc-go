package blackbox

import "mc-go/internal/protocol"

// skipMetaVal advances past one entity-data value for the serializer
// ids that can precede an item stack entry (0 byte, 1 VarInt, 3 float,
// 4 string, 8 bool); anything else stops the scan — unknown serializer
// on an item entity is a parse risk, not a silent miscount.
func skipMetaVal(r *protocol.PacketReader, typ byte) bool {
	var err error
	switch typ {
	case 0, 8: // byte, bool
		_, err = r.Byte()
	case 1, 2, 10, 11, 12, 14, 15, 16, 17, 19, 20, 21: // varint-ish
		_, err = r.VarInt()
	case 3: // float
		_, err = r.Read(4)
	case 4: // string
		var n int32
		n, err = r.VarInt()
		if err == nil && n >= 0 && n < 1<<20 {
			_, err = r.Read(int(n))
		}
	default:
		return false
	}
	return err == nil
}
