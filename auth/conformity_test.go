package auth_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/otuschhoff/okuri/auth"
)

func TestActorLabelUTF8SafetyAndControlCharStripping(t *testing.T) {
	t.Parallel()

	id := auth.Identity{
		Username: "\x1b[31m" + strings.Repeat("Müller送り", 25) + "\x7f",
		Provider: "oidc",
	}
	got := id.ActorLabel()
	if len(got) > 128 || !utf8.ValidString(got) {
		t.Fatalf("ActorLabel invalid UTF-8 or length > 128: len=%d valid=%v %q", len(got), utf8.ValidString(got), got)
	}
	if strings.ContainsAny(got, "\x1b\x7f\r\n\x00") {
		t.Fatalf("ActorLabel retained control characters: %q", got)
	}

	if fallback := (auth.Identity{}).ActorLabel(); fallback != "unknown" {
		t.Fatalf("empty Identity.ActorLabel() = %q, want unknown", fallback)
	}
}

func TestSessionStoreExpiredCreateAndVerifyCSRFAndNilStoreMiddleware(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.December, 30, 12, 0, 0, 0, time.UTC)
	store := auth.NewSessionStore(auth.SessionStoreOptions{
		IdleTimeout: 5 * time.Minute,
		MaxLifetime: 15 * time.Minute,
		Now:         func() time.Time { return now },
	})

	// Create must reject an already-expired identity.
	if _, _, err := store.Create(auth.Identity{
		Username:  "expired@example.com",
		Role:      auth.RoleViewer,
		ExpiresAt: now.Add(-time.Second),
	}); !errors.Is(err, auth.ErrSessionExpired) {
		t.Fatalf("Create(expired) = %v, want ErrSessionExpired", err)
	}

	tok, id, err := store.Create(auth.Identity{Username: "live@example.com", Role: auth.RoleOperator})
	if err != nil {
		t.Fatalf("Create(live): %v", err)
	}
	if !store.VerifyCSRF(tok, id.CSRFToken) {
		t.Fatal("expected VerifyCSRF == true while active")
	}

	// Advance past idle expiry: VerifyCSRF must fail AND evict the expired session.
	now = now.Add(6 * time.Minute)
	if store.VerifyCSRF(tok, id.CSRFToken) {
		t.Fatal("expected VerifyCSRF == false after idle expiry")
	}
	if store.Count() != 0 {
		t.Fatalf("expired session not evicted by VerifyCSRF: count=%d", store.Count())
	}

	// RequireRole with nil store must fail closed with 500 + Cache-Control: no-store.
	nilProtected := auth.RequireRole(nil, auth.RoleViewer, false)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	rec := httptest.NewRecorder()
	nilProtected.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/test", nil))
	if rec.Code != http.StatusInternalServerError || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("nil store middleware: code=%d cc=%q", rec.Code, rec.Header().Get("Cache-Control"))
	}
}

func newOIDCConformityIDP(
	t *testing.T,
	priv *rsa.PrivateKey,
	jwksHits *atomic.Int32,
	nextToken *atomic.Value,
) *httptest.Server {
	t.Helper()
	var srvURL string
	idp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			if encErr := json.NewEncoder(w).Encode(map[string]string{
				"issuer":                 srvURL,
				"authorization_endpoint": srvURL + "/authorize?tenant=corp",
				"token_endpoint":         srvURL + "/token",
				"jwks_uri":               srvURL + "/jwks",
			}); encErr != nil {
				t.Errorf("encode discovery: %v", encErr)
			}
		case "/jwks":
			jwksHits.Add(1)
			eBytes := big.NewInt(int64(priv.E)).Bytes()
			nB64 := base64.RawURLEncoding.EncodeToString(priv.N.Bytes())
			eB64 := base64.RawURLEncoding.EncodeToString(eBytes)
			type jwkDoc struct {
				Keys []map[string]string `json:"keys"`
			}
			if encErr := json.NewEncoder(w).Encode(jwkDoc{
				Keys: []map[string]string{
					// RFC 7517 encryption-only key must be ignored for RS256 verification.
					{"kty": "RSA", "use": "enc", "alg": "RS256", "kid": "enc-only", "n": nB64, "e": eB64},
					// Non-RS256 signing key must be ignored.
					{"kty": "RSA", "use": "sig", "alg": "RS384", "kid": "rs384-only", "n": nB64, "e": eB64},
					// Valid RS256 signing key.
					{"kty": "RSA", "use": "sig", "alg": "RS256", "kid": "valid-kid", "n": nB64, "e": eB64},
				},
			}); encErr != nil {
				t.Errorf("encode jwks: %v", encErr)
			}
		case "/token":
			tok, _ := nextToken.Load().(string)
			if encErr := json.NewEncoder(w).Encode(map[string]string{"id_token": tok}); encErr != nil {
				t.Errorf("encode token: %v", encErr)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	srvURL = idp.URL
	return idp
}

func TestOIDCConformityQueryMergeJWKFilteringAndUnknownKidCooldown(t *testing.T) {
	t.Parallel()

	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	now := time.Date(2026, time.December, 30, 12, 0, 0, 0, time.UTC)

	var (
		jwksHits  atomic.Int32
		nextToken atomic.Value
	)
	idp := newOIDCConformityIDP(t, priv, &jwksHits, &nextToken)
	defer idp.Close()
	srvURL := idp.URL

	sessions := auth.NewSessionStore(auth.SessionStoreOptions{Now: func() time.Time { return now }})
	h := auth.NewOIDCHandler(auth.OIDCOptions{
		IssuerURL:    srvURL,
		ClientID:     "okuri-cli",
		RedirectURL:  "http://localhost/auth/callback",
		AdminGroups:  []string{"grp-admin"},
		SecureCookie: false,
		HTTPClient:   idp.Client(),
		Now:          func() time.Time { return now },
	}, sessions)

	startLogin := func() (string, string, *http.Cookie) {
		t.Helper()
		rec := httptest.NewRecorder()
		h.HandleLogin(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/auth/login", nil))
		if rec.Code != http.StatusFound {
			t.Fatalf("HandleLogin = %d", rec.Code)
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("HandleLogin Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
		}
		u, parseErr := url.Parse(rec.Header().Get("Location"))
		if parseErr != nil {
			t.Fatalf("parse redirect: %v", parseErr)
		}
		// RFC 6749 §3.1: existing query param on authorization_endpoint must be preserved.
		if u.Query().Get("tenant") != "corp" {
			t.Fatalf("existing query param lost in redirect URL: %q", u.String())
		}
		cookies := rec.Result().Cookies()
		if len(cookies) == 0 {
			t.Fatal("missing bind cookie")
		}
		return u.Query().Get("state"), u.Query().Get("nonce"), cookies[0]
	}

	runCallback := func(state string, bind *http.Cookie) int {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/auth/callback?code=abc&state="+url.QueryEscape(state), nil)
		req.AddCookie(bind)
		h.HandleCallback(rec, req)
		return rec.Code
	}

	// 1. Encryption-only key ("enc-only") must be rejected.
	st, nonce, bind := startLogin()
	nextToken.Store(signTestJWT(t, priv, "enc-only", map[string]any{
		"iss": srvURL, "sub": "u1", "aud": "okuri-cli", "exp": now.Add(time.Hour).Unix(), "nonce": nonce, "groups": []string{"grp-admin"},
	}))
	if code := runCallback(st, bind); code != http.StatusUnauthorized {
		t.Fatalf("enc-only JWK callback = %d, want 401", code)
	}

	// 2. Repeated unknown kid requests within cooldown must NOT stampede JWKS endpoint.
	for i := range 3 {
		st, nonce, bind = startLogin()
		nextToken.Store(signTestJWT(t, priv, "missing-kid-"+string(rune('a'+i)), map[string]any{
			"iss": srvURL, "sub": "u1", "aud": "okuri-cli", "exp": now.Add(time.Hour).Unix(), "nonce": nonce, "groups": []string{"grp-admin"},
		}))
		if code := runCallback(st, bind); code != http.StatusUnauthorized {
			t.Fatalf("unknown kid callback = %d, want 401", code)
		}
	}
	if hits := jwksHits.Load(); hits != 1 {
		t.Fatalf("JWKS hits = %d, want 1 (unknown-kid cooldown failed)", hits)
	}

	// 3. Token missing required "sub" claim must be rejected (OIDC Core §2).
	st, nonce, bind = startLogin()
	nextToken.Store(signTestJWT(t, priv, "valid-kid", map[string]any{
		"iss": srvURL, "aud": "okuri-cli", "exp": now.Add(time.Hour).Unix(), "nonce": nonce, "groups": []string{"grp-admin"},
	}))
	if code := runCallback(st, bind); code != http.StatusUnauthorized {
		t.Fatalf("missing sub claim callback = %d, want 401", code)
	}
}

func TestOIDCDiscoveryRejectsIssuerMismatchAndInsecureEndpoints(t *testing.T) {
	t.Parallel()

	var (
		srvURL   string
		discBody atomic.Value
	)
	idp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		body, _ := discBody.Load().(string)
		_, _ = w.Write([]byte(body))
	}))
	defer idp.Close()
	srvURL = idp.URL

	// Case 1: discovery issuer does not match configured IssuerURL.
	discBody.Store(`{"issuer":"https://evil.example.com","authorization_endpoint":"` + srvURL + `/a","token_endpoint":"` + srvURL + `/t","jwks_uri":"` + srvURL + `/j"}`)
	h1 := auth.NewOIDCHandler(auth.OIDCOptions{
		IssuerURL:    srvURL,
		ClientID:     "c",
		RedirectURL:  "http://localhost/cb",
		SecureCookie: false,
		HTTPClient:   idp.Client(),
	}, auth.NewSessionStore(auth.SessionStoreOptions{}))
	rec1 := httptest.NewRecorder()
	h1.HandleLogin(rec1, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/auth/login", nil))
	if rec1.Code != http.StatusBadGateway {
		t.Fatalf("issuer mismatch status = %d, want 502", rec1.Code)
	}

	// Case 2: non-HTTP(S) authorization endpoint (e.g. javascript:) rejected even in dev mode.
	discBody.Store(`{"issuer":"` + srvURL + `","authorization_endpoint":"javascript:alert(1)","token_endpoint":"` + srvURL + `/t","jwks_uri":"` + srvURL + `/j"}`)
	h2 := auth.NewOIDCHandler(auth.OIDCOptions{
		IssuerURL:    srvURL,
		ClientID:     "c",
		RedirectURL:  "http://localhost/cb",
		SecureCookie: false,
		HTTPClient:   idp.Client(),
	}, auth.NewSessionStore(auth.SessionStoreOptions{}))
	rec2 := httptest.NewRecorder()
	h2.HandleLogin(rec2, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/auth/login", nil))
	if rec2.Code != http.StatusBadGateway {
		t.Fatalf("javascript: endpoint status = %d, want 502", rec2.Code)
	}

	// Case 3: plain http:// endpoint rejected when SecureCookie=true (production mode).
	discBody.Store(`{"issuer":"` + srvURL + `","authorization_endpoint":"` + srvURL + `/a","token_endpoint":"` + srvURL + `/t","jwks_uri":"` + srvURL + `/j"}`)
	h3 := auth.NewOIDCHandler(auth.OIDCOptions{
		IssuerURL:    srvURL,
		ClientID:     "c",
		RedirectURL:  "https://okuri.example.com/cb",
		SecureCookie: true,
		HTTPClient:   idp.Client(),
	}, auth.NewSessionStore(auth.SessionStoreOptions{SecureCookie: true}))
	rec3 := httptest.NewRecorder()
	h3.HandleLogin(rec3, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/auth/login", nil))
	if rec3.Code != http.StatusBadGateway {
		t.Fatalf("http endpoint in secure mode status = %d, want 502", rec3.Code)
	}
}

type blockingAuthorizer struct {
	entered chan struct{}
	release chan struct{}
	calls   atomic.Int32
}

func (b *blockingAuthorizer) Authorize(ctx context.Context, _, _ string) (auth.Role, string, string, error) {
	b.calls.Add(1)
	close(b.entered)
	select {
	case <-b.release:
		return auth.RoleAdmin, "Carol Admin", "carol@example.com", nil
	case <-ctx.Done():
		return auth.RoleNone, "", "", fmt.Errorf("authorizer cancelled: %w", ctx.Err())
	}
}

func (b *blockingAuthorizer) Close(context.Context) error { return nil }

func buildSPNEGONegTokenInit(t *testing.T, mechToken []byte) []byte {
	t.Helper()
	oidSPNEGO := asn1.ObjectIdentifier{1, 3, 6, 1, 5, 5, 2}
	oidKRB5 := asn1.ObjectIdentifier{1, 2, 840, 113554, 1, 2, 2}

	mechTypes, err := asn1.Marshal([]asn1.ObjectIdentifier{oidKRB5})
	if err != nil {
		t.Fatalf("marshal mechTypes: %v", err)
	}
	field0, err := asn1.Marshal(asn1.RawValue{Class: asn1.ClassContextSpecific, Tag: 0, IsCompound: true, Bytes: mechTypes})
	if err != nil {
		t.Fatalf("marshal field0: %v", err)
	}
	octTok, err := asn1.Marshal(mechToken)
	if err != nil {
		t.Fatalf("marshal mechToken: %v", err)
	}
	field2, err := asn1.Marshal(asn1.RawValue{Class: asn1.ClassContextSpecific, Tag: 2, IsCompound: true, Bytes: octTok})
	if err != nil {
		t.Fatalf("marshal field2: %v", err)
	}
	seq, err := asn1.Marshal(asn1.RawValue{Class: asn1.ClassUniversal, Tag: asn1.TagSequence, IsCompound: true, Bytes: append(field0, field2...)})
	if err != nil {
		t.Fatalf("marshal NegTokenInit seq: %v", err)
	}
	negInit, err := asn1.Marshal(asn1.RawValue{Class: asn1.ClassContextSpecific, Tag: 0, IsCompound: true, Bytes: seq})
	if err != nil {
		t.Fatalf("marshal NegTokenInit tag: %v", err)
	}
	spnegoOIDBytes, err := asn1.Marshal(oidSPNEGO)
	if err != nil {
		t.Fatalf("marshal SPNEGO OID: %v", err)
	}
	outer, err := asn1.Marshal(asn1.RawValue{Class: 1, Tag: 0, IsCompound: true, Bytes: append(spnegoOIDBytes, negInit...)})
	if err != nil {
		t.Fatalf("marshal outer GSS token: %v", err)
	}
	return outer
}

func TestSPNEGOConformityRFC9110RFC4178AndSingleflightIsolation(t *testing.T) {
	t.Parallel()

	// 1. RFC 4178 NegTokenInit unwrapping: Kerberos succeeds, wrapped NTLM rejected fail-closed.
	innerKRB := buildRawKRB5GSSToken(t)
	wrappedKRB := buildSPNEGONegTokenInit(t, innerKRB)
	extracted, err := auth.ExtractSPNEGOMechToken(wrappedKRB)
	if err != nil || len(extracted) != len(innerKRB) {
		t.Fatalf("ExtractSPNEGOMechToken(wrapped KRB5) = (%d, %v), want %d bytes", len(extracted), err, len(innerKRB))
	}
	wrappedNTLM := buildSPNEGONegTokenInit(t, append([]byte("NTLMSSP\x00"), 1, 2, 3, 4))
	if _, err := auth.ExtractSPNEGOMechToken(wrappedNTLM); !errors.Is(err, auth.ErrInvalidToken) {
		t.Fatalf("ExtractSPNEGOMechToken(wrapped NTLM) = %v, want ErrInvalidToken", err)
	}

	// 2. Case-insensitive RFC 9110 Negotiate scheme + Cache-Control: no-store + oversized cap.
	sessions := auth.NewSessionStore(auth.SessionStoreOptions{SecureCookie: false})
	authz := &stubAuthorizer{role: auth.RoleViewer}
	h := auth.NewSPNEGOHandler(
		stubVerifier{res: auth.NegotiateResult{Principal: "carol", Realm: "EXAMPLE.INTERNAL"}},
		authz,
		sessions,
		nil,
	)

	recLower := httptest.NewRecorder()
	reqLower := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/auth/negotiate", nil)
	reqLower.Header.Set("Authorization", "negotiate "+base64.StdEncoding.EncodeToString(wrappedKRB))
	h.HandleNegotiate(recLower, reqLower)
	if recLower.Code != http.StatusOK || recLower.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("lowercase negotiate: code=%d cc=%q", recLower.Code, recLower.Header().Get("Cache-Control"))
	}

	recBig := httptest.NewRecorder()
	reqBig := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/auth/negotiate", nil)
	reqBig.Header.Set("Authorization", "Negotiate "+strings.Repeat("A", 100*1024))
	h.HandleNegotiate(recBig, reqBig)
	if recBig.Code != http.StatusUnauthorized {
		t.Fatalf("oversized negotiate token status = %d, want 401", recBig.Code)
	}

	// 3. Singleflight isolation: caller 1 cancelling mid-lookup must not poison coalesced caller 2.
	blockAuthz := &blockingAuthorizer{
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	hIso := auth.NewSPNEGOHandler(
		stubVerifier{res: auth.NegotiateResult{Principal: "dave", Realm: "EXAMPLE.INTERNAL"}},
		blockAuthz,
		auth.NewSessionStore(auth.SessionStoreOptions{}),
		nil,
	)
	authHdr := "Negotiate " + base64.StdEncoding.EncodeToString(innerKRB)

	ctx1, cancel1 := context.WithCancel(t.Context())
	var (
		wg    sync.WaitGroup
		code1 int
		code2 int
	)
	wg.Go(func() {
		r1 := httptest.NewRecorder()
		req1 := httptest.NewRequestWithContext(ctx1, http.MethodGet, "/auth/negotiate", nil)
		req1.Header.Set("Authorization", authHdr)
		hIso.HandleNegotiate(r1, req1)
		code1 = r1.Code
	})

	<-blockAuthz.entered

	wg.Go(func() {
		r2 := httptest.NewRecorder()
		req2 := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/auth/negotiate", nil)
		req2.Header.Set("Authorization", authHdr)
		hIso.HandleNegotiate(r2, req2)
		code2 = r2.Code
	})

	// Cancel caller 1 while caller 2 is coalesced on the same singleflight lookup.
	time.Sleep(15 * time.Millisecond)
	cancel1()
	time.Sleep(15 * time.Millisecond)
	close(blockAuthz.release)
	wg.Wait()

	if code1 != http.StatusBadGateway {
		t.Fatalf("cancelled caller 1 status = %d, want 502", code1)
	}
	if code2 != http.StatusOK {
		t.Fatalf("coalesced caller 2 status = %d, want 200 (poisoned by caller 1 cancel)", code2)
	}
	if blockAuthz.calls.Load() != 1 {
		t.Fatalf("expected single coalesced directory lookup, got %d", blockAuthz.calls.Load())
	}

	// 4. Nil dependencies fail closed with 500 instead of panicking.
	recNil := httptest.NewRecorder()
	(&auth.SPNEGOHandler{}).HandleNegotiate(recNil, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/auth/negotiate", nil))
	if recNil.Code != http.StatusInternalServerError {
		t.Fatalf("uninitialized SPNEGOHandler status = %d, want 500", recNil.Code)
	}
}
