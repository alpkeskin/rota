package proxy

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
	"math/rand"
	"net"
	"os"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestBidirectionalCopy_Basic(t *testing.T) {
	// Create two pairs of connected TCP sockets to simulate client ↔ upstream.
	clientConn, proxyClientSide := tcpPipe(t)
	upstreamConn, proxyUpstreamSide := tcpPipe(t)

	defer clientConn.Close()
	defer upstreamConn.Close()

	// Start bidirectional copy (proxy sits between proxyClientSide and proxyUpstreamSide).
	done := make(chan error, 1)
	go func() {
		done <- BidirectionalCopy(proxyClientSide, proxyUpstreamSide)
	}()

	// Client sends data → should arrive at upstream.
	clientMsg := []byte("hello from client")
	if _, err := clientConn.Write(clientMsg); err != nil {
		t.Fatalf("client write: %v", err)
	}

	buf := make([]byte, 256)
	n, err := upstreamConn.Read(buf)
	if err != nil {
		t.Fatalf("upstream read: %v", err)
	}
	if !bytes.Equal(buf[:n], clientMsg) {
		t.Fatalf("upstream got %q, want %q", buf[:n], clientMsg)
	}

	// Upstream sends data → should arrive at client.
	upstreamMsg := []byte("hello from upstream")
	if _, err := upstreamConn.Write(upstreamMsg); err != nil {
		t.Fatalf("upstream write: %v", err)
	}

	n, err = clientConn.Read(buf)
	if err != nil {
		t.Fatalf("client read: %v", err)
	}
	if !bytes.Equal(buf[:n], upstreamMsg) {
		t.Fatalf("client got %q, want %q", buf[:n], upstreamMsg)
	}

	// Close both ends and wait for BidirectionalCopy to finish.
	clientConn.Close()
	upstreamConn.Close()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("BidirectionalCopy did not finish in time")
	}
}

func TestBidirectionalCopy_LargePayload(t *testing.T) {
	clientConn, proxyClientSide := tcpPipe(t)
	upstreamConn, proxyUpstreamSide := tcpPipe(t)

	defer clientConn.Close()
	defer upstreamConn.Close()

	done := make(chan error, 1)
	go func() {
		done <- BidirectionalCopy(proxyClientSide, proxyUpstreamSide)
	}()

	// Generate 10MB of random data.
	const payloadSize = 10 * 1024 * 1024
	payload := make([]byte, payloadSize)
	rand.New(rand.NewSource(42)).Read(payload)
	expectedHash := sha256.Sum256(payload)

	// Write in background.
	var writeErr error
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, writeErr = clientConn.Write(payload)
		clientConn.(*net.TCPConn).CloseWrite() //nolint:errcheck
	}()

	// Read all on the upstream side.
	received, err := io.ReadAll(upstreamConn)
	if err != nil {
		t.Fatalf("upstream read: %v", err)
	}

	wg.Wait()
	if writeErr != nil {
		t.Fatalf("client write: %v", writeErr)
	}

	if len(received) != payloadSize {
		t.Fatalf("received %d bytes, want %d", len(received), payloadSize)
	}

	gotHash := sha256.Sum256(received)
	if gotHash != expectedHash {
		t.Fatal("SHA256 mismatch: data corruption during transfer")
	}

	upstreamConn.Close()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("BidirectionalCopy did not finish in time")
	}
}

func TestBidirectionalCopy_HalfClose(t *testing.T) {
	clientConn, proxyClientSide := tcpPipe(t)
	upstreamConn, proxyUpstreamSide := tcpPipe(t)

	defer clientConn.Close()
	defer upstreamConn.Close()

	done := make(chan error, 1)
	go func() {
		done <- BidirectionalCopy(proxyClientSide, proxyUpstreamSide)
	}()

	// Client sends data then closes write side.
	msg := []byte("one-way message")
	clientConn.Write(msg)                       //nolint:errcheck
	clientConn.(*net.TCPConn).CloseWrite()      //nolint:errcheck

	// Upstream should receive the message and then get EOF.
	buf := make([]byte, 256)
	n, err := upstreamConn.Read(buf)
	if err != nil {
		t.Fatalf("upstream read: %v", err)
	}
	if !bytes.Equal(buf[:n], msg) {
		t.Fatalf("got %q, want %q", buf[:n], msg)
	}

	// Upstream should see EOF on next read (half-close propagation).
	upstreamConn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, err = upstreamConn.Read(buf)
	if err != io.EOF {
		t.Fatalf("expected EOF after half-close, got: %v", err)
	}

	// Close upstream too, BidirectionalCopy should finish.
	upstreamConn.Close()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("BidirectionalCopy did not finish after both sides closed")
	}
}

// tcpPipe creates a connected pair of TCP sockets using a loopback listener.
// Returns (external side, internal side). The internal side is what the proxy
// would operate on.
func tcpPipe(t *testing.T) (net.Conn, net.Conn) {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	var serverConn net.Conn
	var serverErr error
	accepted := make(chan struct{})
	go func() {
		serverConn, serverErr = ln.Accept()
		close(accepted)
	}()

	clientConn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		ln.Close()
		t.Fatalf("dial: %v", err)
	}

	<-accepted
	ln.Close()
	if serverErr != nil {
		clientConn.Close()
		t.Fatalf("accept: %v", serverErr)
	}

	return clientConn, serverConn
}

// A gateway that answers and then resets the connection instead of closing it
// (DataImpulse does this on every tunnel) must report the bytes it sent, and
// the error must read as a close-time reset.
func TestBidirectionalCopyCount_ResetAfterData(t *testing.T) {
	clientConn, proxyClientSide := tcpPipe(t)
	upstreamConn, proxyUpstreamSide := tcpPipe(t)
	defer clientConn.Close()

	type result struct {
		n   int64
		err error
	}
	done := make(chan result, 1)
	go func() {
		n, err := BidirectionalCopyCount(proxyClientSide, proxyUpstreamSide)
		done <- result{n, err}
	}()

	reply := []byte("HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok")
	if _, err := upstreamConn.Write(reply); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(reply))
	if _, err := io.ReadFull(clientConn, got); err != nil {
		t.Fatal(err)
	}
	// Reset instead of FIN.
	upstreamConn.(*net.TCPConn).SetLinger(0) //nolint:errcheck
	upstreamConn.Close()
	time.Sleep(50 * time.Millisecond)
	clientConn.Close()

	select {
	case r := <-done:
		if r.n != int64(len(reply)) {
			t.Fatalf("fromUpstream = %d, want %d", r.n, len(reply))
		}
		// SetLinger(0) makes Close send an RST, so the reset is certain.
		if !IsCloseReset(r.err) || TunnelErrorSide(r.err) != SideUpstream {
			t.Fatalf("err = %v, want a connection reset on the upstream side", r.err)
		}
		if !TunnelSucceeded(r.n, r.err) {
			t.Fatal("a reset after upstream data should count as success")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("BidirectionalCopyCount did not finish")
	}
}

func TestIsCloseReset(t *testing.T) {
	if IsCloseReset(io.EOF) || IsCloseReset(nil) {
		t.Fatal("EOF/nil are not resets")
	}
	opErr := &net.OpError{Op: "read", Net: "tcp", Err: &os.SyscallError{Syscall: "read", Err: syscall.ECONNRESET}}
	if !IsCloseReset(opErr) {
		t.Fatal("wrapped ECONNRESET should be a reset")
	}
	if !IsCloseReset(syscall.EPIPE) {
		t.Fatal("EPIPE should count")
	}
}

// resetConn closes c with an RST instead of a FIN.
func resetConn(t *testing.T, c net.Conn) {
	t.Helper()
	if err := c.(*net.TCPConn).SetLinger(0); err != nil {
		t.Fatal(err)
	}
	c.Close()
}

type copyResult struct {
	n   int64
	err error
}

func startCopy(client, upstream net.Conn) chan copyResult {
	done := make(chan copyResult, 1)
	go func() {
		n, err := BidirectionalCopyCount(client, upstream)
		done <- copyResult{n, err}
	}()
	return done
}

func waitCopy(t *testing.T, done chan copyResult) copyResult {
	t.Helper()
	select {
	case r := <-done:
		return r
	case <-time.After(5 * time.Second):
		t.Fatal("BidirectionalCopyCount did not finish")
		return copyResult{}
	}
}

// An upstream that resets before sending anything is a failed tunnel.
func TestBidirectionalCopyCount_UpstreamResetBeforeData(t *testing.T) {
	clientConn, proxyClientSide := tcpPipe(t)
	upstreamConn, proxyUpstreamSide := tcpPipe(t)
	defer clientConn.Close()
	done := startCopy(proxyClientSide, proxyUpstreamSide)

	if _, err := clientConn.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, 5)
	if _, err := io.ReadFull(upstreamConn, got); err != nil {
		t.Fatal(err)
	}
	resetConn(t, upstreamConn)
	time.Sleep(50 * time.Millisecond)
	clientConn.Close()

	r := waitCopy(t, done)
	if r.n != 0 {
		t.Fatalf("fromUpstream = %d, want 0", r.n)
	}
	if !IsCloseReset(r.err) || TunnelErrorSide(r.err) != SideUpstream {
		t.Fatalf("err = %v, want a connection reset on the upstream side", r.err)
	}
	if TunnelSucceeded(r.n, r.err) {
		t.Fatal("an upstream reset before any data must fail the proxy")
	}
}

// A client that hangs up with a reset, before or after the upstream answers,
// must not fail the proxy.
func TestBidirectionalCopyCount_ClientReset(t *testing.T) {
	for _, afterData := range []bool{false, true} {
		clientConn, proxyClientSide := tcpPipe(t)
		upstreamConn, proxyUpstreamSide := tcpPipe(t)
		done := startCopy(proxyClientSide, proxyUpstreamSide)

		if afterData {
			if _, err := upstreamConn.Write([]byte("hello")); err != nil {
				t.Fatal(err)
			}
			got := make([]byte, 5)
			if _, err := io.ReadFull(clientConn, got); err != nil {
				t.Fatal(err)
			}
		} else {
			if _, err := clientConn.Write([]byte("GET")); err != nil {
				t.Fatal(err)
			}
			got := make([]byte, 3)
			if _, err := io.ReadFull(upstreamConn, got); err != nil {
				t.Fatal(err)
			}
		}
		resetConn(t, clientConn)
		time.Sleep(50 * time.Millisecond)
		// The upstream keeps talking to a client that is gone.
		upstreamConn.Write([]byte("more")) //nolint:errcheck
		time.Sleep(50 * time.Millisecond)
		upstreamConn.Close()

		r := waitCopy(t, done)
		if r.err == nil {
			t.Fatalf("afterData=%v: want an error from the client's reset", afterData)
		}
		if side := TunnelErrorSide(r.err); side != SideClient {
			t.Fatalf("afterData=%v: err = %v on side %v, want client", afterData, r.err, side)
		}
		if !TunnelSucceeded(r.n, r.err) {
			t.Fatalf("afterData=%v: a client reset must not fail the proxy (err %v)", afterData, r.err)
		}
	}
}

func TestTunnelSucceeded(t *testing.T) {
	reset := &net.OpError{Op: "read", Net: "tcp", Err: &os.SyscallError{Syscall: "read", Err: syscall.ECONNRESET}}
	timeout := errors.New("i/o timeout")
	cases := []struct {
		name string
		n    int64
		err  error
		want bool
	}{
		{"clean close", 0, nil, true},
		{"client reset, no data", 0, &TunnelError{Side: SideClient, Err: reset}, true},
		{"client error, no data", 0, &TunnelError{Side: SideClient, Err: timeout}, true},
		{"upstream reset after data", 10, &TunnelError{Side: SideUpstream, Err: reset}, true},
		{"upstream reset, no data", 0, &TunnelError{Side: SideUpstream, Err: reset}, false},
		{"upstream timeout after data", 10, &TunnelError{Side: SideUpstream, Err: timeout}, false},
		{"untagged reset after data", 10, reset, true},
		{"untagged timeout", 10, timeout, false},
	}
	for _, c := range cases {
		if got := TunnelSucceeded(c.n, c.err); got != c.want {
			t.Errorf("%s: TunnelSucceeded = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestPickTunnelErrorPrefersUpstream(t *testing.T) {
	c := &TunnelError{Side: SideClient, Err: io.ErrClosedPipe}
	u := &TunnelError{Side: SideUpstream, Err: io.ErrUnexpectedEOF}
	if got := pickTunnelError(c, u); got != u {
		t.Fatalf("got %v, want the upstream error", got)
	}
	if got := pickTunnelError(c, nil); got != c {
		t.Fatalf("got %v, want the client error", got)
	}
	if got := pickTunnelError(nil, nil); got != nil {
		t.Fatalf("got %v, want nil", got)
	}
}
