package proxy

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/alpkeskin/rota/core/internal/models"
	proxyDialer "golang.org/x/net/proxy"
)

// connectMinTimeout is the minimum upstream dial/handshake timeout enforced by
// connectViaHTTPStandalone, so a low rotation timeout can't make every CONNECT
// attempt fail instantly.
const connectMinTimeout = 30 * time.Second

// connectViaSocks5 dials host through a SOCKS5 proxy. timeout bounds the TCP
// dial and the SOCKS handshake; without it a silent proxy hangs for minutes.
func connectViaSocks5(p *models.Proxy, host string, timeout time.Duration) (net.Conn, error) {
	var auth *proxyDialer.Auth
	if p.Username != nil && *p.Username != "" {
		pw := ""
		if p.Password != nil {
			pw = *p.Password
		}
		auth = &proxyDialer.Auth{User: *p.Username, Password: pw}
	}
	dialer, err := proxyDialer.SOCKS5("tcp", p.Address, auth, proxyDialer.Direct)
	if err != nil {
		return nil, fmt.Errorf("socks5 dialer: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	conn, err := dialer.(proxyDialer.ContextDialer).DialContext(ctx, "tcp", host)
	if err != nil {
		return nil, fmt.Errorf("socks5 dial %s via %s: %w", host, p.Address, err)
	}
	return conn, nil
}

// connectViaHTTPStandalone dials an upstream proxy and opens a CONNECT tunnel to
// host through it. It is the single implementation shared by the pool-chain
// path and the legacy global-pool handler path.
//
// For protocol "https" the upstream connection is wrapped in TLS first and the
// CONNECT request is sent inside that channel — the same behavior as
// CreateProxyTransport (Go's http.Transport wraps https:// proxy URLs in TLS
// before issuing CONNECT). Sending a plaintext CONNECT to a TLS-only upstream
// makes it reject the bytes, which surfaced as 502s for the whole
// https-protocol fleet.
func connectViaHTTPStandalone(p *models.Proxy, host string, timeout time.Duration) (net.Conn, error) {
	if timeout < connectMinTimeout {
		timeout = connectMinTimeout
	}

	conn, err := net.DialTimeout("tcp", p.Address, timeout)
	if err != nil {
		return nil, fmt.Errorf("dial proxy %s: %w", p.Address, err)
	}

	_ = conn.SetDeadline(time.Now().Add(timeout))

	if p.Protocol == "https" {
		serverName := p.Address
		if h, _, splitErr := net.SplitHostPort(p.Address); splitErr == nil {
			serverName = h
		}
		tlsConn := tls.Client(conn, &tls.Config{
			InsecureSkipVerify: true,
			ServerName:         serverName,
			MinVersion:         tls.VersionTLS10,
		})
		if err := tlsConn.HandshakeContext(context.Background()); err != nil {
			conn.Close()
			return nil, fmt.Errorf("tls handshake with https proxy %s: %w", p.Address, err)
		}
		conn = tlsConn
	}

	req := fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\n", host, host)
	if p.Username != nil && *p.Username != "" {
		pw := ""
		if p.Password != nil {
			pw = *p.Password
		}
		encoded := base64.StdEncoding.EncodeToString([]byte(*p.Username + ":" + pw))
		req += "Proxy-Authorization: Basic " + encoded + "\r\n"
	}
	req += "User-Agent: Rota-Proxy/1.0\r\nProxy-Connection: Keep-Alive\r\n\r\n"

	if _, err := conn.Write([]byte(req)); err != nil {
		conn.Close()
		return nil, fmt.Errorf("send CONNECT to %s: %w", p.Address, err)
	}

	line, err := readCONNECTResponse(conn)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("read CONNECT response from %s: %w", p.Address, err)
	}
	if f := strings.Fields(line); len(f) < 2 || f[1] != "200" {
		conn.Close()
		return nil, fmt.Errorf("CONNECT to %s rejected: %s", p.Address, line)
	}

	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}

// readCONNECTResponse reads the upstream proxy's CONNECT reply up to the end of
// the header block (\r\n\r\n) WITHOUT consuming any bytes that belong to the
// tunnelled stream, and returns the status line.
//
// Reading into a large buffer (or via a bufio.Reader) can swallow the first
// bytes of the target server's TLS ServerHello when the proxy pipelines them
// right after the "200 Connection established" response — those bytes then
// never reach the client and the TLS handshake fails (issue #19). Since a
// CONNECT response has no body, the header terminator is a hard boundary, so we
// read one byte at a time until \r\n\r\n and stop exactly there. The response
// is tiny, so the extra syscalls are negligible.
func readCONNECTResponse(conn net.Conn) (string, error) {
	var buf []byte
	b := make([]byte, 1)
	for {
		n, err := conn.Read(b)
		if n > 0 {
			buf = append(buf, b[0])
			if l := len(buf); l >= 4 &&
				buf[l-4] == '\r' && buf[l-3] == '\n' &&
				buf[l-2] == '\r' && buf[l-1] == '\n' {
				break
			}
			if len(buf) > 8192 {
				return "", fmt.Errorf("CONNECT response headers too large")
			}
		}
		if err != nil {
			if len(buf) > 0 {
				break // return what we have; caller validates the status line
			}
			return "", err
		}
	}
	statusLine := string(buf)
	if idx := strings.Index(statusLine, "\r\n"); idx >= 0 {
		statusLine = statusLine[:idx]
	}
	return statusLine, nil
}
