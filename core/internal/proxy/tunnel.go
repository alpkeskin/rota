package proxy

import (
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"syscall"
)

// BidirectionalCopy copies data between client and upstream in both directions
// concurrently. It returns when either direction encounters an error or EOF.
// On Linux with raw TCP sockets, it attempts splice(2) for zero-copy transfer
// before falling back to io.Copy.
func BidirectionalCopy(client, upstream net.Conn) error {
	_, err := BidirectionalCopyCount(client, upstream)
	return err
}

// BidirectionalCopyCount is BidirectionalCopy that also reports how many bytes
// came from upstream (and were written to the client).
func BidirectionalCopyCount(client, upstream net.Conn) (int64, error) {
	var wg sync.WaitGroup
	var clientErr, upstreamErr error
	var fromUpstream int64
	var trace tunnelTrace

	wg.Add(2)

	// upstream → client
	go func() {
		defer wg.Done()
		fromUpstream, clientErr = copyOneDirection(client, upstream, SideClient, SideUpstream, trace.upstreamSent)
		clientErr = trace.mark(clientErr)
		// When upstream closes or errors, half-close the client write side
		// so the client knows there's no more data coming.
		if tc, ok := client.(interface{ CloseWrite() error }); ok {
			tc.CloseWrite() //nolint:errcheck
		}
	}()

	// client → upstream
	go func() {
		defer wg.Done()
		upstreamErr = trace.copyFromClient(upstream, client)
		// When client closes or errors, half-close the upstream write side.
		if tc, ok := upstream.(interface{ CloseWrite() error }); ok {
			tc.CloseWrite() //nolint:errcheck
		}
	}()

	wg.Wait()

	// Prefer an error from the upstream side: that is the one that says
	// something about the proxy. Otherwise keep the old order.
	return fromUpstream, pickTunnelError(clientErr, upstreamErr)
}

// tunnelTrace follows who spoke when in a tunnel. It exists for one case: a
// reset after the TLS handshake. The handshake alone brings a few kilobytes
// from upstream, so a byte count can't tell it from an answered request.
type tunnelTrace struct {
	tls        atomic.Bool  // the client opened with a TLS handshake record
	clientDone atomic.Bool  // the client stopped sending
	received   atomic.Int64 // bytes read from upstream
	// replied is what had come from upstream when the client first spoke after
	// hearing from it: in TLS 1.3, its handshake finish and first request.
	replied atomic.Int64
}

func (t *tunnelTrace) upstreamSent(n int64) { t.received.Add(n) }

func (t *tunnelTrace) clientSent(int64) {
	if got := t.received.Load(); got > 0 {
		t.replied.CompareAndSwap(0, got)
	}
}

// copyFromClient copies client → upstream. The first chunk goes through user
// space to see whether the client speaks TLS.
func (t *tunnelTrace) copyFromClient(upstream, client net.Conn) error {
	defer t.clientDone.Store(true)
	buf := bufPool.Get().([]byte)
	n, err := client.Read(buf)
	var writeErr error
	if n > 0 {
		t.tls.Store(buf[0] == 0x16) // TLS record type: handshake
		t.clientSent(int64(n))
		_, writeErr = upstream.Write(buf[:n])
	}
	bufPool.Put(buf)
	switch {
	case writeErr != nil:
		return t.mark(&TunnelError{Side: SideUpstream, Err: writeErr})
	case err == io.EOF:
		return nil
	case err != nil:
		return &TunnelError{Side: SideClient, Err: err}
	}
	_, err = copyOneDirection(upstream, client, SideUpstream, SideClient, t.clientSent)
	return t.mark(err) // before clientDone is set
}

// mark flags an upstream reset that left a TLS client without an answer: the
// client replied to the handshake, is still there, and nothing came back.
//
// It misses a reset behind a TLS 1.2 handshake, which has one more round trip,
// or behind a TLS 1.3 session ticket: what came back then is encrypted and
// can't be told from a short answer. A missed failure only flatters a proxy; a
// wrong one would blame a proxy that works.
func (t *tunnelTrace) mark(err error) error {
	var te *TunnelError
	if !errors.As(err, &te) || te.Side != SideUpstream || !IsCloseReset(te.Err) {
		return err
	}
	replied := t.replied.Load()
	if t.tls.Load() && !t.clientDone.Load() && replied > 0 && t.received.Load() == replied {
		te.Unanswered = true
	}
	return err
}

// TunnelSide says which connection of a tunnel an error happened on.
type TunnelSide int

const (
	// SideUnknown is an error whose connection could not be told.
	SideUnknown TunnelSide = iota
	// SideClient is the connection to the client that sent the CONNECT.
	SideClient
	// SideUpstream is the connection through the upstream proxy.
	SideUpstream
)

func (s TunnelSide) String() string {
	switch s {
	case SideClient:
		return "client"
	case SideUpstream:
		return "upstream"
	default:
		return "unknown"
	}
}

// TunnelError is a copy error tagged with the side it happened on.
type TunnelError struct {
	Side TunnelSide
	Err  error
	// Unanswered marks a reset right after the TLS handshake (see tunnelTrace).
	// The site can cause one too, so it fails the request, not the proxy.
	Unanswered bool
}

func (e *TunnelError) Error() string {
	msg := e.Side.String() + ": " + e.Err.Error()
	if e.Unanswered {
		msg += " (after the TLS handshake, before any answer)"
	}
	return msg
}

func (e *TunnelError) Unwrap() error { return e.Err }

// TunnelErrorSide returns the side err happened on, or SideUnknown.
func TunnelErrorSide(err error) TunnelSide {
	var te *TunnelError
	if errors.As(err, &te) {
		return te.Side
	}
	return SideUnknown
}

// tunnelUnanswered reports whether err is a reset right after the handshake.
func tunnelUnanswered(err error) bool {
	var te *TunnelError
	return errors.As(err, &te) && te.Unanswered
}

func pickTunnelError(errs ...error) error {
	for _, err := range errs {
		if tunnelUnanswered(err) {
			return err
		}
	}
	for _, err := range errs {
		if TunnelErrorSide(err) == SideUpstream {
			return err
		}
	}
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// IsCloseReset reports whether err is a connection reset or broken pipe: how
// many residential gateways end a tunnel instead of a clean FIN. After the
// upstream has sent data, that is a normal close, not a failed request.
func IsCloseReset(err error) bool {
	return errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE)
}

// TunnelSucceeded decides whether a CONNECT tunnel counts as a success for
// the upstream proxy, given the bytes that came from upstream and the error
// BidirectionalCopyCount returned.
//
//   - A clean close is a success.
//   - An error on the client side is the client's doing (it hung up or went
//     away), so it never fails the proxy.
//   - A reset or broken pipe on the upstream side after the upstream has sent
//     data is how some gateways close a tunnel, so it is a success.
//   - Any other upstream error, or a reset before any data or right after the
//     TLS handshake, is a failure.
func TunnelSucceeded(fromUpstream int64, err error) bool {
	if err == nil || TunnelErrorSide(err) == SideClient {
		return true
	}
	if tunnelUnanswered(err) {
		return false
	}
	return fromUpstream > 0 && IsCloseReset(err)
}

// copyOneDirection copies from src to dst using the most efficient method
// available on the current platform. On Linux with raw TCP sockets it tries
// splice(2) first; otherwise it falls back to a buffered copy. It returns the
// number of bytes written to dst, and tags an error with the side whose read
// (src) or write (dst) failed. onRead is called with the size of every chunk
// before it is written to dst.
func copyOneDirection(dst, src net.Conn, dstSide, srcSide TunnelSide, onRead func(int64)) (int64, error) {
	// Try platform-specific zero-copy (splice on Linux)
	ok, n, err := trySplice(dst, src, onRead)
	if ok {
		if err == nil {
			return n, nil
		}
		side := SideUnknown
		var ce *copyError
		if errors.As(err, &ce) {
			if ce.write {
				side = dstSide
			} else {
				side = srcSide
			}
			err = ce.err
		}
		return n, &TunnelError{Side: side, Err: err}
	}

	// Fallback: buffered copy. The wrappers only note which side failed; this
	// path is only taken for non-TCP connections or off Linux, where the
	// runtime has no zero-copy path to lose.
	buf := bufPool.Get().([]byte)
	defer bufPool.Put(buf)
	r := &sideReader{r: src, onRead: onRead}
	w := &sideWriter{w: dst}
	n, err = io.CopyBuffer(w, r, buf)
	if err == nil {
		return n, nil
	}
	side := SideUnknown
	switch {
	case w.err != nil:
		side = dstSide
	case r.err != nil:
		side = srcSide
	}
	return n, &TunnelError{Side: side, Err: err}
}

// copyError is a splice error marked as a read (src) or write (dst) failure.
type copyError struct {
	write bool
	err   error
}

func (e *copyError) Error() string { return e.err.Error() }

func (e *copyError) Unwrap() error { return e.err }

type sideReader struct {
	r      io.Reader
	onRead func(int64)
	err    error
}

func (s *sideReader) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if n > 0 {
		s.onRead(int64(n))
	}
	if err != nil && err != io.EOF {
		s.err = err
	}
	return n, err
}

type sideWriter struct {
	w   io.Writer
	err error
}

func (s *sideWriter) Write(p []byte) (int, error) {
	n, err := s.w.Write(p)
	if err != nil {
		s.err = err
	}
	return n, err
}

// bufPool reuses 32KB buffers for io.CopyBuffer to reduce GC pressure.
var bufPool = sync.Pool{
	New: func() any {
		buf := make([]byte, 32*1024)
		return buf
	},
}
