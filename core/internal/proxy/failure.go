package proxy

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/alpkeskin/rota/core/internal/models"
)

// ClassifyProxyFailure decides whether a request outcome is a failure of the
// PROXY itself (as opposed to the upstream site), which is what the
// quarantine circuit breaker counts. Rules:
//   - any transport error (timeout, refused, reset, 407 from the proxy) is a
//     proxy-side failure;
//   - a response status in q.FailureStatusCodes (default 407/502/503/504) is
//     a proxy-side failure;
//   - a response status in q.SignatureStatusCodes (default 403/500) is a
//     proxy-side failure only when the Server header carries one of
//     q.ServerSignatures (e.g. "MikroTik"), so a site's own 403/500 does not
//     blame the proxy;
//   - anything else (site 404, site 500 without a proxy signature, ...) is
//     NOT a proxy-side failure.
//
// When q.Enabled is false only transport errors count, preserving the legacy
// behavior where any HTTP response was a "success".
//
// The second return value is a human-readable reason for classified failures
// (empty otherwise), e.g. "proxy returned 403 (MikroTik HttpProxy)".
func ClassifyProxyFailure(reqErr error, resp *http.Response, q models.QuarantineSettings) (bool, string) {
	if reqErr != nil {
		return true, reqErr.Error()
	}
	if resp == nil || !q.Enabled {
		return false, ""
	}
	for _, code := range q.FailureStatusCodes {
		if resp.StatusCode == code {
			return true, fmt.Sprintf("proxy returned %d", code)
		}
	}
	for _, code := range q.SignatureStatusCodes {
		if resp.StatusCode != code {
			continue
		}
		if server := resp.Header.Get("Server"); serverHasSignature(server, q.ServerSignatures) {
			return true, fmt.Sprintf("proxy returned %d (%s)", code, server)
		}
		return false, ""
	}
	return false, ""
}

// serverHasSignature reports whether the Server header value contains any of
// the known proxy signatures (case-insensitive substring match).
func serverHasSignature(server string, signatures []string) bool {
	if server == "" || len(signatures) == 0 {
		return false
	}
	s := strings.ToLower(server)
	for _, sig := range signatures {
		if sig != "" && strings.Contains(s, strings.ToLower(sig)) {
			return true
		}
	}
	return false
}

// QuarantineTargetStatus is the status the consecutive-failure accounting
// flips a proxy to: 'quarantined' while the circuit breaker is enabled,
// 'failed' (legacy) when it is disabled.
func QuarantineTargetStatus(q models.QuarantineSettings) string {
	if q.Enabled {
		return "quarantined"
	}
	return "failed"
}

// QuarantinePolicy carries the quarantine thresholds into the health-check
// state machine (RecordHealthCheck).
type QuarantinePolicy struct {
	Enabled          bool
	RecoverSuccesses int
	EscalateFailures int
}

// QuarantinePolicyOf derives a QuarantinePolicy, substituting safe defaults
// for non-positive values so a half-configured section cannot break the SQL.
func QuarantinePolicyOf(q models.QuarantineSettings) QuarantinePolicy {
	p := QuarantinePolicy{
		Enabled:          q.Enabled,
		RecoverSuccesses: q.RecoverSuccesses,
		EscalateFailures: q.EscalateFailures,
	}
	if p.RecoverSuccesses < 1 {
		p.RecoverSuccesses = 2
	}
	if p.EscalateFailures < 1 {
		p.EscalateFailures = 5
	}
	return p
}
