package service

import (
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Validate the provider's decimal wire format without floating-point conversion.
// A nonzero digit at any scale must never be rounded down to a free request.
var finalDebitDecimal = regexp.MustCompile(`^(0|[1-9][0-9]*)(\.[0-9]+)?$`)

// The caller binds a trusted site to this exchange and rejects reflected headers.
// An initial positive amount protects a streamed charge, but an initial zero
// cannot certify the cost of work that has not finished yet.
func finalDebitHeaderStatus(rule FinalDebitHeaderRule, headers, trailers http.Header, stream, eof bool) (requestID, status string) {
	if !stream && !eof || rule.RequestIDHeader == "" || rule.DebitHeader == "" || strings.EqualFold(rule.RequestIDHeader, rule.DebitHeader) {
		return "", "unknown"
	}

	var ids, amounts int
	var positive, finalZero bool
	inspect := func(fields http.Header, trailer bool) {
		// Count all lines even if a custom transport uses mixed-case map keys.
		for name, values := range fields {
			switch {
			case strings.EqualFold(name, rule.RequestIDHeader):
				ids += len(values)
				if len(values) == 1 {
					requestID = values[0]
				}
			case strings.EqualFold(name, rule.DebitHeader):
				amounts += len(values)
				for _, value := range values {
					if !finalDebitDecimal.MatchString(value) {
						continue
					}
					if strings.ContainsAny(value, "123456789") {
						positive = true
					} else if !stream || trailer {
						finalZero = true
					}
				}
			}
		}
	}

	inspect(headers, false)
	// net/http populates Trailer while reading the body. It is safe to inspect
	// only after EOF, including when the upstream supplied an ID there.
	if eof {
		inspect(trailers, true)
	}
	if ids != 1 || !utf8.ValidString(requestID) || !ProviderProfitRequestIDUsable(requestID) {
		return "", "unknown"
	}
	if positive {
		return requestID, "charged"
	}
	if eof && amounts == 1 && finalZero {
		return requestID, "reported_zero"
	}
	return requestID, "unknown"
}
