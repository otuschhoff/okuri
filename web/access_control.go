package web

import (
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"

	"github.com/otuschhoff/okuri/audit"
	"github.com/otuschhoff/okuri/config"
)

type accessPolicy struct {
	allowedHosts   []string
	allowedCIDRs   []netip.Prefix
	trustedProxies []netip.Prefix
}

func parseOptionalCIDRs(entries []string, field string, logger *slog.Logger) []netip.Prefix {
	if len(entries) == 0 {
		return nil
	}
	prefixes, err := config.ParseCIDRList(entries)
	if err != nil {
		if logger != nil {
			logger.Error("invalid CIDR config ignored", "field", field, "error", err.Error())
		}
		return nil
	}
	return prefixes
}

func newAccessPolicy(cfg config.ServerConfig, logger *slog.Logger) *accessPolicy {
	p := &accessPolicy{
		allowedCIDRs:   parseOptionalCIDRs(cfg.AllowedCIDRs, "server.allowed_cidrs", logger),
		trustedProxies: parseOptionalCIDRs(cfg.TrustedProxies, "server.trusted_proxies", logger),
	}
	for _, raw := range cfg.AllowedHosts {
		h := strings.ToLower(strings.TrimSpace(raw))
		if h != "" {
			p.allowedHosts = append(p.allowedHosts, h)
		}
	}
	return p
}

func (p *accessPolicy) enabled() bool {
	return p != nil && (len(p.allowedHosts) > 0 || len(p.allowedCIDRs) > 0)
}

func (p *accessPolicy) hostAllowed(rawHost string) bool {
	if len(p.allowedHosts) == 0 {
		return true
	}
	host := extractHostname(rawHost)
	if host == "" {
		return false
	}
	for _, pattern := range p.allowedHosts {
		if pattern == host {
			return true
		}
		if strings.HasPrefix(pattern, "*.") {
			suffix := pattern[1:] // ".example.com"
			if len(host) > len(suffix) && strings.HasSuffix(host, suffix) {
				return true
			}
		}
	}
	return false
}

func (p *accessPolicy) clientIPAllowed(r *http.Request) (netip.Addr, bool) {
	addr := resolveClientIP(r, p.trustedProxies)
	if len(p.allowedCIDRs) == 0 {
		return addr, true
	}
	if !addr.IsValid() {
		return addr, false
	}
	for _, pfx := range p.allowedCIDRs {
		if pfx.Contains(addr) {
			return addr, true
		}
	}
	return addr, false
}

func extractHostname(rawHost string) string {
	h := strings.TrimSpace(rawHost)
	if h == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	} else if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		h = h[1 : len(h)-1]
	}
	h = strings.TrimSuffix(h, ".")
	return strings.ToLower(strings.TrimSpace(h))
}

func resolveClientIP(r *http.Request, trustedProxies []netip.Prefix) netip.Addr {
	remote := parseAddr(r.RemoteAddr)
	if !remote.IsValid() || len(trustedProxies) == 0 || !prefixSliceContains(trustedProxies, remote) {
		return remote
	}
	xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For"))
	if xff == "" {
		return remote
	}
	parts := strings.Split(xff, ",")
	for _, part := range slices.Backward(parts) {
		hop := parseAddr(part)
		if !hop.IsValid() {
			return remote
		}
		if !prefixSliceContains(trustedProxies, hop) {
			return hop
		}
	}
	return remote
}

func parseAddr(raw string) netip.Addr {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return netip.Addr{}
	}
	if host, _, err := net.SplitHostPort(trimmed); err == nil {
		trimmed = host
	} else if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
		trimmed = trimmed[1 : len(trimmed)-1]
	}
	addr, err := netip.ParseAddr(trimmed)
	if err != nil {
		return netip.Addr{}
	}
	return addr.Unmap()
}

func prefixSliceContains(prefixes []netip.Prefix, addr netip.Addr) bool {
	for _, pfx := range prefixes {
		if pfx.Contains(addr) {
			return true
		}
	}
	return false
}

func (s *Server) accessControlMiddleware(next http.Handler) http.Handler {
	policy := newAccessPolicy(s.deps.Config.Server, s.deps.Logger)
	if !policy.enabled() {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clientIP, ipOK := policy.clientIPAllowed(r)
		if !ipOK {
			ipStr := r.RemoteAddr
			if clientIP.IsValid() {
				ipStr = clientIP.String()
			}
			s.deps.Logger.WarnContext(r.Context(), "blocked request from disallowed client IP",
				"client_ip", ipStr, "host", r.Host, "path", r.URL.Path)
			if s.deps.Audit != nil {
				s.deps.Audit.Record(r.Context(), audit.Event{
					Actor:      ipStr,
					Role:       "anonymous",
					Action:     "http.access_denied",
					Resource:   "client_ip",
					ResourceID: ipStr,
					Outcome:    audit.OutcomeDenied,
					Detail:     "client IP not in server.allowed_cidrs",
				})
			}
			writeJSONError(w, http.StatusForbidden, "client host not permitted")
			return
		}
		if !policy.hostAllowed(r.Host) {
			s.deps.Logger.WarnContext(r.Context(), "blocked request for disallowed Host header",
				"client_ip", r.RemoteAddr, "host", r.Host, "path", r.URL.Path)
			if s.deps.Audit != nil {
				s.deps.Audit.Record(r.Context(), audit.Event{
					Actor:      r.RemoteAddr,
					Role:       "anonymous",
					Action:     "http.access_denied",
					Resource:   "host_header",
					ResourceID: r.Host,
					Outcome:    audit.OutcomeDenied,
					Detail:     "Host header not in server.allowed_hosts",
				})
			}
			writeJSONError(w, http.StatusMisdirectedRequest, "host not permitted")
			return
		}
		next.ServeHTTP(w, r)
	})
}
