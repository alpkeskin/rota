package proxy

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A gateway that resets a tunnel right after the TLS handshake has delivered a
// few kilobytes and no answer. That is a failed request; the resets that
// follow an answer, or a client that is done, are not.
func TestTunnelResetAfterTLSHandshake(t *testing.T) {
	cert := selfSignedCert(t)
	for _, c := range []struct {
		name         string
		answer       bool
		clientLeaves bool
		want         bool
	}{
		{name: "reset before the answer", want: false},
		{name: "reset after the answer", answer: true, want: true},
		{name: "client left first", clientLeaves: true, want: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			clientConn, proxyClientSide := tcpPipe(t)
			upstreamConn, proxyUpstreamSide := tcpPipe(t)
			defer clientConn.Close()
			done := startCopy(proxyClientSide, proxyUpstreamSide)

			served := make(chan error, 1)
			go func() {
				// Tickets off: a ticket is upstream data after the handshake,
				// which the rule can't tell from an answer (see mark).
				srv := tls.Server(upstreamConn, &tls.Config{Certificates: []tls.Certificate{cert}, SessionTicketsDisabled: true})
				buf := make([]byte, 64)
				_, err := srv.Read(buf) // handshake, then the request
				if err == nil && c.answer {
					_, err = srv.Write([]byte("ok"))
				}
				served <- err
			}()

			cli := tls.Client(clientConn, &tls.Config{InsecureSkipVerify: true})
			if _, err := cli.Write([]byte("GET / HTTP/1.1\r\n\r\n")); err != nil {
				t.Fatal(err)
			}
			if err := <-served; err != nil {
				t.Fatal(err)
			}
			if c.answer {
				if _, err := io.ReadFull(cli, make([]byte, 2)); err != nil {
					t.Fatal(err)
				}
			}
			if c.clientLeaves {
				clientConn.(*net.TCPConn).CloseWrite() //nolint:errcheck
				time.Sleep(50 * time.Millisecond)
			}
			resetConn(t, upstreamConn)
			time.Sleep(50 * time.Millisecond)
			clientConn.Close()

			r := waitCopy(t, done)
			if r.n == 0 || !IsCloseReset(r.err) {
				t.Fatalf("n=%d err=%v, want handshake bytes and a reset", r.n, r.err)
			}
			if got := TunnelSucceeded(r.n, r.err); got != c.want {
				t.Fatalf("TunnelSucceeded = %v, want %v (n=%d, %v)", got, c.want, r.n, r.err)
			}
		})
	}
}

// Without TLS there is no handshake to mistake for an answer: one reply and a
// reset stays a success.
func TestPlainTunnelResetAfterOneReply(t *testing.T) {
	clientConn, proxyClientSide := tcpPipe(t)
	upstreamConn, proxyUpstreamSide := tcpPipe(t)
	defer clientConn.Close()
	done := startCopy(proxyClientSide, proxyUpstreamSide)
	for range 2 { // the client speaks again after the reply, as it does after a handshake
		if _, err := clientConn.Write([]byte("GET")); err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadFull(upstreamConn, make([]byte, 3)); err != nil {
			t.Fatal(err)
		}
		if _, err := upstreamConn.Write([]byte("ok")); err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadFull(clientConn, make([]byte, 2)); err != nil {
			t.Fatal(err)
		}
	}
	resetConn(t, upstreamConn)
	time.Sleep(50 * time.Millisecond)
	clientConn.Close()
	if r := waitCopy(t, done); !TunnelSucceeded(r.n, r.err) {
		t.Fatalf("n=%d err=%v counted as a failure", r.n, r.err)
	}
}

// A tunnel that breaks after connecting follows the same rule as a failed
// dial: on a pool it is counted, and only the health check may take the proxy
// out.
func TestBrokenPoolTunnelKeepsStatus(t *testing.T) {
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		c, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		io.WriteString(c, "HTTP/1.1 200 OK\r\n\r\n") //nolint:errcheck
		rw.ReadByte()                                //nolint:errcheck
		c.(*net.TCPConn).SetLinger(0)                //nolint:errcheck
		c.Close()
	}))
	defer gw.Close()
	e := newFailureEnv(t, gw.Listener.Addr().String())
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sel := fixedPool(e.p)
		ctx := context.WithValue(r.Context(), UserChainContextKey, newPoolChain([]*PoolSelector{sel}, 1, 1, e.h.logger))
		e.h.HandleConnectRequest(w, r.WithContext(ctx))
	}))
	defer front.Close()
	for range 4 {
		c, err := net.Dial("tcp", front.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(c, "CONNECT example.invalid:443 HTTP/1.1\r\nHost: example.invalid:443\r\n\r\n") //nolint:errcheck
		c.Read(make([]byte, 256))                                                                      //nolint:errcheck
		c.Write([]byte("x"))                                                                           //nolint:errcheck
		io.Copy(io.Discard, c)                                                                         //nolint:errcheck
		c.Close()
	}
	deadline := time.Now().Add(5 * time.Second)
	for n := 0; n < 4 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if err := e.db.Pool.QueryRow(context.Background(), `SELECT requests FROM proxies WHERE id = $1`, e.p.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
	}
	e.want(t, 4, 4, "active")
}
