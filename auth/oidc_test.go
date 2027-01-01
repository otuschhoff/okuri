package auth_test

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/otuschhoff/okuri/auth"
)

func signTestJWT(t *testing.T, priv *rsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()
	hdrJSON, err := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT", "kid": kid})
	if err != nil {
		t.Fatalf("marshal header: %v", err)
	}
	payloadJSON, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	signingInput := base64.RawURLEncoding.EncodeToString(hdrJSON) + "." +
		base64.RawURLEncoding.EncodeToString(payloadJSON)
	digest := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatalf("sign jwt: %v", err)
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func newMockOIDCServer(t *testing.T, priv *rsa.PrivateKey, kid, clientID string, now time.Time, getNonce func() string) *httptest.Server {
	t.Helper()
	var srvURL string
	idp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			if encErr := json.NewEncoder(w).Encode(map[string]string{
				"issuer":                 srvURL,
				"authorization_endpoint": srvURL + "/authorize",
				"token_endpoint":         srvURL + "/token",
				"jwks_uri":               srvURL + "/jwks",
			}); encErr != nil {
				t.Errorf("encode discovery: %v", encErr)
			}
		case "/jwks":
			eBytes := big.NewInt(int64(priv.E)).Bytes()
			type jwkDoc struct {
				Keys []map[string]string `json:"keys"`
			}
			if encErr := json.NewEncoder(w).Encode(jwkDoc{
				Keys: []map[string]string{{
					"kty": "RSA",
					"use": "sig",
					"alg": "RS256",
					"kid": kid,
					"n":   base64.RawURLEncoding.EncodeToString(priv.N.Bytes()),
					"e":   base64.RawURLEncoding.EncodeToString(eBytes),
				}},
			}); encErr != nil {
				t.Errorf("encode jwks: %v", encErr)
			}
		case "/token":
			if parseErr := r.ParseForm(); parseErr != nil || r.FormValue("code_verifier") == "" {
				http.Error(w, "invalid token request", http.StatusBadRequest)
				return
			}
			tok := signTestJWT(t, priv, kid, map[string]any{
				"iss":                srvURL,
				"sub":                "sub-123",
				"oid":                "oid-456",
				"aud":                clientID,
				"exp":                now.Add(time.Hour).Unix(),
				"nbf":                now.Add(-time.Minute).Unix(),
				"nonce":              getNonce(),
				"preferred_username": "alice@example.com",
				"name":               "Alice Dispatch",
				"groups":             []string{"grp-admin"},
			})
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

func TestOIDCLoginAndCallbackFlow(t *testing.T) {
	t.Parallel()

	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	const kid = "test-kid-1"
	const clientID = "okuri-client-id"
	now := time.Date(2026, time.December, 30, 12, 0, 0, 0, time.UTC)

	var lastNonce string
	idp := newMockOIDCServer(t, priv, kid, clientID, now, func() string { return lastNonce })
	defer idp.Close()
	srvURL := idp.URL

	sessions := auth.NewSessionStore(auth.SessionStoreOptions{
		SecureCookie: false,
		Now:          func() time.Time { return now },
	})
	handler := auth.NewOIDCHandler(auth.OIDCOptions{
		IssuerURL:    srvURL,
		ClientID:     clientID,
		RedirectURL:  "http://127.0.0.1:8080/auth/callback",
		AdminGroups:  []string{"grp-admin"},
		SecureCookie: false,
		HTTPClient:   idp.Client(),
		Now:          func() time.Time { return now },
	}, sessions)

	ctx := context.Background()

	// Step 1: Login redirect sets bind cookie and PKCE parameters.
	loginRec := httptest.NewRecorder()
	handler.HandleLogin(loginRec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/auth/login", nil))
	if loginRec.Code != http.StatusFound {
		t.Fatalf("HandleLogin code=%d, want 302", loginRec.Code)
	}
	redirURL, err := url.Parse(loginRec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse redirect: %v", err)
	}
	state := redirURL.Query().Get("state")
	lastNonce = redirURL.Query().Get("nonce")
	if state == "" || lastNonce == "" || redirURL.Query().Get("code_challenge_method") != "S256" {
		t.Fatalf("missing OIDC PKCE params in %q", redirURL.String())
	}

	// Step 2: Callback exchanges code, verifies RS256 ID token, and sets session cookie.
	cbReq := httptest.NewRequestWithContext(ctx, http.MethodGet, "/auth/callback?code=abc&state="+url.QueryEscape(state), nil)
	for _, c := range loginRec.Result().Cookies() {
		cbReq.AddCookie(c)
	}
	cbRec := httptest.NewRecorder()
	handler.HandleCallback(cbRec, cbReq)
	if cbRec.Code != http.StatusFound {
		t.Fatalf("HandleCallback code=%d body=%q", cbRec.Code, cbRec.Body.String())
	}
	if sessions.Count() != 1 {
		t.Fatalf("session count = %d, want 1", sessions.Count())
	}

	// Step 3: Replaying the same state must fail (single-use state).
	replayRec := httptest.NewRecorder()
	handler.HandleCallback(replayRec, cbReq)
	if replayRec.Code != http.StatusUnauthorized {
		t.Fatalf("state replay code=%d, want 401", replayRec.Code)
	}
}

func TestOIDCDeepLinkRedirectAndOpenRedirectGuard(t *testing.T) {
	t.Parallel()

	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	var lastNonce string
	idp := newMockOIDCServer(t, priv, "kid-2", "client-id-1", now, func() string { return lastNonce })
	defer idp.Close()

	sessions := auth.NewSessionStore(auth.SessionStoreOptions{
		IdleTimeout: 30 * time.Minute,
		MaxLifetime: 8 * time.Hour,
		MaxSessions: 16,
		Now:         func() time.Time { return now },
	})
	handler := auth.NewOIDCHandler(auth.OIDCOptions{
		IssuerURL:   idp.URL,
		ClientID:    "client-id-1",
		RedirectURL: "https://okuri.example.internal/auth/callback",
		AdminGroups: []string{"grp-admin"},
		HTTPClient:  idp.Client(),
		Now:         func() time.Time { return now },
	}, sessions)

	cases := []struct {
		name     string
		next     string
		wantDest string
	}{
		{name: "deep link consignment", next: "/consignments/3031", wantDest: "/consignments/3031"},
		{name: "deep link with query", next: "/masterdata/bPart?q=SC1722", wantDest: "/masterdata/bPart?q=SC1722"},
		{name: "external URL blocked", next: "https://evil.invalid/phish", wantDest: "/"},
		{name: "protocol-relative URL blocked", next: "//evil.invalid/phish", wantDest: "/"},
		{name: "backslash open redirect blocked", next: `/\evil.invalid`, wantDest: "/"},
		{name: "auth loop blocked", next: "/auth/login", wantDest: "/"},
	}

	ctx := context.Background()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			loginRec := httptest.NewRecorder()
			loginURL := "/auth/login?next=" + url.QueryEscape(tc.next)
			handler.HandleLogin(loginRec, httptest.NewRequestWithContext(ctx, http.MethodGet, loginURL, nil))
			if loginRec.Code != http.StatusFound {
				t.Fatalf("HandleLogin code=%d", loginRec.Code)
			}
			redir, pErr := url.Parse(loginRec.Header().Get("Location"))
			if pErr != nil {
				t.Fatalf("parse login redirect: %v", pErr)
			}
			state := redir.Query().Get("state")
			lastNonce = redir.Query().Get("nonce")

			cbReq := httptest.NewRequestWithContext(ctx, http.MethodGet, "/auth/callback?code=ok&state="+url.QueryEscape(state), nil)
			for _, c := range loginRec.Result().Cookies() {
				cbReq.AddCookie(c)
			}
			cbRec := httptest.NewRecorder()
			handler.HandleCallback(cbRec, cbReq)
			if cbRec.Code != http.StatusFound {
				t.Fatalf("HandleCallback code=%d body=%q", cbRec.Code, cbRec.Body.String())
			}
			if got := cbRec.Header().Get("Location"); got != tc.wantDest {
				t.Fatalf("callback redirect Location=%q, want %q", got, tc.wantDest)
			}
		})
	}
}
