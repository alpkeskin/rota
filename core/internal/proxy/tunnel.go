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
		fromUpstream, clientErr = copyOneDirection(client, upstream)
		// When upstream closes or errors, half-close the client write side
		// so the client knows there's no more data coming.
		if tc, ok := client.(*net.TCPConn); ok {
			tc.CloseWrite() //nolint:errcheck
		}
	}()

	// client → upstream
	go func() {
		defer wg.Done()
		_, upstreamErr = copyOneDirection(upstream, client)
		// When client closes or errors, half-close the upstream write side.
		if tc, ok := upstream.(*net.TCPConn); ok {
			tc.CloseWrite() //nolint:errcheck
		}
	}()

	wg.Wait()

	// Return whichever error is more meaningful
	if clientErr != nil {
		return fromUpstream, clientErr
	}
	return fromUpstream, upstreamErr
}

// IsCloseReset reports whether err is a connection reset or broken pipe: how
// many residential gateways end a tunnel instead of a clean FIN. After the
// upstream has sent data, that is a normal close, not a failed request.
func IsCloseReset(err error) bool {
	return errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE)
}

// copyOneDirection copies from src to dst using the most efficient method
// available on the current platform. On Linux with raw TCP sockets it tries
// splice(2) first; otherwise it falls back to io.Copy.
// It returns the number of bytes written to dst.
func copyOneDirection(dst, src net.Conn) (int64, error) {
	// Try platform-specific zero-copy (splice on Linux)
	ok, n, err := trySplice(dst, src)
	if ok {
		return n, err
	}

	// Fallback: standard io.Copy (uses sendfile or splice via Go runtime
	// when possible, otherwise userspace buffer copy)
	buf := bufPool.Get().([]byte)
	defer bufPool.Put(buf)
	return io.CopyBuffer(dst, src, buf)
}

// bufPool reuses 32KB buffers for io.CopyBuffer to reduce GC pressure.
var bufPool = sync.Pool{
	New: func() any {
		buf := make([]byte, 32*1024)
		return buf
	},
}
