package service

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFinalDebitHeaderStatus(t *testing.T) {
	const (
		id        = "client:b1b16f8a-a1c9-4257-8b35-2d0ca6ba42df"
		idName    = "X-Provider-Request-Id"
		debitName = "X-Final-Debit"
	)
	rule := FinalDebitHeaderRule{Site: "https://supplier.example", RequestIDHeader: idName, DebitHeader: debitName}
	withID := http.Header{idName: {id}}
	zero := http.Header{debitName: {"0.00"}}
	zeroAndID := http.Header{idName: {id}, debitName: {"0"}}
	paid := http.Header{debitName: {"0.001"}}
	paidAndID := http.Header{idName: {id}, debitName: {"1.50"}}
	for _, tc := range []struct {
		name              string
		headers, trailers http.Header
		stream, eof       bool
		wantID, want      string
	}{
		{"buffered header zero", zeroAndID, nil, false, true, id, "reported_zero"},
		{"buffered trailer zero", withID, zero, false, true, id, "reported_zero"},
		{"buffered header charge", paidAndID, nil, false, true, id, "charged"},
		{"buffered incomplete zero", zeroAndID, nil, false, false, "", "unknown"},
		{"buffered incomplete charge", paidAndID, nil, false, false, "", "unknown"},
		{"stream header zero", zeroAndID, nil, true, true, id, "unknown"},
		{"stream header charge", paidAndID, nil, true, true, id, "charged"},
		{"stream header charge before EOF", paidAndID, nil, true, false, id, "charged"},
		{"stream trailer charge", withID, paid, true, true, id, "charged"},
		{"stream trailer zero", withID, zero, true, true, id, "reported_zero"},
		{"stream ID in trailer", nil, zeroAndID, true, true, id, "reported_zero"},
		{"stream trailer before EOF", withID, zero, true, false, id, "unknown"},
		{"stream premature header and trailer zero", zeroAndID, zero, true, true, id, "unknown"},
		{"stream charges before zero", paidAndID, zero, true, true, id, "charged"},
		{"stream charges after zero", zeroAndID, paid, true, true, id, "charged"},
		{"stream invalid header and trailer zero", http.Header{idName: {id}, debitName: {"bad"}}, zero, true, true, id, "unknown"},
		{"duplicate amount", withID, http.Header{debitName: {"0", "0"}}, false, true, id, "unknown"},
		{"positive among duplicate amounts", withID, http.Header{debitName: {"0", "1", "bad"}}, true, true, id, "charged"},
		{"duplicate amount mixed case", withID, http.Header{debitName: {"0"}, "x-final-debit": {"0"}}, false, true, id, "unknown"},
		{"mixed case names", http.Header{"x-Provider-request-id": {id}, "x-FINAL-debit": {"0.0"}}, nil, false, true, id, "reported_zero"},
		{"missing debit", withID, nil, false, true, id, "unknown"},
		{"missing ID", zero, nil, false, true, "", "unknown"},
		{"multiple ID lines", http.Header{idName: {id, id}}, zero, true, true, "", "unknown"},
		{"duplicate ID mixed case", http.Header{idName: {id}, "x-provider-request-id": {id}}, paid, false, true, "", "unknown"},
		{"duplicate ID in trailer", zeroAndID, withID, false, true, "", "unknown"},
		{"conflicting IDs", withID, http.Header{idName: {"different"}, debitName: {"1"}}, true, true, "", "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gotID, status := finalDebitHeaderStatus(rule, tc.headers, tc.trailers, tc.stream, tc.eof)
			require.Equal(t, tc.wantID, gotID)
			require.Equal(t, tc.want, status)
		})
	}
	for _, invalid := range []string{"", "0,0", "0, 0", "-0", "-0.1", "+1", "0.", "00.0", ".0", "1e-500", "NaN", "Inf", "0x0", " 0", "0 ", "0\n", "０"} {
		_, status := finalDebitHeaderStatus(rule, withID, http.Header{debitName: {invalid}}, true, true)
		require.Equal(t, "unknown", status, "invalid debit %q", invalid)
	}
	for _, invalid := range []string{"", " ", "a b", "a,b", "a\tb", "id\r\nother", strings.Repeat("x", 125), "\xff"} {
		gotID, status := finalDebitHeaderStatus(rule, http.Header{idName: {invalid}}, zero, true, true)
		require.Empty(t, gotID)
		require.Equal(t, "unknown", status, "invalid ID %q", invalid)
	}
	tiny := "0." + strings.Repeat("0", 500) + "1"
	_, status := finalDebitHeaderStatus(rule, withID, http.Header{debitName: {tiny}}, true, true)
	require.Equal(t, "charged", status)
	rule.DebitHeader = strings.ToLower(idName)
	_, status = finalDebitHeaderStatus(rule, http.Header{idName: {"0"}}, nil, false, true)
	require.Equal(t, "unknown", status)
}
