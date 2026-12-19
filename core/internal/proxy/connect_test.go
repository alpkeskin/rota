package proxy

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/alpkeskin/rota/core/internal/models"
	"github.com/alpkeskin/rota/core/pkg/logger"
)

// selfSignedCert generates a throwaway certificate for the mock TLS proxy
// servers in these tests. The client side uses InsecureSkipVerify, so the
// certificate content only needs to be structurally valid.
func selfSignedCert(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "mock-proxy"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// startTLSConnectProxy starts a mock CONNECT proxy that requires TLS: each
// accepted connection is wrapped in a TLS server before the request is read.
// Once the request headers are consumed it writes respond verbatim, then
// echoes the tunnel traffic back.
func startTLSConnectProxy(t *testing.T, respond string) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cert := selfSignedCert(t)

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				tc := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{cert}})
				if err := tc.Handshake(); err != nil {
					return // plaintext bytes on a TLS port: drop the connection
				}
				reader := bufio.NewReader(tc)
				for {
					hdr, err := reader.ReadString('\n')
					if strings.TrimSpace(hdr) == "" {
						break
					}
					if err != nil {
						return
					}
				}
				tc.Write([]byte(respond))
				io.Copy(tc, tc)
			}(conn)
		}
	}()
	return ln
}

// TestConnectViaHTTPStandalone_Success tests the HTTP CONNECT handshake against a
// plaintext mock proxy.
func TestConnectViaHTTPStandalone_Success(t *testing.T) {
	// Start a mock HTTP CONNECT proxy.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()

		reader := bufio.NewReader(conn)
		line, _ := reader.ReadString('\n')
		if !strings.HasPrefix(line, "CONNECT") {
			conn.Write([]byte("HTTP/1.1 400 Bad Request\r\n\r\n"))
			return
		}
		for {
			hdr, _ := reader.ReadString('\n')
			if strings.TrimSpace(hdr) == "" {
				break
			}
		}
		// Send 200 OK response.
		conn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))

		// After tunnel is established, echo back what client sends.
		io.Copy(conn, conn)
	}()

	proxy := &models.Proxy{
		Address:  ln.Addr().String(),
		Protocol: "http",
	}

	conn, err := connectViaHTTPStandalone(proxy, "example.com:443", 10*time.Second)
	if err != nil {
		t.Fatalf("connectViaHTTPStandalone: %v", err)
	}
	defer conn.Close()

	// Tunnel is established — test bidirectional communication.
	msg := "hello tunnel"
	conn.Write([]byte(msg))

	buf := make([]byte, 256)
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, err := conn.Read(buf)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(buf[:n]) != msg {
		t.Fatalf("got %q, want %q", buf[:n], msg)
	}
}

// TestConnectViaHTTPStandalone_TLSWrapped_Success verifies that an
// https-protocol upstream is dialed with a TLS-wrapped CONNECT: the mock
// server only accepts the request inside a TLS channel, and the tunnel must
// come up end-to-end.
func TestConnectViaHTTPStandalone_TLSWrapped_Success(t *testing.T) {
	ln := startTLSConnectProxy(t, "HTTP/1.1 200 Connection Established\r\n\r\n")
	defer ln.Close()

	proxy := &models.Proxy{
		Address:  ln.Addr().String(),
		Protocol: "https",
	}

	conn, err := connectViaHTTPStandalone(proxy, "example.com:443", 10*time.Second)
	if err != nil {
		t.Fatalf("connectViaHTTPStandalone (https): %v", err)
	}
	defer conn.Close()

	// The returned conn is the *tls.Conn over the tunnel; verify round-trip.
	msg := "hello tls tunnel"
	conn.Write([]byte(msg))

	buf := make([]byte, 256)
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, err := conn.Read(buf)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(buf[:n]) != msg {
		t.Fatalf("got %q, want %q", buf[:n], msg)
	}
}

// TestConnectViaHTTPStandalone_TLSOnlyServer_PlainProtocolFails guards against
// accidentally wrapping plain-http proxies in TLS: a TLS-only server must
// reject a plaintext CONNECT, and the helper must surface the failure.
func TestConnectViaHTTPStandalone_TLSOnlyServer_PlainProtocolFails(t *testing.T) {
	ln := startTLSConnectProxy(t, "HTTP/1.1 200 Connection Established\r\n\r\n")
	defer ln.Close()

	proxy := &models.Proxy{
		Address:  ln.Addr().String(),
		Protocol: "http",
	}

	if _, err := connectViaHTTPStandalone(proxy, "example.com:443", 10*time.Second); err == nil {
		t.Fatal("expected error when sending plaintext CONNECT to a TLS-only server")
	}
}

// TestConnectViaHTTPStandalone_PlaintextServer_HTTPSProtocolFails verifies the
// other direction: an https-protocol entry pointing at a plaintext endpoint
// fails the TLS handshake instead of hanging.
func TestConnectViaHTTPStandalone_PlaintextServer_HTTPSProtocolFails(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				// Non-TLS endpoint: drop the connection as soon as the
				// (unparseable) TLS ClientHello arrives.
				time.Sleep(50 * time.Millisecond)
				c.Close()
			}(c)
		}
	}()

	proxy := &models.Proxy{
		Address:  ln.Addr().String(),
		Protocol: "https",
	}

	if _, err := connectViaHTTPStandalone(proxy, "example.com:443", 10*time.Second); err == nil {
		t.Fatal("expected TLS handshake error against a plaintext server")
	}
}

// TestConnectViaHTTPStandalone_TLS_Rejected verifies that a non-200 CONNECT
// reply from a TLS-wrapped upstream propagates the status line in the error.
func TestConnectViaHTTPStandalone_TLS_Rejected(t *testing.T) {
	ln := startTLSConnectProxy(t, "HTTP/1.1 403 Forbidden\r\n\r\n")
	defer ln.Close()

	proxy := &models.Proxy{
		Address:  ln.Addr().String(),
		Protocol: "https",
	}

	_, err := connectViaHTTPStandalone(proxy, "example.com:443", 10*time.Second)
	if err == nil {
		t.Fatal("expected error for rejected CONNECT")
	}
	if !strings.Contains(err.Error(), "403") {
		t.Fatalf("expected 403 in error, got: %v", err)
	}
}

func TestConnectViaHTTPStandalone_Rejected(t *testing.T) {
	// Mock proxy that rejects CONNECT.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()

		reader := bufio.NewReader(conn)
		reader.ReadString('\n') // consume CONNECT line
		for {
			hdr, _ := reader.ReadString('\n')
			if strings.TrimSpace(hdr) == "" {
				break
			}
		}
		conn.Write([]byte("HTTP/1.1 403 Forbidden\r\n\r\n"))
	}()

	proxy := &models.Proxy{
		Address:  ln.Addr().String(),
		Protocol: "http",
	}

	_, err = connectViaHTTPStandalone(proxy, "example.com:443", 10*time.Second)
	if err == nil {
		t.Fatal("expected error for rejected CONNECT")
	}
	if !strings.Contains(err.Error(), "403") {
		t.Fatalf("expected 403 in error, got: %v", err)
	}
}

func TestConnectViaHTTPStandalone_WithAuth(t *testing.T) {
	// Mock proxy that checks Proxy-Authorization.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()

		reader := bufio.NewReader(conn)
		reader.ReadString('\n') // CONNECT line

		hasAuth := false
		for {
			hdr, _ := reader.ReadString('\n')
			if strings.HasPrefix(hdr, "Proxy-Authorization:") {
				hasAuth = true
			}
			if strings.TrimSpace(hdr) == "" {
				break
			}
		}

		if hasAuth {
			conn.Write([]byte("HTTP/1.1 200 OK\r\n\r\n"))
		} else {
			conn.Write([]byte("HTTP/1.1 407 Proxy Authentication Required\r\n\r\n"))
		}
	}()

	user := "testuser"
	pass := "testpass"
	proxy := &models.Proxy{
		Address:  ln.Addr().String(),
		Protocol: "http",
		Username: &user,
		Password: &pass,
	}

	conn, err := connectViaHTTPStandalone(proxy, "example.com:443", 10*time.Second)
	if err != nil {
		t.Fatalf("expected success with auth, got: %v", err)
	}
	conn.Close()
}

func TestConnectViaHTTPStandalone_ConnectionRefused(t *testing.T) {
	proxy := &models.Proxy{
		Address:  "127.0.0.1:1", // nothing listening
		Protocol: "http",
	}

	_, err := connectViaHTTPStandalone(proxy, "example.com:443", 2*time.Second)
	if err == nil {
		t.Fatal("expected error for connection refused")
	}
}

// TestConnectViaSocks5 tests SOCKS5 connection against a mock server.
// Note: This is a basic test — a real SOCKS5 handshake mock is non-trivial.
func TestConnectViaSocks5_ConnectionRefused(t *testing.T) {
	proxy := &models.Proxy{
		Address:  "127.0.0.1:1", // nothing listening
		Protocol: "socks5",
	}

	_, err := connectViaSocks5(proxy, "example.com:443", 5*time.Second)
	if err == nil {
		t.Fatal("expected error for unreachable SOCKS5 proxy")
	}
}

// TestConnectViaProxyStandalone_UnsupportedProtocol tests the protocol switch.
func TestConnectViaProxyStandalone_UnsupportedProtocol(t *testing.T) {
	proxy := &models.Proxy{
		Address:  "127.0.0.1:9999",
		Protocol: "ftp",
	}
	settings := &models.RotationSettings{Timeout: 5}

	_, err := connectViaProxyStandalone(proxy, "example.com:443", settings)
	if err == nil {
		t.Fatal("expected error for unsupported protocol")
	}
	if !strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("expected 'unsupported' in error, got: %v", err)
	}
}

// TestConnectViaProxyStandalone_RoutesHTTP verifies HTTP protocol goes to HTTP handler.
func TestConnectViaProxyStandalone_RoutesHTTP(t *testing.T) {
	// Start mock that accepts CONNECT.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		reader := bufio.NewReader(conn)
		for {
			line, _ := reader.ReadString('\n')
			if strings.TrimSpace(line) == "" {
				break
			}
		}
		fmt.Fprint(conn, "HTTP/1.1 200 OK\r\n\r\n")
	}()

	proxy := &models.Proxy{
		Address:  ln.Addr().String(),
		Protocol: "http",
	}
	settings := &models.RotationSettings{Timeout: 10}

	conn, err := connectViaProxyStandalone(proxy, "example.com:443", settings)
	if err != nil {
		t.Fatalf("expected success: %v", err)
	}
	conn.Close()
}

// TestConnectViaHTTPStandalone_NoOverRead is a regression test for issue #19:
// the CONNECT response reader must not consume bytes past the header block.
// The mock proxy pipelines the "200" reply and the first tunnel bytes (as a
// real server would send the TLS ServerHello) in a single write; those bytes
// must reach the caller intact rather than being swallowed with the response.
func TestConnectViaHTTPStandalone_NoOverRead(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	const tunnelData = "\x16\x03\x03\x00\x2aTLS-SERVER-HELLO-BYTES"

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()

		reader := bufio.NewReader(conn)
		reader.ReadString('\n') // consume CONNECT line
		for {
			hdr, _ := reader.ReadString('\n')
			if strings.TrimSpace(hdr) == "" {
				break
			}
		}
		// Response header terminator immediately followed by tunnel bytes,
		// in one write — the exact pipelining that used to corrupt the stream.
		conn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n" + tunnelData))
	}()

	proxy := &models.Proxy{
		Address:  ln.Addr().String(),
		Protocol: "http",
	}

	conn, err := connectViaHTTPStandalone(proxy, "example.com:443", 10*time.Second)
	if err != nil {
		t.Fatalf("connectViaHTTPStandalone: %v", err)
	}
	defer conn.Close()

	buf := make([]byte, len(tunnelData))
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, err := io.ReadFull(conn, buf)
	if err != nil {
		t.Fatalf("read tunnel bytes: %v", err)
	}
	if string(buf[:n]) != tunnelData {
		t.Fatalf("tunnel bytes corrupted: got %q, want %q", buf[:n], tunnelData)
	}
}

// silentListener accepts TCP connections and never answers, like a proxy that
// hangs mid-handshake. Closed when the test ends.
func silentListener(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var conns []net.Conn
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			conns = append(conns, c)
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		for _, c := range conns {
			c.Close()
		}
	})
	return ln.Addr().String()
}

// TestSocks5ConnectTimesOut: a SOCKS5 proxy that never answers must not hang
// the client until the OS gives up (minutes); the tunnel timeout applies.
func TestSocks5ConnectTimesOut(t *testing.T) {
	proxy := &models.Proxy{Address: silentListener(t), Protocol: "socks5"}
	done := make(chan error, 1)
	go func() {
		_, err := connectViaSocks5(proxy, "example.com:443", time.Second)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected an error from a silent proxy")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("SOCKS5 CONNECT did not time out")
	}
}

// TestGlobalPoolConnectSupportsSocks4: the global-pool CONNECT path must speak
// every protocol the pool path does, or working SOCKS4 proxies get marked failed.
func TestGlobalPoolConnectSupportsSocks4(t *testing.T) {
	h := &UpstreamProxyHandler{settings: &models.RotationSettings{Timeout: 1}, logger: logger.New("error")}
	_, err := h.tryConnectWithRetries(&models.Proxy{Address: "127.0.0.1:1", Protocol: "socks4"}, "example.com:443", 1)
	if err == nil || strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("err = %v, want a dial error, not unsupported protocol", err)
	}
}

// TestRemoveHopByHopHeadersHonoursConnection: headers named in Connection are
// hop-by-hop too (RFC 7230 §6.1) and must not reach the upstream.
func TestRemoveHopByHopHeadersHonoursConnection(t *testing.T) {
	req, _ := http.NewRequest("GET", "http://example.test/", nil)
	req.Header.Set("Connection", "keep-alive, X-Private")
	req.Header.Set("X-Private", "secret")
	req.Header.Set("X-Public", "ok")
	(&UpstreamProxyHandler{}).removeHopByHopHeaders(req)
	if req.Header.Get("X-Private") != "" || req.Header.Get("Connection") != "" || req.Header.Get("X-Public") != "ok" {
		t.Fatalf("headers after strip: %v", req.Header)
	}
}

// An https upstream is a *tls.Conn: the tunnel must still end when the client
// hangs up, or every closed client leaks a connection.
func TestBidirectionalCopy_TLSUpstreamEndsWhenClientCloses(t *testing.T) {
	ln := startTLSConnectProxy(t, "HTTP/1.1 200 Connection Established\r\n\r\n")
	defer ln.Close()
	upstream, err := connectViaHTTPStandalone(&models.Proxy{Address: ln.Addr().String(), Protocol: "https"}, "example.com:443", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer upstream.Close()
	client, proxySide := net.Pipe()
	defer proxySide.Close()

	done := make(chan struct{})
	go func() {
		BidirectionalCopyCount(proxySide, upstream) //nolint:errcheck
		close(done)
	}()
	client.Close()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("tunnel still open after the client closed")
	}
}
