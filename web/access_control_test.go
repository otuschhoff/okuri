package web

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/otuschhoff/okuri/config"
)

func TestAccessControlMiddleware_CIDRsAndHosts(t *testing.T) {
	t.Parallel()

	srv := NewServer(Dependencies{
		Config: config.Config{
			Server: config.ServerConfig{
				AllowedHosts:   []string{"okuri.example.test", "*.internal.test", "127.0.0.1"},
				AllowedCIDRs:   []string{"127.0.0.1/32", "10.20.0.0/16", "::1"},
				TrustedProxies: []string{"192.0.2.10/32"},
			},
		},
	})

	cases := []struct {
		name       string
		remoteAddr string
		host       string
		xff        string
		wantCode   int
	}{
		{
			name:       "allowed CIDR and exact host with port",
			remoteAddr: "10.20.3.4:54321",
			host:       "okuri.example.test:8443",
			wantCode:   http.StatusOK,
		},
		{
			name:       "allowed CIDR and wildcard subdomain host",
			remoteAddr: "10.20.3.4:54321",
			host:       "app.internal.test:8443",
			wantCode:   http.StatusOK,
		},
		{
			name:       "IPv4-mapped IPv6 loopback allowed",
			remoteAddr: "[::ffff:127.0.0.1]:44444",
			host:       "127.0.0.1:8443",
			wantCode:   http.StatusOK,
		},
		{
			name:       "disallowed client IP blocked with 403",
			remoteAddr: "203.0.113.99:55555",
			host:       "okuri.example.test:8443",
			wantCode:   http.StatusForbidden,
		},
		{
			name:       "untrusted proxy cannot spoof X-Forwarded-For",
			remoteAddr: "203.0.113.99:55555",
			host:       "okuri.example.test:8443",
			xff:        "10.20.1.1",
			wantCode:   http.StatusForbidden,
		},
		{
			name:       "trusted proxy forwards allowed client IP",
			remoteAddr: "192.0.2.10:55555",
			host:       "okuri.example.test:8443",
			xff:        "10.20.1.1",
			wantCode:   http.StatusOK,
		},
		{
			name:       "trusted proxy forwards disallowed client IP",
			remoteAddr: "192.0.2.10:55555",
			host:       "okuri.example.test:8443",
			xff:        "198.51.100.7",
			wantCode:   http.StatusForbidden,
		},
		{
			name:       "disallowed Host header blocked with 421",
			remoteAddr: "10.20.3.4:54321",
			host:       "evil.attacker.invalid:8443",
			wantCode:   http.StatusMisdirectedRequest,
		},
		{
			name:       "wildcard does not match apex domain",
			remoteAddr: "10.20.3.4:54321",
			host:       "internal.test:8443",
			wantCode:   http.StatusMisdirectedRequest,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+tc.host+"/healthz", nil)
			req.RemoteAddr = tc.remoteAddr
			req.Host = tc.host
			if tc.xff != "" {
				req.Header.Set("X-Forwarded-For", tc.xff)
			}
			rec := httptest.NewRecorder()
			srv.Handler().ServeHTTP(rec, req)
			if rec.Code != tc.wantCode {
				t.Fatalf("status=%d want=%d body=%s", rec.Code, tc.wantCode, rec.Body.String())
			}
		})
	}
}
