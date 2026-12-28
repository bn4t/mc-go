package protocol

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"net"
	"sync"
	"time"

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

// emptyPacketData is a shared non-nil zero-length slice returned for empty
// payloads so callers that distinguish nil from empty frames keep working
// without per-packet heap allocations.
var emptyPacketData = []byte{}

// Writer serializes complete frames to its underlying writer.
// Compression is off until SetThreshold is called with a value >= 0,
// mirroring the vanilla Set Compression handshake.
type Writer struct {
	mu            sync.Mutex // protects complete frames, compression changes, and deadlines
	w             io.Writer
	threshold     int32
	noComp        bool
	writeTimeout  time.Duration
	writeDeadline WriteDeadlineCache
	header        [512]byte // framing and small packet body, under mu
	batch         []byte    // allocated only for grouped writes exceeding header
}

func NewWriter(w io.Writer) *Writer {
	return &Writer{
		w:             w,
		threshold:     -1,
		noComp:        true,
		writeDeadline: NewWriteDeadlineCache(extractWriteDeadlineSetter(w)),
	}
}

// SetWriteDeadlineSetter overrides the target used for write deadlines (for
// example when w wraps a net.Conn behind a custom io.Writer). Passing nil
// disables write deadline calls on this Writer.
func (pw *Writer) SetWriteDeadlineSetter(s WriteDeadlineSetter) {
	pw.mu.Lock()
	defer pw.mu.Unlock()
	pw.writeDeadline.SetTarget(s)
}

// SetWriteTimeout configures automatic amortized write deadlines on WritePacket
// and WriteBatch. A non-positive timeout disables automatic deadlines and
// immediately clears any armed deadline on the underlying connection.
func (pw *Writer) SetWriteTimeout(timeout time.Duration) error {
	pw.mu.Lock()
	defer pw.mu.Unlock()
	if timeout <= 0 {
		pw.writeTimeout = 0
		return pw.writeDeadline.Clear()
	}
	pw.writeTimeout = timeout
	return nil
}

// RefreshWriteDeadline refreshes the amortized write deadline for timeout and
// returns the check timestamp. Callers managing their own write timeout can
// call this instead of invoking net.Conn.SetWriteDeadline before every write.
func (pw *Writer) RefreshWriteDeadline(timeout time.Duration) (time.Time, error) {
	pw.mu.Lock()
	defer pw.mu.Unlock()
	return pw.writeDeadline.Refresh(timeout)
}

// ClearWriteDeadline immediately removes any active write deadline on the
// underlying connection and resets the deadline cache.
func (pw *Writer) ClearWriteDeadline() error {
	pw.mu.Lock()
	defer pw.mu.Unlock()
	return pw.writeDeadline.Clear()
}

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
	return pw.writePacketLocked(id, data)
}

func (pw *Writer) writePacketLocked(id int32, data []byte) error {
	if pw.writeTimeout > 0 {
		if _, err := pw.writeDeadline.Refresh(pw.writeTimeout); err != nil {
			return err
		}
	}
	// Fast path for small uncompressed frames (the common Play traffic case).
	if uint32(id) < 0x80 {
		bodyLen := 1 + len(data)
		if pw.noComp {
			if bodyLen < 0x80 && 1+bodyLen <= len(pw.header) {
				pw.header[0] = byte(bodyLen)
				pw.header[1] = byte(id)
				copy(pw.header[2:], data)
				return pw.writePart(pw.header[:1+bodyLen])
			}
			if bodyLen < 0x4000 && 2+bodyLen <= len(pw.header) {
				pw.header[0] = byte(bodyLen&0x7F | 0x80)
				pw.header[1] = byte(bodyLen >> 7)
				pw.header[2] = byte(id)
				copy(pw.header[3:], data)
				return pw.writePart(pw.header[:2+bodyLen])
			}
		} else if int32(bodyLen) < pw.threshold {
			length := bodyLen + 1 // leading zero data-length byte
			if length < 0x80 && 1+length <= len(pw.header) {
				pw.header[0] = byte(length)
				pw.header[1] = 0
				pw.header[2] = byte(id)
				copy(pw.header[3:], data)
				return pw.writePart(pw.header[:1+length])
			}
			if length < 0x4000 && 2+length <= len(pw.header) {
				pw.header[0] = byte(length&0x7F | 0x80)
				pw.header[1] = byte(length >> 7)
				pw.header[2] = 0
				pw.header[3] = byte(id)
				copy(pw.header[4:], data)
				return pw.writePart(pw.header[:2+length])
			}
		}
	}

	size := VarIntLen(id) + len(data)
	if size > MaxInflatedLen {
		return ErrPacketTooLarge
	}
	bodyLen := int32(size)
	if pw.noComp || bodyLen < pw.threshold {
		length := bodyLen
		if !pw.noComp {
			length++ // compression framing adds a one-byte data length of zero
		}
		if length > MaxPacketLen {
			return ErrPacketTooLarge
		}
		header := AppendVarInt(pw.header[:0], length)
		if !pw.noComp {
			header = append(header, 0)
		}
		header = AppendVarInt(header, id)
		return pw.writeFrame(header, data)
	}

	d := acquireWriterDeflater()
	defer releaseWriterDeflater(d)
	deflated, err := d.deflateFrame(id, data)
	if err != nil {
		return err
	}
	length := VarIntLen(bodyLen) + len(deflated)
	if length > MaxPacketLen {
		return ErrPacketTooLarge
	}
	header := AppendVarInt(pw.header[:0], int32(length))
	header = AppendVarInt(header, bodyLen)
	return pw.writeFrame(header, deflated)
}

const (
	initialBatchBufferSize = 4 << 10
	batchBufferSize        = 64 << 10
)

func nextBatchCap(needed int) int {
	c := initialBatchBufferSize
	for c < needed && c < batchBufferSize {
		c <<= 1
	}
	if c > batchBufferSize {
		c = batchBufferSize
	}
	return c
}

// WriteBatch groups consecutive frames into bounded writes. Each packet
// retains its own length, ID and compression stream. Large frames can go
// directly to the underlying writer without growing the scratch buffer.
func (pw *Writer) WriteBatch(packets []Packet) error {
	pw.mu.Lock()
	defer pw.mu.Unlock()
	if len(packets) == 0 {
		return nil
	}
	if len(packets) == 1 {
		return pw.writePacketLocked(packets[0].ID, packets[0].Data)
	}
	if pw.writeTimeout > 0 {
		if _, err := pw.writeDeadline.Refresh(pw.writeTimeout); err != nil {
			return err
		}
	}

	var buf []byte
	if pw.batch != nil {
		buf = pw.batch[:0]
	} else {
		// Small grouped writes fit in the embedded header scratch without
		// allocating a separate batch buffer on the heap.
		buf = pw.header[:0]
	}

	ensureSpace := func(frameSize int) error {
		if len(buf) != 0 && len(buf)+frameSize > batchBufferSize {
			if err := pw.writePart(buf); err != nil {
				return err
			}
			buf = buf[:0]
		}
		if len(buf)+frameSize > cap(buf) {
			nextCap := nextBatchCap(len(buf) + frameSize)
			nb := make([]byte, len(buf), nextCap)
			copy(nb, buf)
			pw.batch = nb
			buf = nb
		}
		return nil
	}

	var defl *writerDeflater
	defer func() {
		if defl != nil {
			releaseWriterDeflater(defl)
		}
	}()

	for _, pkt := range packets {
		idLen := VarIntLen(pkt.ID)
		size := idLen + len(pkt.Data)
		if size > MaxInflatedLen {
			return ErrPacketTooLarge
		}
		bodyLen := int32(size)
		if pw.noComp || bodyLen < pw.threshold {
			length := bodyLen
			if !pw.noComp {
				length++ // compression framing adds a one-byte data length of zero
			}
			if length > MaxPacketLen {
				return ErrPacketTooLarge
			}
			hdrLen := VarIntLen(length) + idLen
			if !pw.noComp {
				hdrLen++
			}
			frameSize := hdrLen + len(pkt.Data)
			if frameSize > batchBufferSize {
				if len(buf) != 0 {
					if err := pw.writePart(buf); err != nil {
						return err
					}
					buf = buf[:0]
				}
				hdr := AppendVarInt(pw.header[:0], length)
				if !pw.noComp {
					hdr = append(hdr, 0)
				}
				hdr = AppendVarInt(hdr, pkt.ID)
				if err := pw.writeFrame(hdr, pkt.Data); err != nil {
					return err
				}
				continue
			}
			if err := ensureSpace(frameSize); err != nil {
				return err
			}
			if uint32(length) < 0x80 && uint32(pkt.ID) < 0x80 {
				if pw.noComp {
					buf = append(buf, byte(length), byte(pkt.ID))
				} else {
					buf = append(buf, byte(length), 0, byte(pkt.ID))
				}
			} else {
				buf = AppendVarInt(buf, length)
				if !pw.noComp {
					buf = append(buf, 0)
				}
				buf = AppendVarInt(buf, pkt.ID)
			}
			buf = append(buf, pkt.Data...)
			continue
		}

		if defl == nil {
			defl = acquireWriterDeflater()
		}
		deflated, err := defl.deflateFrame(pkt.ID, pkt.Data)
		if err != nil {
			return err
		}
		length := VarIntLen(bodyLen) + len(deflated)
		if length > MaxPacketLen {
			return ErrPacketTooLarge
		}
		frameSize := VarIntLen(int32(length)) + length
		if frameSize > batchBufferSize {
			if len(buf) != 0 {
				if err := pw.writePart(buf); err != nil {
					return err
				}
				buf = buf[:0]
			}
			hdr := AppendVarInt(pw.header[:0], int32(length))
			hdr = AppendVarInt(hdr, bodyLen)
			if err := pw.writeFrame(hdr, deflated); err != nil {
				return err
			}
			continue
		}
		if err := ensureSpace(frameSize); err != nil {
			return err
		}
		buf = AppendVarInt(buf, int32(length))
		buf = AppendVarInt(buf, bodyLen)
		buf = append(buf, deflated...)
	}
	if len(buf) != 0 {
		return pw.writePart(buf)
	}
	return nil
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
		err = io.ErrShortWrite
	}
	if err != nil {
		pw.writeDeadline.Invalidate()
	}
	return err
}

// Buffer helpers to build packet bodies without imports.
type Buffer struct {
	bytes.Buffer
}

func (b *Buffer) VarInt(v int32) {
	u := uint32(v)
	if u < 0x80 {
		_ = b.WriteByte(byte(u))
		return
	}
	var encoded [5]byte
	_, _ = b.Write(AppendVarInt(encoded[:0], v))
}

func (b *Buffer) Long(v int64) {
	var encoded [8]byte
	binary.BigEndian.PutUint64(encoded[:], uint64(v))
	_, _ = b.Write(encoded[:])
}

func (b *Buffer) VarLong(v int64) {
	u := uint64(v)
	if u < 0x80 {
		_ = b.WriteByte(byte(u))
		return
	}
	var encoded [10]byte
	_, _ = b.Write(appendVarLong(encoded[:0], v))
}

func (b *Buffer) String(s string) {
	if len(s) > MaxStringLen {
		return
	}
	b.VarInt(int32(len(s)))
	_, _ = b.WriteString(s)
}

func (b *Buffer) UShort(v uint16) {
	var encoded [2]byte
	binary.BigEndian.PutUint16(encoded[:], v)
	_, _ = b.Write(encoded[:])
}

func (b *Buffer) UUID(v [16]byte) {
	_, _ = b.Write(v[:])
}

func (b *Buffer) Byte(v byte) {
	_ = b.WriteByte(v)
}

func (b *Buffer) Bool(v bool) {
	if v {
		_ = b.WriteByte(1)
		return
	}
	_ = b.WriteByte(0)
}

func (b *Buffer) Int(v int32) {
	var encoded [4]byte
	binary.BigEndian.PutUint32(encoded[:], uint32(v))
	_, _ = b.Write(encoded[:])
}

func (b *Buffer) Short(v int16) {
	var encoded [2]byte
	binary.BigEndian.PutUint16(encoded[:], uint16(v))
	_, _ = b.Write(encoded[:])
}

func (b *Buffer) Float(v float32) {
	var encoded [4]byte
	binary.BigEndian.PutUint32(encoded[:], math.Float32bits(v))
	_, _ = b.Write(encoded[:])
}

func (b *Buffer) Double(v float64) {
	var encoded [8]byte
	binary.BigEndian.PutUint64(encoded[:], math.Float64bits(v))
	_, _ = b.Write(encoded[:])
}

// Position appends a packed BlockPos long.
func (b *Buffer) Position(x, y, z int32) {
	var encoded [8]byte
	binary.BigEndian.PutUint64(encoded[:], EncodePosition(x, y, z))
	_, _ = b.Write(encoded[:])
}

// Raw appends raw bytes to the packet body.
func (b *Buffer) Raw(p []byte) { _, _ = b.Write(p) }

const (
	readerSlabSize    = 1024
	readerSlabMaxItem = 256
)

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
	slab              []byte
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

func (pr *Reader) handleReadError(err error) error {
	var ne net.Error
	if !errors.As(err, &ne) || !ne.Timeout() {
		pr.lengthN, pr.frameN, pr.frame = 0, 0, nil
	}
	return err
}

// allocPayload copies payload into caller-owned memory. Small payloads are
// carved from a bounded slab with cap==len so callers cannot overwrite
// adjacent packets via append, and large payloads allocate directly.
func (pr *Reader) allocPayload(src []byte) []byte {
	n := len(src)
	if n == 0 {
		return emptyPacketData
	}
	if n <= readerSlabMaxItem {
		if len(pr.slab) < n {
			pr.slab = make([]byte, readerSlabSize)
		}
		out := pr.slab[:n:n]
		pr.slab = pr.slab[n:]
		copy(out, src)
		return out
	}
	out := make([]byte, n)
	copy(out, src)
	return out
}

func (pr *Reader) readLengthBuffered(b *bufio.Reader) (int, error) {
	if pr.lengthN == 0 {
		first, err := b.ReadByte()
		if err != nil {
			return 0, pr.handleReadError(err)
		}
		if first < 0x80 {
			if first == 0 {
				return 0, io.ErrUnexpectedEOF
			}
			return int(first), nil
		}
		pr.length[0] = first
		pr.lengthN = 1
	}
	for {
		c, err := b.ReadByte()
		if err != nil {
			return 0, pr.handleReadError(err)
		}
		pr.length[pr.lengthN] = c
		pr.lengthN++
		if c&0x80 != 0 {
			if pr.lengthN == len(pr.length) {
				pr.lengthN = 0
				return 0, ErrPacketTooLarge
			}
			continue
		}
		length, _, err := ReadVarIntFromBytes(pr.length[:pr.lengthN])
		pr.lengthN = 0
		if err != nil {
			return 0, err
		}
		if length == 0 {
			return 0, io.ErrUnexpectedEOF
		}
		return int(length), nil
	}
}

// readFrame retains only interrupted deadline reads. Terminal I/O errors and
// malformed lengths keep their previous behavior and discard partial state.
func (pr *Reader) readFrame() ([]byte, error) {
	source := pr.r
	if pr.buffered != nil {
		source = pr.buffered
	}
	if pr.frame == nil {
		var length int
		if pr.buffered != nil {
			var err error
			length, err = pr.readLengthBuffered(pr.buffered)
			if err != nil {
				return nil, err
			}
		} else {
			for {
				n, err := io.ReadFull(source, pr.length[pr.lengthN:pr.lengthN+1])
				pr.lengthN += n
				if err != nil {
					return nil, pr.handleReadError(err)
				}
				if pr.length[pr.lengthN-1]&0x80 != 0 {
					if pr.lengthN == len(pr.length) {
						pr.lengthN = 0
						return nil, ErrPacketTooLarge
					}
					continue
				}
				v, _, err := ReadVarIntFromBytes(pr.length[:pr.lengthN])
				pr.lengthN = 0
				if err != nil {
					return nil, err
				}
				if v == 0 {
					return nil, io.ErrUnexpectedEOF
				}
				length = int(v)
				break
			}
		}
		pr.frame = make([]byte, length)
	}
	n, err := io.ReadFull(source, pr.frame[pr.frameN:])
	pr.frameN += n
	if err != nil {
		return nil, pr.handleReadError(err)
	}
	raw := pr.frame
	pr.frame, pr.frameN = nil, 0
	return raw, nil
}

func (pr *Reader) decodeFrame(raw []byte, copyUncompressed bool) (Packet, error) {
	if pr.threshold < 0 {
		id, n, err := ReadVarIntFromBytes(raw)
		if err != nil {
			return Packet{}, err
		}
		payload := raw[n:]
		if copyUncompressed {
			payload = pr.allocPayload(payload)
		}
		return Packet{ID: id, Data: payload}, nil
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
		payload := body[m:]
		if copyUncompressed {
			payload = pr.allocPayload(payload)
		}
		return Packet{ID: id, Data: payload}, nil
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

func (pr *Reader) ReadPacket() (Packet, error) {
	if pr.buffered != nil && pr.frame == nil {
		length, err := pr.readLengthBuffered(pr.buffered)
		if err != nil {
			return Packet{}, err
		}
		if length <= pr.buffered.Buffered() {
			raw, err := pr.buffered.Peek(length)
			if err == nil {
				pkt, decErr := pr.decodeFrame(raw, true)
				_, _ = pr.buffered.Discard(length)
				return pkt, decErr
			}
		}
		pr.frame = make([]byte, length)
		n, err := io.ReadFull(pr.buffered, pr.frame)
		pr.frameN = n
		if err != nil {
			return Packet{}, pr.handleReadError(err)
		}
		raw := pr.frame
		pr.frame, pr.frameN = nil, 0
		return pr.decodeFrame(raw, false)
	}
	raw, err := pr.readFrame()
	if err != nil {
		return Packet{}, err
	}
	return pr.decodeFrame(raw, false)
}

// PacketReader reads fields sequentially from packet data.
type PacketReader struct {
	data []byte
	off  int
}

func NewPacketReader(data []byte) *PacketReader {
	return &PacketReader{data: data}
}

func (r *PacketReader) VarInt() (int32, error) {
	if r.off >= len(r.data) {
		return 0, io.EOF
	}
	b0 := r.data[r.off]
	if b0 < 0x80 {
		r.off++
		return int32(b0), nil
	}
	var result uint32
	var shift uint
	for i := 0; i < 5; i++ {
		if r.off >= len(r.data) {
			return 0, io.EOF
		}
		b := r.data[r.off]
		r.off++
		result |= uint32(b&0x7F) << shift
		shift += 7
		if b&0x80 == 0 {
			return int32(result), nil
		}
	}
	return 0, ErrVarIntTooBig
}

func (r *PacketReader) VarLong() (int64, error) {
	if r.off >= len(r.data) {
		return 0, io.EOF
	}
	b0 := r.data[r.off]
	if b0 < 0x80 {
		r.off++
		return int64(b0), nil
	}
	var result uint64
	var shift uint
	for i := 0; i < 10; i++ {
		if r.off >= len(r.data) {
			return 0, io.EOF
		}
		b := r.data[r.off]
		r.off++
		result |= uint64(b&0x7F) << shift
		shift += 7
		if b&0x80 == 0 {
			return int64(result), nil
		}
	}
	return 0, ErrVarIntTooBig
}

func (r *PacketReader) String() (string, error) {
	n, err := r.VarInt()
	if err != nil {
		return "", err
	}
	if n < 0 || n > MaxStringLen {
		return "", ErrStringTooLong
	}
	if n == 0 {
		return "", nil
	}
	rem := len(r.data) - r.off
	if rem == 0 {
		return "", io.EOF
	}
	if rem < int(n) {
		r.off = len(r.data)
		return "", io.ErrUnexpectedEOF
	}
	s := string(r.data[r.off : r.off+int(n)])
	r.off += int(n)
	return s, nil
}

func (r *PacketReader) UShort() (uint16, error) {
	rem := len(r.data) - r.off
	if rem < 2 {
		r.off = len(r.data)
		if rem == 0 {
			return 0, io.EOF
		}
		return 0, io.ErrUnexpectedEOF
	}
	v := binary.BigEndian.Uint16(r.data[r.off : r.off+2])
	r.off += 2
	return v, nil
}

func (r *PacketReader) Long() (int64, error) {
	rem := len(r.data) - r.off
	if rem < 8 {
		r.off = len(r.data)
		if rem == 0 {
			return 0, io.EOF
		}
		return 0, io.ErrUnexpectedEOF
	}
	v := int64(binary.BigEndian.Uint64(r.data[r.off : r.off+8]))
	r.off += 8
	return v, nil
}

func (r *PacketReader) UUID() ([16]byte, error) {
	var id [16]byte
	rem := len(r.data) - r.off
	if rem < 16 {
		copy(id[:], r.data[r.off:])
		r.off = len(r.data)
		if rem == 0 {
			return id, io.EOF
		}
		return id, io.ErrUnexpectedEOF
	}
	copy(id[:], r.data[r.off:r.off+16])
	r.off += 16
	return id, nil
}

func (r *PacketReader) Byte() (byte, error) {
	if r.off >= len(r.data) {
		return 0, io.EOF
	}
	b := r.data[r.off]
	r.off++
	return b, nil
}

func (r *PacketReader) Bool() (bool, error) {
	b, err := r.Byte()
	if err != nil {
		return false, err
	}
	switch b {
	case 0:
		return false, nil
	case 1:
		return true, nil
	default:
		return false, ErrBoolInvalid
	}
}

func (r *PacketReader) Int() (int32, error) {
	rem := len(r.data) - r.off
	if rem < 4 {
		r.off = len(r.data)
		if rem == 0 {
			return 0, io.EOF
		}
		return 0, io.ErrUnexpectedEOF
	}
	v := int32(binary.BigEndian.Uint32(r.data[r.off : r.off+4]))
	r.off += 4
	return v, nil
}

func (r *PacketReader) Short() (int16, error) {
	v, err := r.UShort()
	return int16(v), err
}

func (r *PacketReader) Float() (float32, error) {
	rem := len(r.data) - r.off
	if rem < 4 {
		r.off = len(r.data)
		if rem == 0 {
			return 0, io.EOF
		}
		return 0, io.ErrUnexpectedEOF
	}
	v := math.Float32frombits(binary.BigEndian.Uint32(r.data[r.off : r.off+4]))
	r.off += 4
	return v, nil
}

func (r *PacketReader) Double() (float64, error) {
	rem := len(r.data) - r.off
	if rem < 8 {
		r.off = len(r.data)
		if rem == 0 {
			return 0, io.EOF
		}
		return 0, io.ErrUnexpectedEOF
	}
	v := math.Float64frombits(binary.BigEndian.Uint64(r.data[r.off : r.off+8]))
	r.off += 8
	return v, nil
}

// Position reads a packed BlockPos long.
func (r *PacketReader) Position() (x, y, z int32, err error) {
	v, err := r.Long()
	if err != nil {
		return 0, 0, 0, err
	}
	x, y, z = DecodePosition(uint64(v))
	return x, y, z, nil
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
	rem := len(r.data) - r.off
	if rem < 4 {
		r.off = len(r.data)
		if rem == 0 {
			return 0, 0, 0, io.EOF
		}
		return 0, 0, 0, io.ErrUnexpectedEOF
	}
	raw := r.data[r.off : r.off+4]
	r.off += 4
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
	br := bytes.NewReader(r.data[r.off:])
	name, val, err := nbt.ReadNamed(br)
	r.off = len(r.data) - br.Len()
	return name, val, err
}

// UnnamedTag reads one network NBT value and leaves any following bytes unread.
func (r *PacketReader) UnnamedTag() (any, error) {
	br := bytes.NewReader(r.data[r.off:])
	val, err := nbt.ReadUnnamed(br)
	r.off = len(r.data) - br.Len()
	return val, err
}

func (r *PacketReader) Read(n int) ([]byte, error) {
	if n == 0 {
		return []byte{}, nil
	}
	rem := len(r.data) - r.off
	if rem == 0 {
		return nil, io.EOF
	}
	if rem < n {
		r.off = len(r.data)
		return nil, io.ErrUnexpectedEOF
	}
	buf := make([]byte, n)
	copy(buf, r.data[r.off:r.off+n])
	r.off += n
	return buf, nil
}

func (r *PacketReader) Remaining() int { return len(r.data) - r.off }
