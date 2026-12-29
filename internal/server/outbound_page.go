package server

// Most connections only need a few queued packets. Keep a small channel
// for the normal producer/writer handoff and allocate further pages
// only when that channel fills. Admission counts every page and the
// packets already held by the socket writer against the same limits.
const (
	outboundPageSize    = 128
	outboundPagePoolCap = 256 // <= 3 MiB worst-case retained overflow pages
)

type outboundPage struct {
	next    *outboundPage
	n       int
	packets [outboundPageSize]sendPkt
}

var outboundPagePool = make(chan *outboundPage, outboundPagePoolCap)

func getOutboundPage() *outboundPage {
	select {
	case p := <-outboundPagePool:
		return p
	default:
		return new(outboundPage)
	}
}

func putOutboundPage(p *outboundPage) {
	clear(p.packets[:p.n])
	p.next = nil
	p.n = 0
	select {
	case outboundPagePool <- p:
	default:
	}
}

// Called with outMu after the budget check. Once an older page exists,
// a new packet must follow it even if the channel has space again.
func (sess *Session) pushOutboundLocked(pkt sendPkt) bool {
	tail := sess.outLast
	if tail == nil {
		select {
		case sess.sendCh <- pkt:
			return true
		default:
		}
		if cap(sess.sendCh) < outboundPageSize || sess.outPacketLimit <= cap(sess.sendCh) {
			return false
		}
		tail = getOutboundPage()
		sess.outFirst = tail
		sess.outLast = tail
	} else if tail.n == len(tail.packets) {
		tail.next = getOutboundPage()
		tail = tail.next
		sess.outLast = tail
	}
	tail.packets[tail.n] = pkt
	tail.n++
	return true
}

// Only the sole consumer refills the empty channel. Every page fits
// and outMu excludes all producers, so these sends cannot block. Drop
// the page immediately, including after terminal writes and failures.
func (sess *Session) refillOutboundLocked() {
	p := sess.outFirst
	if p == nil || len(sess.sendCh) != 0 {
		return
	}
	for i := 0; i < p.n; i++ {
		sess.sendCh <- p.packets[i]
	}
	sess.outFirst = p.next
	if p.next == nil {
		sess.outLast = nil
	}
	putOutboundPage(p)
}
