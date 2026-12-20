package proxy

import (
	"errors"
	"net/http"
	"testing"

	"github.com/alpkeskin/rota/core/internal/models"
)

func quarantineTestSettings() models.QuarantineSettings {
	return models.QuarantineSettings{
		Enabled:                true,
		TriggerThreshold:       3,
		RecheckIntervalSeconds: 60,
		RecoverSuccesses:       2,
		EscalateFailures:       5,
		FailureStatusCodes:     []int{407, 502, 503, 504},
		SignatureStatusCodes:   []int{403, 500},
		ServerSignatures:       []string{"mikrotik", "squid"},
	}
}

func respWith(status int, server string) *http.Response {
	h := http.Header{}
	if server != "" {
		h.Set("Server", server)
	}
	return &http.Response{StatusCode: status, Header: h}
}

func TestClassifyProxyFailure(t *testing.T) {
	q := quarantineTestSettings()

	tests := []struct {
		name     string
		reqErr   error
		resp     *http.Response
		wantFail bool
	}{
		{name: "transport timeout", reqErr: errors.New("dial tcp 1.2.3.4:8080: i/o timeout"), wantFail: true},
		{name: "connection refused", reqErr: errors.New("connection refused"), wantFail: true},
		{name: "proxy auth 407", resp: respWith(407, ""), wantFail: true},
		{name: "bad gateway 502", resp: respWith(502, "nginx"), wantFail: true},
		{name: "service unavailable 503", resp: respWith(503, ""), wantFail: true},
		{name: "gateway timeout 504", resp: respWith(504, ""), wantFail: true},
		{name: "403 with mikrotik signature", resp: respWith(403, "MikroTik HttpProxy"), wantFail: true},
		{name: "403 with squid signature lowercase", resp: respWith(403, "squid/6.0"), wantFail: true},
		{name: "500 with mikrotik signature", resp: respWith(500, "MikroTik"), wantFail: true},
		{name: "403 without signature is site fault", resp: respWith(403, "cloudflare"), wantFail: false},
		{name: "500 without signature is site fault", resp: respWith(500, "gunicorn"), wantFail: false},
		{name: "site 404 is not a proxy failure", resp: respWith(404, ""), wantFail: false},
		{name: "site 200 is not a proxy failure", resp: respWith(200, ""), wantFail: false},
		{name: "nil response without error is not a failure", resp: nil, wantFail: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, msg := ClassifyProxyFailure(tt.reqErr, tt.resp, q)
			if got != tt.wantFail {
				t.Fatalf("ClassifyProxyFailure = %v (msg %q), want %v", got, msg, tt.wantFail)
			}
			if tt.wantFail && msg == "" {
				t.Fatal("classified failure must carry a non-empty reason")
			}
			if !tt.wantFail && msg != "" {
				t.Fatalf("unclassified outcome must have empty reason, got %q", msg)
			}
		})
	}
}

func TestClassifyProxyFailureDisabledIsLegacy(t *testing.T) {
	q := quarantineTestSettings()
	q.Enabled = false

	// Legacy behavior: only transport errors count; any HTTP response is a success.
	if fail, _ := ClassifyProxyFailure(nil, respWith(502, "MikroTik"), q); fail {
		t.Fatal("disabled quarantine must not classify a 502 as a proxy failure")
	}
	if fail, _ := ClassifyProxyFailure(nil, respWith(403, "MikroTik"), q); fail {
		t.Fatal("disabled quarantine must not classify a signed 403 as a proxy failure")
	}
	if fail, _ := ClassifyProxyFailure(errors.New("timeout"), nil, q); !fail {
		t.Fatal("transport errors must always count")
	}
}

func TestClassifyProxyFailureCustomLists(t *testing.T) {
	q := quarantineTestSettings()
	q.SignatureStatusCodes = nil // no signature-gated codes at all

	if fail, _ := ClassifyProxyFailure(nil, respWith(403, "MikroTik"), q); fail {
		t.Fatal("with empty signature list a 403 must never blame the proxy")
	}

	q.SignatureStatusCodes = []int{403}
	q.ServerSignatures = []string{"haproxy"}
	if fail, _ := ClassifyProxyFailure(nil, respWith(403, "MikroTik"), q); fail {
		t.Fatal("signature list [haproxy] must not match Server: MikroTik")
	}
	if fail, _ := ClassifyProxyFailure(nil, respWith(403, "HAProxy-2.9"), q); !fail {
		t.Fatal("signature list [haproxy] must match Server: HAProxy-2.9")
	}
}

func TestQuarantineTargetStatus(t *testing.T) {
	q := quarantineTestSettings()
	if got := QuarantineTargetStatus(q); got != "quarantined" {
		t.Fatalf("enabled target = %q, want quarantined", got)
	}
	q.Enabled = false
	if got := QuarantineTargetStatus(q); got != "failed" {
		t.Fatalf("disabled target = %q, want failed", got)
	}
}

func TestQuarantinePolicyDefaults(t *testing.T) {
	p := QuarantinePolicyOf(models.QuarantineSettings{Enabled: true})
	if p.RecoverSuccesses != 2 || p.EscalateFailures != 5 {
		t.Fatalf("policy defaults = %+v, want recover=2 escalate=5", p)
	}
	p = QuarantinePolicyOf(models.QuarantineSettings{Enabled: true, RecoverSuccesses: 3, EscalateFailures: 7})
	if p.RecoverSuccesses != 3 || p.EscalateFailures != 7 {
		t.Fatalf("policy overrides = %+v, want recover=3 escalate=7", p)
	}
}
