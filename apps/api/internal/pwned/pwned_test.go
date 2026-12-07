package pwned

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type testTransport func(*http.Request) (*http.Response, error)

func (f testTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRangeCheck(t *testing.T) {
	const suffix = "1E4C9B93F3F0682250B6CF8331B7EE68FD8"
	for _, tc := range []struct {
		name   string
		status int
		body   string
		err    error
		want   Result
	}{
		{name: "match", status: 200, body: suffix + ":4", want: Pwned},
		{name: "no match", status: 200, body: strings.Repeat("A", 35) + ":3", want: Clean},
		{name: "padding", status: 200, body: suffix + ":0", want: Clean},
		{name: "upstream error", status: 500, body: suffix + ":4", want: Unknown},
		{name: "timeout", err: context.DeadlineExceeded, want: Unknown},
		{name: "connection error", err: errors.New("test connection error"), want: Unknown},
		{name: "invalid payload", status: 200, body: "invalid", want: Unknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checker := Checker{HTTP: &http.Client{Transport: testTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() != "https://api.pwnedpasswords.com/range/5BAA6" || r.Header.Get("Add-Padding") != "true" || r.Body != nil {
					t.Fatal("unexpected HIBP request")
				}
				if tc.err != nil {
					return nil, tc.err
				}
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})}}
			if got := checker.Check(t.Context(), "password"); got != tc.want {
				t.Fatalf("result = %v, want %v", got, tc.want)
			}
		})
	}
}
