package proxy

import (
	"errors"
	"io"
	"net"
	"sync"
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

	wg.Add(2)

	// upstream → client
	go func() {
		defer wg.Done()
		fromUpstream, clientErr = copyOneDirection(client, upstream, SideClient, SideUpstream)
		// When upstream closes or errors, half-close the client write side
		// so the client knows there's no more data coming.
		if tc, ok := client.(interface{ CloseWrite() error }); ok {
			tc.CloseWrite() //nolint:errcheck
		}
	}()

	// client → upstream
	go func() {
		defer wg.Done()
		_, upstreamErr = copyOneDirection(upstream, client, SideUpstream, SideClient)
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
}

func (e *TunnelError) Error() string { return e.Side.String() + ": " + e.Err.Error() }

func (e *TunnelError) Unwrap() error { return e.Err }

// TunnelErrorSide returns the side err happened on, or SideUnknown.
func TunnelErrorSide(err error) TunnelSide {
	var te *TunnelError
	if errors.As(err, &te) {
		return te.Side
	}
	return SideUnknown
}

func pickTunnelError(errs ...error) error {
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
//   - Any other upstream error, or a reset before any data, is a failure.
func TunnelSucceeded(fromUpstream int64, err error) bool {
	if err == nil || TunnelErrorSide(err) == SideClient {
		return true
	}
	return fromUpstream > 0 && IsCloseReset(err)
}

// copyOneDirection copies from src to dst using the most efficient method
// available on the current platform. On Linux with raw TCP sockets it tries
// splice(2) first; otherwise it falls back to a buffered copy. It returns the
// number of bytes written to dst, and tags an error with the side whose read
// (src) or write (dst) failed.
func copyOneDirection(dst, src net.Conn, dstSide, srcSide TunnelSide) (int64, error) {
	// Try platform-specific zero-copy (splice on Linux)
	ok, n, err := trySplice(dst, src)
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
	r := &sideReader{r: src}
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
	r   io.Reader
	err error
}

func (s *sideReader) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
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
