package proxy

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Responses the proxy port makes itself carry Proxy-Status (RFC 9209), so a
// client can tell Rota's 400/502 from the same status sent by a site.
func TestProxyErrorsCarryProxyStatus(t *testing.T) {
	w := httptest.NewRecorder()
	writeHTTPResponse(w, badRequest("invalid country"))
	if w.Header().Get("Proxy-Status") != "rota" || w.Code != http.StatusBadRequest {
		t.Errorf("middleware reject: %d %q", w.Code, w.Header().Get("Proxy-Status"))
	}
	w = httptest.NewRecorder()
	proxyError(w, "no proxy in your pools supports: city", http.StatusBadGateway)
	if w.Header().Get("Proxy-Status") != "rota" || w.Body.String() != "no proxy in your pools supports: city\n" {
		t.Errorf("handler error: %q %q", w.Header().Get("Proxy-Status"), w.Body.String())
	}
}
