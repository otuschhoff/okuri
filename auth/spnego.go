package auth

import (
	"context"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

const (
	maxNegotiateTokenBytes = 64 * 1024
	spnegoGroupCacheTTL    = 2 * time.Minute
	spnegoGroupCacheMax    = 512
	spnegoAuthTimeout      = 10 * time.Second
	ntlmSignature          = "NTLMSSP\x00"
	asn1ClassApplication   = 1
	spnegoTagMechTypes     = 0
	spnegoTagMechToken     = 2
	negotiateScheme        = "negotiate"
	negotiatePrefix        = "Negotiate "
)

// NegotiateResult holds the verified Kerberos client identity and optional mutual-auth token.
type NegotiateResult struct {
	Principal  string
	Realm      string
	ReplyToken []byte
}

// NegotiateVerifier verifies a decoded Kerberos GSSAPI / SPNEGO token.
type NegotiateVerifier interface {
	VerifyNegotiate(ctx context.Context, token []byte) (NegotiateResult, error)
	Close() error
}

// GroupAuthorizer resolves a verified Kerberos principal to an okuri [Role] and profile metadata.
type GroupAuthorizer interface {
	Authorize(ctx context.Context, principal, realm string) (Role, string, string, error)
	Close(ctx context.Context) error
}

type cachedAuthResult struct {
	role        Role
	displayName string
	email       string
	expiresAt   time.Time
}

// SPNEGOHandler implements RFC 4559 HTTP Negotiate (Kerberos/GSSAPI only — NTLM rejected fail-closed)
// with singleflight-coalesced, TTL-cached group authorization.
type SPNEGOHandler struct {
	verifier   NegotiateVerifier
	authorizer GroupAuthorizer
	sessions   *SessionStore
	now        func() time.Time

	sf      singleflight.Group
	cacheMu sync.Mutex
	cache   map[string]cachedAuthResult
}

// NewSPNEGOHandler constructs an [SPNEGOHandler].
func NewSPNEGOHandler(
	verifier NegotiateVerifier,
	authorizer GroupAuthorizer,
	sessions *SessionStore,
	now func() time.Time,
) *SPNEGOHandler {
	if now == nil {
		now = time.Now
	}
	return &SPNEGOHandler{
		verifier:   verifier,
		authorizer: authorizer,
		sessions:   sessions,
		now:        now,
		cache:      make(map[string]cachedAuthResult),
	}
}

// HandleNegotiate performs RFC 4559 HTTP Negotiate login and mints a server-side session cookie.
func (h *SPNEGOHandler) HandleNegotiate(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	if h == nil || h.verifier == nil || h.authorizer == nil || h.sessions == nil {
		http.Error(w, "spnego handler unavailable", http.StatusInternalServerError)
		return
	}
	b64Token, ok := parseNegotiateHeader(r.Header.Get("Authorization"))
	if !ok {
		w.Header().Set("WWW-Authenticate", "Negotiate")
		http.Error(w, ErrUnauthenticated.Error(), http.StatusUnauthorized)
		return
	}
	// Reject oversized tokens before allocating a decoded byte slice.
	if b64Token == "" || base64.StdEncoding.DecodedLen(len(b64Token)) > maxNegotiateTokenBytes {
		w.Header().Set("WWW-Authenticate", "Negotiate")
		http.Error(w, ErrInvalidToken.Error(), http.StatusUnauthorized)
		return
	}
	rawToken, err := base64.StdEncoding.DecodeString(b64Token)
	if err != nil {
		w.Header().Set("WWW-Authenticate", "Negotiate")
		http.Error(w, ErrInvalidToken.Error(), http.StatusUnauthorized)
		return
	}
	mechToken, err := ExtractSPNEGOMechToken(rawToken)
	if err != nil {
		w.Header().Set("WWW-Authenticate", "Negotiate")
		http.Error(w, ErrInvalidToken.Error(), http.StatusUnauthorized)
		return
	}

	res, err := h.verifier.VerifyNegotiate(r.Context(), mechToken)
	if err != nil {
		w.Header().Set("WWW-Authenticate", "Negotiate")
		http.Error(w, ErrInvalidToken.Error(), http.StatusUnauthorized)
		return
	}

	authRes, err := h.authorizeCached(r.Context(), res.Principal, res.Realm)
	if err != nil {
		http.Error(w, "directory authorization failed", http.StatusBadGateway)
		return
	}
	if authRes.role == RoleNone {
		http.Error(w, ErrForbidden.Error(), http.StatusForbidden)
		return
	}

	username := res.Principal
	if res.Realm != "" && !strings.Contains(username, "@") {
		username = res.Principal + "@" + res.Realm
	}
	sessTok, id, err := h.sessions.Create(Identity{
		Subject:     username,
		Username:    username,
		DisplayName: authRes.displayName,
		Email:       authRes.email,
		Role:        authRes.role,
		Provider:    "spnego",
	})
	if err != nil {
		http.Error(w, "session creation failed", http.StatusInternalServerError)
		return
	}
	if len(res.ReplyToken) > 0 {
		w.Header().Set("WWW-Authenticate", negotiatePrefix+base64.StdEncoding.EncodeToString(res.ReplyToken))
	}
	h.sessions.SetCookie(w, sessTok)
	if strings.Contains(r.Header.Get("Accept"), "text/html") {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	payload, encErr := json.Marshal(id)
	if encErr != nil {
		http.Error(w, "encode identity failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(payload)
}

// parseNegotiateHeader parses an RFC 9110 §11.1 case-insensitive "Negotiate <b64>" header.
func parseNegotiateHeader(header string) (string, bool) {
	trimmed := strings.TrimSpace(header)
	scheme, rest, found := strings.Cut(trimmed, " ")
	if !found || !strings.EqualFold(scheme, negotiateScheme) {
		return "", false
	}
	return strings.TrimSpace(rest), true
}

func (h *SPNEGOHandler) authorizeCached(ctx context.Context, principal, realm string) (cachedAuthResult, error) {
	key := strings.ToLower(principal + "@" + realm)
	now := h.now().UTC()

	h.cacheMu.Lock()
	if hit, ok := h.cache[key]; ok && now.Before(hit.expiresAt) {
		h.cacheMu.Unlock()
		return hit, nil
	}
	h.cacheMu.Unlock()

	resCh := h.sf.DoChan(key, func() (any, error) {
		authCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), spnegoAuthTimeout)
		defer cancel()

		role, display, email, authErr := h.authorizer.Authorize(authCtx, principal, realm)
		if authErr != nil {
			return cachedAuthResult{}, fmt.Errorf("group authorizer: %w", authErr)
		}
		fetchedAt := h.now().UTC()
		entry := cachedAuthResult{
			role:        role,
			displayName: display,
			email:       email,
			expiresAt:   fetchedAt.Add(spnegoGroupCacheTTL),
		}
		h.storeCachedAuth(key, entry, fetchedAt)
		return entry, nil
	})
	select {
	case <-ctx.Done():
		return cachedAuthResult{}, fmt.Errorf("authorize principal %q: %w", principal, ctx.Err())
	case res := <-resCh:
		if res.Err != nil {
			return cachedAuthResult{}, fmt.Errorf("authorize principal %q: %w", principal, res.Err)
		}
		authRes, ok := res.Val.(cachedAuthResult)
		if !ok {
			return cachedAuthResult{}, fmt.Errorf("%w: unexpected auth cache type", ErrInvalidToken)
		}
		return authRes, nil
	}
}

func (h *SPNEGOHandler) storeCachedAuth(key string, entry cachedAuthResult, now time.Time) {
	h.cacheMu.Lock()
	defer h.cacheMu.Unlock()
	if len(h.cache) >= spnegoGroupCacheMax {
		for k, v := range h.cache {
			if !now.Before(v.expiresAt) {
				delete(h.cache, k)
			}
		}
	}
	if len(h.cache) >= spnegoGroupCacheMax {
		var oldestKey string
		var oldestExp time.Time
		first := true
		for k, v := range h.cache {
			if first || v.expiresAt.Before(oldestExp) {
				oldestKey = k
				oldestExp = v.expiresAt
				first = false
			}
		}
		if !first {
			delete(h.cache, oldestKey)
		}
	}
	h.cache[key] = entry
}

func hasNTLMSignature(b []byte) bool {
	if len(b) < len(ntlmSignature) {
		return false
	}
	for i := range len(ntlmSignature) {
		if b[i] != ntlmSignature[i] {
			return false
		}
	}
	return true
}

// ExtractSPNEGOMechToken validates raw (capped to 64 KiB), rejects NTLM tokens fail-closed,
// unwraps RFC 4178 SPNEGO NegTokenInit wrappers to extract the inner Kerberos AP-REQ mechToken,
// or returns a raw RFC 4121 GSS-API KRB5 token directly.
func ExtractSPNEGOMechToken(raw []byte) ([]byte, error) {
	if len(raw) == 0 || len(raw) > maxNegotiateTokenBytes {
		return nil, fmt.Errorf("%w: negotiate token length %d out of bounds", ErrInvalidToken, len(raw))
	}
	if hasNTLMSignature(raw) {
		return nil, fmt.Errorf("%w: NTLM tokens are rejected (Kerberos required)", ErrInvalidToken)
	}
	var outer asn1.RawValue
	rest, err := asn1.Unmarshal(raw, &outer)
	if err != nil || len(rest) != 0 || outer.Class != asn1ClassApplication || outer.Tag != 0 || !outer.IsCompound {
		return nil, fmt.Errorf("%w: malformed GSS-API initial context token", ErrInvalidToken)
	}
	var mechOID asn1.ObjectIdentifier
	inner, err := asn1.Unmarshal(outer.Bytes, &mechOID)
	if err != nil {
		return nil, fmt.Errorf("%w: malformed GSS-API mechanism OID", ErrInvalidToken)
	}

	oidSPNEGO := asn1.ObjectIdentifier{1, 3, 6, 1, 5, 5, 2}
	oidKRB5 := asn1.ObjectIdentifier{1, 2, 840, 113554, 1, 2, 2}
	oidMSKRB5 := asn1.ObjectIdentifier{1, 2, 840, 48018, 1, 2, 2}

	if mechOID.Equal(oidKRB5) || mechOID.Equal(oidMSKRB5) {
		return raw, nil
	}
	if !mechOID.Equal(oidSPNEGO) {
		return nil, fmt.Errorf("%w: unsupported GSS-API OID %s", ErrInvalidToken, mechOID.String())
	}
	return unwrapNegTokenInit(inner, oidKRB5, oidMSKRB5)
}

func unwrapNegTokenInit(body []byte, oidKRB5, oidMSKRB5 asn1.ObjectIdentifier) ([]byte, error) {
	var tagged asn1.RawValue
	rest, err := asn1.Unmarshal(body, &tagged)
	if err != nil || len(rest) != 0 || tagged.Class != asn1.ClassContextSpecific || tagged.Tag != 0 || !tagged.IsCompound {
		return nil, fmt.Errorf("%w: expected SPNEGO NegTokenInit", ErrInvalidToken)
	}
	var seq asn1.RawValue
	rest, err = asn1.Unmarshal(tagged.Bytes, &seq)
	if err != nil || len(rest) != 0 || seq.Class != asn1.ClassUniversal || seq.Tag != asn1.TagSequence || !seq.IsCompound {
		return nil, fmt.Errorf("%w: malformed NegTokenInit sequence", ErrInvalidToken)
	}

	hasKRB5, mechToken, err := parseNegTokenInitFields(seq.Bytes, oidKRB5, oidMSKRB5)
	if err != nil {
		return nil, err
	}
	if !hasKRB5 || len(mechToken) == 0 || hasNTLMSignature(mechToken) {
		return nil, fmt.Errorf("%w: SPNEGO token does not contain a Kerberos mechToken", ErrInvalidToken)
	}
	return mechToken, nil
}

func parseNegTokenInitFields(cursor []byte, oidKRB5, oidMSKRB5 asn1.ObjectIdentifier) (bool, []byte, error) {
	hasKRB5 := false
	var mechToken []byte
	for len(cursor) > 0 {
		var field asn1.RawValue
		var err error
		cursor, err = asn1.Unmarshal(cursor, &field)
		if err != nil || field.Class != asn1.ClassContextSpecific {
			return false, nil, fmt.Errorf("%w: malformed NegTokenInit field", ErrInvalidToken)
		}
		switch field.Tag {
		case spnegoTagMechTypes:
			ok, oidErr := containsKRB5OID(field.Bytes, oidKRB5, oidMSKRB5)
			if oidErr != nil {
				return false, nil, oidErr
			}
			hasKRB5 = hasKRB5 || ok
		case spnegoTagMechToken:
			if _, tokErr := asn1.Unmarshal(field.Bytes, &mechToken); tokErr != nil {
				return false, nil, fmt.Errorf("%w: malformed mechToken", ErrInvalidToken)
			}
		}
	}
	return hasKRB5, mechToken, nil
}

func containsKRB5OID(raw []byte, oidKRB5, oidMSKRB5 asn1.ObjectIdentifier) (bool, error) {
	var oids []asn1.ObjectIdentifier
	if _, err := asn1.Unmarshal(raw, &oids); err != nil {
		return false, fmt.Errorf("%w: malformed mechTypes", ErrInvalidToken)
	}
	for _, oid := range oids {
		if oid.Equal(oidKRB5) || oid.Equal(oidMSKRB5) {
			return true, nil
		}
	}
	return false, nil
}
