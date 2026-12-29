package server

import (
	"errors"
	"log"
	"net"
	"time"

	"mc-go/internal/protocol"
)

// ErrOutboundLimit means the peer was disconnected because retaining another
// ordered packet would exceed its outbound budget. Callers never need to wait
// for that peer to read from its socket.
var ErrOutboundLimit = errors.New("client outbound budget exceeded")

const (
	// The count bound is generous: a survival view with dozens of tracked
	// mobs emits hundreds of small packets per tick, while vanilla's netty
	// queue is unbounded. The byte budget is the memory guard.
	defaultOutboundPackets = 4096
	defaultOutboundBytes   = 8 << 20
	defaultWriteTimeout    = 5 * time.Second
)

// initOutbound runs before publishing the session to broadcasters.
func (sess *Session) initOutbound() {
	sess.outPacketLimit = defaultOutboundPackets
	sess.outByteLimit = defaultOutboundBytes
	sess.writeTimeout = defaultWriteTimeout
	if s := sess.server; s != nil {
		if s.OutboundPacketLimit > 0 {
			sess.outPacketLimit = s.OutboundPacketLimit
		}
		if s.OutboundByteLimit > 0 {
			sess.outByteLimit = s.OutboundByteLimit
		}
		if s.WriteTimeout > 0 {
			sess.writeTimeout = s.WriteTimeout
		}
	}
	sess.sendCh = make(chan sendPkt, min(sess.outPacketLimit, outboundPageSize))
}

// closeQueue aborts outbound work and unblocks both network goroutines. The
// channel itself stays open: concurrent producers cannot send to a closed
// channel. Only disconnected sessions discard queued packets.
func (sess *Session) closeQueue() {
	sess.outMu.Lock()
	sess.closeQueueLocked()
	sess.outMu.Unlock()
	if sess.conn != nil {
		_ = sess.conn.Close()
	}
}

func (sess *Session) closeQueueLocked() {
	sess.discardTrackingLocked()
	sess.closing.Store(true)
	sess.closeOnce.Do(func() { close(sess.done) })
}

// write admits one packet without waiting for either queue space or network
// progress. Once admission fails the connection closes, since continuing after
// an omitted game-state packet would leave the client's state inconsistent.
func (sess *Session) write(id int32, data []byte) error {
	if sess.suppressContainerUpdates.Load() {
		ids := sess.ids()
		switch id {
		case ids.PlayContainerContent, ids.PlayContainerSlot, ids.PlaySetCarriedItem, ids.PlaySetCursorItem:
			return nil
		}
	}
	return sess.writePacket(sendPkt{id: id, data: data})
}

func (sess *Session) writePacket(pkt sendPkt) error {
	projected, err := sess.projectJavaOutbound(pkt.id, pkt.data)
	if err != nil {
		if !errors.Is(err, ErrJavaUnsupportedCosmetic) {
			log.Printf("%s dropped: outbound packet 0x%02x: %v", sess.getName(), pkt.id, err)
			sess.closeQueue()
		}
		return err
	}
	pkt.data = projected
	pkt.charge = int64(len(projected)) + int64(protocol.VarIntLen(pkt.id))
	return sess.enqueue(pkt)
}

func (sess *Session) writePlayOnly(id int32, data []byte) error {
	return sess.enqueue(sendPkt{id: id, data: data, charge: int64(len(data) + protocol.VarIntLen(id)), playOnly: true})
}

func (sess *Session) disconnectPlayAfterWrite(reason component) {
	id, data := sess.ids().PlayDisconnect, reason.content()
	_ = sess.enqueue(sendPkt{
		id: id, data: data, charge: int64(len(data) + protocol.VarIntLen(id)),
		playOnly: true, closeAfter: true,
	})
}

func (sess *Session) enqueue(pkt sendPkt) error {
	sess.outMu.Lock()
	if sess.outTerminal || pkt.playOnly && sess.state.Load() != StatePlay {
		sess.outMu.Unlock()
		return net.ErrClosed
	}
	select {
	case <-sess.done:
		sess.outMu.Unlock()
		return net.ErrClosed
	default:
	}
	packetLimit, byteLimit := sess.outPacketLimit, sess.outByteLimit
	if packetLimit <= 0 {
		packetLimit = defaultOutboundPackets
	}
	if byteLimit <= 0 {
		byteLimit = defaultOutboundBytes
	}
	if sess.outPackets < packetLimit && pkt.charge <= byteLimit-sess.outBytes && sess.admitOutboundLocked(pkt) {
		sess.outPackets++
		sess.outBytes += pkt.charge
		if pkt.closeAfter {
			sess.outTerminal = true
			sess.state.Store(stateDisconnecting)
			sess.closing.Store(true)
		}
		sess.outMu.Unlock()
		return nil
	}
	// Seal admission before releasing the lock so no producer can queue a
	// later packet after an earlier packet was rejected.
	if !sess.closing.Load() {
		log.Printf("%s dropped: %v (%d packets, %d bytes queued)", sess.getName(), ErrOutboundLimit, sess.outPackets, sess.outBytes)
	}
	sess.closeQueueLocked()
	sess.outMu.Unlock()
	if sess.conn != nil {
		_ = sess.conn.Close()
	}
	return ErrOutboundLimit
}

// writeBatch projects and admits an ordered slice of packets under one queue
// lock, preserving per-packet container suppression, Java outbound projection,
// budget enforcement, terminal checks, and tracking-write semantics. It may
// compact pkts in place.
func (sess *Session) writeBatch(pkts []sendPkt) error {
	if len(pkts) == 0 {
		return nil
	}
	suppress := sess.suppressContainerUpdates.Load()
	var ids ProtoIDs
	if suppress {
		ids = sess.ids()
	}
	out := pkts[:0]
	for i := range pkts {
		pkt := pkts[i]
		if suppress {
			switch pkt.id {
			case ids.PlayContainerContent, ids.PlayContainerSlot, ids.PlaySetCarriedItem, ids.PlaySetCursorItem:
				continue
			}
		}
		projected, err := sess.projectJavaOutbound(pkt.id, pkt.data)
		if err != nil {
			if !errors.Is(err, ErrJavaUnsupportedCosmetic) {
				if len(out) > 0 {
					if eqErr := sess.enqueueBatch(out); eqErr != nil {
						return eqErr
					}
				}
				log.Printf("%s dropped: outbound packet 0x%02x: %v", sess.getName(), pkt.id, err)
				sess.closeQueue()
				return err
			}
			continue
		}
		pkt.data = projected
		pkt.charge = int64(len(projected)) + int64(protocol.VarIntLen(pkt.id))
		out = append(out, pkt)
	}
	return sess.enqueueBatch(out)
}

func (sess *Session) enqueueBatch(pkts []sendPkt) error {
	if len(pkts) == 0 {
		return nil
	}
	sess.outMu.Lock()
	if sess.outTerminal {
		sess.outMu.Unlock()
		return net.ErrClosed
	}
	select {
	case <-sess.done:
		sess.outMu.Unlock()
		return net.ErrClosed
	default:
	}
	packetLimit, byteLimit := sess.outPacketLimit, sess.outByteLimit
	if packetLimit <= 0 {
		packetLimit = defaultOutboundPackets
	}
	if byteLimit <= 0 {
		byteLimit = defaultOutboundBytes
	}
	for i := range pkts {
		pkt := pkts[i]
		if sess.outTerminal || pkt.playOnly && sess.state.Load() != StatePlay {
			sess.outMu.Unlock()
			return net.ErrClosed
		}
		if sess.outPackets < packetLimit && pkt.charge <= byteLimit-sess.outBytes && sess.admitOutboundLocked(pkt) {
			sess.outPackets++
			sess.outBytes += pkt.charge
			if pkt.closeAfter {
				sess.outTerminal = true
				sess.state.Store(stateDisconnecting)
				sess.closing.Store(true)
			}
			continue
		}
		// Seal admission before releasing the lock so no producer can queue a
		// later packet after an earlier packet was rejected.
		if !sess.closing.Load() {
			log.Printf("%s dropped: %v (%d packets, %d bytes queued)", sess.getName(), ErrOutboundLimit, sess.outPackets, sess.outBytes)
		}
		sess.closeQueueLocked()
		sess.outMu.Unlock()
		if sess.conn != nil {
			_ = sess.conn.Close()
		}
		return ErrOutboundLimit
	}
	sess.outMu.Unlock()
	return nil
}

func (sess *Session) retireOutbound(pkt sendPkt) {
	charge := pkt.charge
	if f := pkt.future; f != nil {
		f.mu.Lock()
		charge = f.charge
		f.retired = true
		f.data = nil
	}
	sess.outMu.Lock()
	sess.outPackets--
	sess.outBytes -= charge
	sess.refillOutboundLocked()
	sess.outMu.Unlock()
	if f := pkt.future; f != nil {
		f.mu.Unlock()
		f.Cancel()
	}
}

// writeLoop is the sole FIFO consumer. On every exit it releases queued
// payloads; a write error also closes the connection to wake its read loop.
func (sess *Session) writeLoop() {
	defer sess.wg.Done()
	var halfClosed bool
	var batch []sendPkt
	retireBatch := func() {
		for _, pkt := range batch {
			sess.retireOutbound(pkt)
		}
		clear(batch)
		batch = batch[:0]
	}
	defer func() {
		if !halfClosed {
			sess.closeQueue()
		}
		retireBatch()
		for {
			select {
			case pkt := <-sess.sendCh:
				sess.retireOutbound(pkt)
			default:
				return
			}
		}
	}()
	for {
		select {
		case <-sess.done:
			return
		case pkt := <-sess.sendCh:
			select {
			case <-sess.done:
				sess.retireOutbound(pkt)
				return
			default:
			}
			// A chunk group may wait for its end marker and all futures
			// before starting the client's rate measurement. Small Play packets
			// only share a write with work already admitted to this FIFO.
			ordinary := sess.smallPlayPacket(&pkt)
			if len(batch) != 0 {
				joins := ordinary
				if batch[0].chunkStart {
					joins = pkt.id == sess.ver.IDs.PlayChunkData || pkt.id == sess.ver.IDs.PlayChunkBatchDone
				}
				// A delivery receipt, threshold switch, terminal packet or
				// unrelated packet in a chunk group keeps its exact FIFO position.
				if !joins {
					if !sess.writeGroup(batch) {
						sess.retireOutbound(pkt)
						return
					}
					retireBatch()
				}
			}
			if pkt.chunkStart || len(batch) != 0 || ordinary && len(sess.sendCh) > 0 {
				batch = append(batch, pkt)
				full := len(batch) >= maxPlayWriteGroup || len(sess.sendCh) == 0
				if batch[0].chunkStart {
					full = pkt.id == sess.ver.IDs.PlayChunkBatchDone || len(batch) >= maxChunkBatch+2
					// Only an open chunk batch waits for another packet
					// without first retiring the ones it already has.
					if !full && len(sess.sendCh) == 0 {
						sess.outMu.Lock()
						sess.refillOutboundLocked()
						sess.outMu.Unlock()
					}
				}
				if full {
					if !sess.writeGroup(batch) {
						return
					}
					retireBatch()
				}
				continue
			}
			if !sess.applyOne(pkt) {
				return
			}
			if pkt.closeAfter || pkt.terminal || pkt.id == sess.ids().PlayDisconnect {
				sess.outMu.Lock()
				sess.outTerminal = true
				// Half-closing the TCP socket leaves the read side open.
				// No packets can be delivered after this disconnect.
				sess.discardTrackingLocked()
				sess.outMu.Unlock()
				halfClosed = sess.finishTerminalWrite()
				return
			}
		}
	}
}

// Limit ordinary groups both by count and frame size. These limits
// never change admission or require a timer to wake an idle writer.
const maxPlayWriteGroup = 64

func (sess *Session) smallPlayPacket(p *sendPkt) bool {
	return len(p.data) <= 512 && sess.plainPlayPacket(p)
}

// plainPlayPacket reports a Play packet whose bytes are ready and whose write
// nothing observes. It can wait in the tail for the end of a frame.
func (sess *Session) plainPlayPacket(p *sendPkt) bool {
	return !p.chunkStart && p.future == nil && p.setThreshold == nil &&
		p.probe == nil && p.delivered == nil && p.writtenAt == nil && !p.closeAfter && !p.terminal &&
		sess.state.Load() == StatePlay && p.id != sess.ver.IDs.PlayDisconnect &&
		p.id != sess.ver.IDs.PlayChunkData && p.id != sess.ver.IDs.PlayChunkBatchDone
}

// writeGroup keeps all uncompressed packet charges active until the
// socket write completes. Never hold the writer lock or start the network
// deadline while waiting for the immutable snapshots.
func (sess *Session) writeGroup(batch []sendPkt) bool {
	var frames [max(maxChunkBatch+2, maxPlayWriteGroup)]protocol.Packet
	for i, pkt := range batch {
		data := pkt.data
		if pkt.future != nil {
			var err error
			if data, err = pkt.future.wait(sess.done); err != nil {
				return false
			}
		}
		frames[i] = protocol.Packet{ID: pkt.id, Data: data}
	}
	sess.wmu.Lock()
	defer sess.wmu.Unlock()
	started, err := sess.startWrite()
	if err != nil {
		return false
	}
	if err := sess.pw.WriteBatch(frames[:len(batch)]); err != nil {
		if !sess.closing.Load() {
			log.Printf("%s dropped: write packet group after %v: %v", sess.getName(), time.Since(started).Round(time.Millisecond), err)
		}
		return false
	}
	return true
}

func (sess *Session) startWrite() (time.Time, error) {
	timeout := sess.writeTimeout
	if timeout <= 0 {
		timeout = defaultWriteTimeout
	}
	return sess.pw.RefreshWriteDeadline(timeout)
}

// Closing the whole TCP connection with unread input can reset the stream.
// Send the write-side EOF first and bound the reader's wait for the peer.
func (sess *Session) finishTerminalWrite() bool {
	conn, ok := sess.conn.(interface{ CloseWrite() error })
	if !ok {
		return false
	}
	timeout := sess.writeTimeout
	if timeout <= 0 {
		timeout = defaultWriteTimeout
	}
	if err := sess.conn.SetReadDeadline(time.Now().Add(timeout)); err != nil {
		return false
	}
	return conn.CloseWrite() == nil
}

func (sess *Session) applyOne(pkt sendPkt) bool {
	defer sess.retireOutbound(pkt)
	if pkt.future != nil {
		data, err := pkt.future.wait(sess.done)
		if err != nil {
			return false
		}
		pkt.data = data
	}
	sess.wmu.Lock()
	defer sess.wmu.Unlock()
	if pkt.setThreshold != nil {
		sess.pw.SetThreshold(*pkt.setThreshold)
		return true
	}
	started, err := sess.startWrite()
	if err != nil {
		return false
	}
	if pkt.probe != nil {
		if sess.keepAlive.Load() != pkt.probe {
			return true // the phase stopped while this challenge was queued
		}
		pkt.probe.writing.Store(true)
	}
	if err := sess.pw.WritePacket(pkt.id, pkt.data); err != nil {
		if !sess.closing.Load() {
			log.Printf("%s dropped: write packet 0x%02x after %v: %v", sess.getName(), pkt.id, time.Since(started).Round(time.Millisecond), err)
		}
		return false
	}
	if pkt.writtenAt != nil {
		pkt.writtenAt <- time.Now()
	}
	if pkt.delivered != nil {
		close(pkt.delivered)
	}
	return true
}

// Compression changes use the same bounded FIFO as packets, preserving the
// Set Compression / framed-packet boundary even under concurrent broadcasts.
func (sess *Session) setWriteThreshold(n int32) {
	v := n
	_ = sess.enqueue(sendPkt{setThreshold: &v})
}

// flush waits for admitted work to finish, including the active write. Its
// accounting is updated after serialization, so dequeueing is never mistaken
// for successful delivery. Short-lived status/login replies use this before
// closing their connection.
func (sess *Session) flush(timeout time.Duration) {
	sess.outMu.Lock()
	sess.releaseTrackingLocked()
	sess.outMu.Unlock()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		sess.outMu.Lock()
		drained := sess.outPackets == 0
		sess.outMu.Unlock()
		if drained {
			return
		}
		select {
		case <-sess.done:
			return
		case <-timer.C:
			return
		case <-tick.C:
		}
	}
}
