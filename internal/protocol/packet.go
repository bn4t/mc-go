package protocol

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"mc-go/internal/compression"
	"mc-go/internal/nbt"
)

// Packet is a single Minecraft packet payload (ID + data), without the length prefix.
type Packet struct {
	ID   int32
	Data []byte
}

const frameLengthBytes = 3

// MaxPacketLen is the largest body representable by the frame's length prefix.
const MaxPacketLen = 1<<(7*frameLengthBytes) - 1

var ErrPacketTooLarge = errors.New("packet too large")
var errCompressedBelowThreshold = errors.New("compressed packet below threshold")

// Writer serializes complete frames to its underlying writer.
// Compression is off until SetThreshold is called with a value >= 0,
// mirroring the vanilla Set Compression handshake.
type Writer struct {
	mu        sync.Mutex // protects complete frames and compression changes
	w         io.Writer
	threshold int32
	noComp    bool
	header    [512]byte // framing and small packet body, under mu
	batch     []byte    // allocated only for grouped writes
}

func NewWriter(w io.Writer) *Writer { return &Writer{w: w, threshold: -1, noComp: true} }

// SetThreshold enables compression: bodies with uncompressed length
// >= n are zlib-compressed. Negative n disables compression.
func (pw *Writer) SetThreshold(n int32) {
	pw.mu.Lock()
	defer pw.mu.Unlock()
	if n < 0 {
		pw.threshold, pw.noComp = -1, true
		return
	}
	pw.threshold, pw.noComp = n, false
}

// WritePacket writes one framed packet: length VarInt + id VarInt + data,
// or with compression: length + data-length + (id + data, raw or zlib).
func (pw *Writer) WritePacket(id int32, data []byte) error {
	pw.mu.Lock()
	defer pw.mu.Unlock()
	header, body, err := pw.frame(id, data)
	if err != nil {
		return err
	}
	return pw.writeFrame(header, body)
}

const batchBufferSize = 64 << 10

// WriteBatch groups consecutive frames into bounded writes. Each packet
// retains its own length, ID and compression stream. Large frames can go
// directly to the underlying writer without growing the scratch buffer.
func (pw *Writer) WriteBatch(packets []Packet) error {
	pw.mu.Lock()
	defer pw.mu.Unlock()
	if len(packets) == 0 {
		return nil
	}
	if pw.batch == nil {
		pw.batch = make([]byte, 0, batchBufferSize)
	}
	buf := pw.batch
	for _, pkt := range packets {
		header, body, err := pw.frame(pkt.ID, pkt.Data)
		if err != nil {
			return err
		}
		size := len(header) + len(body)
		if len(buf) != 0 && size > cap(buf)-len(buf) {
			if err := pw.writePart(buf); err != nil {
				return err
			}
			buf = buf[:0]
		}
		if size > cap(buf) {
			if err := pw.writeFrame(header, body); err != nil {
				return err
			}
			continue
		}
		buf = append(buf, header...)
		buf = append(buf, body...)
	}
	if len(buf) != 0 {
		return pw.writePart(buf)
	}
	return nil
}

// The header aliases pw.header until the next call. The caller holds pw.mu.
func (pw *Writer) frame(id int32, data []byte) ([]byte, []byte, error) {
	size := VarIntLen(id) + len(data)
	if size > MaxInflatedLen {
		return nil, nil, ErrPacketTooLarge
	}
	bodyLen := int32(size)
	if pw.noComp || bodyLen < pw.threshold {
		length := bodyLen
		if !pw.noComp {
			length++ // compression framing adds a one-byte data length of zero
		}
		if length > MaxPacketLen {
			return nil, nil, ErrPacketTooLarge
		}
		header := AppendVarInt(pw.header[:0], length)
		if !pw.noComp {
			header = append(header, 0)
		}
		header = AppendVarInt(header, id)
		return header, data, nil
	}
	packetID := AppendVarInt(pw.header[:0], id)
	deflated, err := compression.Deflate(packetID, data)
	if err != nil {
		return nil, nil, err
	}
	length := VarIntLen(bodyLen) + len(deflated)
	if length > MaxPacketLen {
		return nil, nil, ErrPacketTooLarge
	}
	header := AppendVarInt(pw.header[:0], int32(length))
	header = AppendVarInt(header, bodyLen)
	return header, deflated, nil
}

func (pw *Writer) writeFrame(header, body []byte) error {
	// A movement or marker update normally fits beside its prefix.
	// Keep the two-part path for large bodies to avoid copying them.
	if len(body) <= cap(header)-len(header) {
		return pw.writePart(append(header, body...))
	}
	if err := pw.writePart(header); err != nil || len(body) == 0 {
		return err
	}
	return pw.writePart(body)
}

// writePart enforces io.Writer's full-write contract. A truncated frame must
// fail the connection rather than allowing the next packet to corrupt it.
func (pw *Writer) writePart(p []byte) error {
	n, err := pw.w.Write(p)
	if err == nil && n != len(p) {
		return io.ErrShortWrite
	}
	return err
}

// Buffer helpers to build packet bodies without imports.
type Buffer struct {
	bytes.Buffer
}

func (b *Buffer) VarInt(v int32) {
	var encoded [5]byte
	b.Raw(AppendVarInt(encoded[:0], v))
}

func (b *Buffer) Long(v int64) {
	var encoded [8]byte
	binary.BigEndian.PutUint64(encoded[:], uint64(v))
	b.Raw(encoded[:])
}

func (b *Buffer) VarLong(v int64)  { _ = WriteVarLong(b, v) }
func (b *Buffer) String(s string)  { _ = WriteString(b, s) }
func (b *Buffer) UShort(v uint16)  { _ = WriteUShort(b, v) }
func (b *Buffer) UUID(v [16]byte)  { _ = WriteUUID(b, v) }
func (b *Buffer) Byte(v byte)      { _ = WriteByte(b, v) }
func (b *Buffer) Bool(v bool)      { _ = WriteBool(b, v) }
func (b *Buffer) Int(v int32)      { _ = WriteInt(b, v) }
func (b *Buffer) Short(v int16)    { _ = WriteShort(b, v) }
func (b *Buffer) Float(v float32)  { _ = WriteFloat(b, v) }
func (b *Buffer) Double(v float64) { _ = WriteDouble(b, v) }

// Position appends a packed BlockPos long.
func (b *Buffer) Position(x, y, z int32) { _ = WritePosition(b, x, y, z) }

// Raw appends raw bytes to the packet body.
func (b *Buffer) Raw(p []byte) { _, _ = b.Write(p) }

// Reader reads framed packets. Compression is off until SetThreshold
// is called with a value >= 0. A read deadline preserves a partial frame
// so the caller can clear the deadline and resume without losing bytes.
type Reader struct {
	r                 io.Reader
	buffered          *bufio.Reader
	threshold         int32
	validateThreshold bool
	length            [frameLengthBytes]byte
	lengthN           int
	frame             []byte
	frameN            int
}

func NewReader(r io.Reader) *Reader { return &Reader{r: r, threshold: -1} }

// EnableReadAhead lets a burst of adjacent frames share socket reads.
// Call on the read goroutine only once the input stream is final. Before
// the encryption switch the next byte can belong to a different stream.
// Keep r for deadlines and preserve any partially decoded frame.
func (pr *Reader) EnableReadAhead() {
	if pr.buffered == nil {
		pr.buffered = bufio.NewReader(pr.r)
	}
}

// TakeBufferedEmpty consumes one complete, canonical empty frame for
// a one-byte ID if it is already buffered. It never reads the socket.
// An interrupted ReadPacket, an incomplete frame, a compressed body
// or an unfamiliar encoding always stays with the normal decoder.
func (pr *Reader) TakeBufferedEmpty(id int32) bool {
	b := pr.buffered
	if b == nil || pr.lengthN != 0 || pr.frame != nil || id < 0 || id >= 128 {
		return false
	}
	n := 2
	if pr.threshold >= 0 {
		n++
	}
	if b.Buffered() < n {
		return false
	}
	p, err := b.Peek(n)
	if err != nil || p[0] != byte(n-1) || p[n-1] != byte(id) || n == 3 && p[1] != 0 {
		return false
	}
	_, _ = b.Discard(n)
	return true
}

// BufferedLong reports whether the first buffered packet with the
// requested ID has exactly one matching Long. This is a read-only hint
// for a reader waiting behind earlier handlers. Never fetch missing
// bytes, inflate data, or consume a frame. Any uncertainty is a miss.
func (pr *Reader) BufferedLong(id int32, value int64) bool {
	b := pr.buffered
	if b == nil || pr.lengthN != 0 || pr.frame != nil || b.Buffered() == 0 {
		return false
	}
	frames, err := b.Peek(b.Buffered())
	if err != nil {
		return false
	}
	for len(frames) > 0 {
		length, n, err := ReadVarIntFromBytes(frames)
		if err != nil || n > frameLengthBytes || length <= 0 || int(length) > len(frames)-n {
			return false
		}
		end := n + int(length)
		raw := frames[n:end]
		frames = frames[end:]
		if pr.threshold >= 0 {
			if raw[0] != 0 {
				return false
			}
			raw = raw[1:]
		}
		code, used, err := ReadVarIntFromBytes(raw)
		if err != nil {
			return false
		}
		if code == id {
			return len(raw)-used == 8 && int64(binary.BigEndian.Uint64(raw[used:])) == value
		}
	}
	return false
}

// SetDeadline bounds the next reads when the reader wraps a net.Conn;
// a no-op otherwise. Tests use it to drain a burst until quiet.
func (pr *Reader) SetDeadline(t time.Time) {
	if c, ok := pr.r.(net.Conn); ok {
		_ = c.SetDeadline(t)
	}
}

// SetThreshold enables decompression of zlib-framed packets.
// Negative n disables it.
func (pr *Reader) SetThreshold(n int32) {
	pr.threshold = n
}

// SetServerboundThreshold also enforces the minimum inflated length of
// compressed packets. Raw packets remain valid at any negotiated threshold.
func (pr *Reader) SetServerboundThreshold(n int32) {
	pr.SetThreshold(n)
	pr.validateThreshold = true
}

// readFrame retains only interrupted deadline reads. Terminal I/O errors and
// malformed lengths keep their previous behavior and discard partial state.
func (pr *Reader) readFrame() ([]byte, error) {
	source := pr.r
	if pr.buffered != nil {
		source = pr.buffered
	}
	readError := func(err error) ([]byte, error) {
		var ne net.Error
		if !errors.As(err, &ne) || !ne.Timeout() {
			pr.lengthN, pr.frameN, pr.frame = 0, 0, nil
		}
		return nil, err
	}
	if pr.frame == nil {
		for {
			n, err := io.ReadFull(source, pr.length[pr.lengthN:pr.lengthN+1])
			pr.lengthN += n
			if err != nil {
				return readError(err)
			}
			if pr.length[pr.lengthN-1]&0x80 != 0 {
				if pr.lengthN == len(pr.length) {
					pr.lengthN = 0
					return nil, ErrPacketTooLarge
				}
				continue
			}
			length, _, err := ReadVarIntFromBytes(pr.length[:pr.lengthN])
			pr.lengthN = 0
			if err != nil {
				return nil, err
			}
			if length == 0 {
				return nil, io.ErrUnexpectedEOF
			}
			pr.frame = make([]byte, length)
			break
		}
	}
	n, err := io.ReadFull(source, pr.frame[pr.frameN:])
	pr.frameN += n
	if err != nil {
		return readError(err)
	}
	raw := pr.frame
	pr.frame, pr.frameN = nil, 0
	return raw, nil
}

func (pr *Reader) ReadPacket() (Packet, error) {
	raw, err := pr.readFrame()
	if err != nil {
		return Packet{}, err
	}
	if pr.threshold < 0 {
		id, n, err := ReadVarIntFromBytes(raw)
		if err != nil {
			return Packet{}, err
		}
		return Packet{ID: id, Data: raw[n:]}, nil
	}
	dataLen, n, err := ReadVarIntFromBytes(raw)
	if err != nil {
		return Packet{}, err
	}
	body := raw[n:]
	if dataLen == 0 {
		id, m, err := ReadVarIntFromBytes(body)
		if err != nil {
			return Packet{}, err
		}
		return Packet{ID: id, Data: body[m:]}, nil
	}
	if dataLen < 0 || dataLen > MaxInflatedLen {
		return Packet{}, ErrPacketTooLarge
	}
	if pr.validateThreshold && dataLen < pr.threshold {
		return Packet{}, errCompressedBelowThreshold
	}
	inflated, err := Inflate(body, dataLen)
	if err != nil {
		return Packet{}, err
	}
	id, m, err := ReadVarIntFromBytes(inflated)
	if err != nil {
		return Packet{}, err
	}
	return Packet{ID: id, Data: inflated[m:]}, nil
}

// PacketReader reads fields sequentially from packet data.
type PacketReader struct {
	buf *bytes.Reader
}

func NewPacketReader(data []byte) *PacketReader {
	return &PacketReader{buf: bytes.NewReader(data)}
}

func (r *PacketReader) VarInt() (int32, error) {
	// adapt bytes.Reader to io.Reader for ReadVarInt
	return ReadVarInt(r.buf)
}

func (r *PacketReader) VarLong() (int64, error) { return ReadVarLong(r.buf) }

func (r *PacketReader) String() (string, error)  { return ReadString(r.buf) }
func (r *PacketReader) UShort() (uint16, error)  { return ReadUShort(r.buf) }
func (r *PacketReader) Long() (int64, error)     { return ReadLong(r.buf) }
func (r *PacketReader) UUID() ([16]byte, error)  { return ReadUUID(r.buf) }
func (r *PacketReader) Byte() (byte, error)      { return ReadByte(r.buf) }
func (r *PacketReader) Bool() (bool, error)      { return ReadBool(r.buf) }
func (r *PacketReader) Int() (int32, error)      { return ReadInt(r.buf) }
func (r *PacketReader) Short() (int16, error)    { return ReadShort(r.buf) }
func (r *PacketReader) Float() (float32, error)  { return ReadFloat(r.buf) }
func (r *PacketReader) Double() (float64, error) { return ReadDouble(r.buf) }

// Position reads a packed BlockPos long.
func (r *PacketReader) Position() (x, y, z int32, err error) {
	return ReadPosition(r.buf)
}

// lpVec3Unpack decodes one 15-bit coordinate: min(v & 32767, 32766)
// mapped into [-1, 1], which the caller scales by the vector's scale.
func lpVec3Unpack(v int64) float64 {
	q := v & 32767
	if q > 32766 {
		q = 32766
	}
	return float64(q)*2/32766.0 - 1
}

// ReadLpVec3 decodes a LpVec3 (26.2's compact vector on the interact
// packet): first byte 0 is Vec3.ZERO; otherwise two more bytes and a
// u32 carry three packed 15-bit fields, scaled by the low two bits of
// the first byte plus an optional continuation VarInt (bit 2).
func (r *PacketReader) ReadLpVec3() (x, y, z float64, err error) {
	b0, err := r.Byte()
	if err != nil {
		return 0, 0, 0, err
	}
	if b0 == 0 {
		return 0, 0, 0, nil
	}
	b1, err := r.Byte()
	if err != nil {
		return 0, 0, 0, err
	}
	raw, err := r.Read(4)
	if err != nil {
		return 0, 0, 0, err
	}
	u := int64(raw[0])<<24 | int64(raw[1])<<16 | int64(raw[2])<<8 | int64(raw[3])
	v := u<<16 | int64(b1)<<8 | int64(b0)
	scale := float64(b0 & 3)
	if b0&4 != 0 {
		cont, err := r.VarInt()
		if err != nil {
			return 0, 0, 0, err
		}
		scale = float64(int64(b0&3) | int64(cont)<<2)
	}
	return lpVec3Unpack(v>>3) * scale, lpVec3Unpack(v>>18) * scale, lpVec3Unpack(v>>33) * scale, nil
}

// ByteArray reads a VarInt-prefixed byte array (the protocol's
// "Prefixed Array of Byte"), as used for chat public keys and plugin
// message payloads.
func (r *PacketReader) ByteArray() ([]byte, error) {
	n, err := r.VarInt()
	if err != nil {
		return nil, err
	}
	if n < 0 {
		return nil, ErrStringTooLong
	}
	return r.Read(int(n))
}

// OptionalVarInt reads a Prefixed Optional VarInt: a boolean presence
// flag, then the value when present.
func (r *PacketReader) OptionalVarInt() (int32, bool, error) {
	has, err := r.Bool()
	if err != nil {
		return 0, false, err
	}
	if !has {
		return 0, false, nil
	}
	v, err := r.VarInt()
	if err != nil {
		return 0, false, err
	}
	return v, true, nil
}

// NamedTag reads one named NBT tag — the COMPOUND_TAG stream form
// (type byte, u16 name, payload) — as written by writeNbt.
func (r *PacketReader) NamedTag() (string, any, error) {
	return nbt.ReadNamed(r.buf)
}

// UnnamedTag reads one network NBT value and leaves any following bytes unread.
func (r *PacketReader) UnnamedTag() (any, error) {
	return nbt.ReadUnnamed(r.buf)
}

func (r *PacketReader) Read(n int) ([]byte, error) {
	buf := make([]byte, n)
	_, err := io.ReadFull(r.buf, buf)
	return buf, err
}

func (r *PacketReader) Remaining() int { return r.buf.Len() }
