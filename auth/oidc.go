package auth

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

const (
	oidcHTTPTimeout      = 10 * time.Second
	oidcMaxBodyBytes     = 1 << 20 // 1 MiB cap on discovery/JWKS/token responses
	oidcMetadataCacheTTL = 15 * time.Minute
	oidcJWKSMinRefresh   = 30 * time.Second
	oidcLoginStateTTL    = 5 * time.Minute
	oidcMaxPendingLogins = 256
	oidcClockSkew        = 2 * time.Minute
	oidcJWTPartCount     = 3
	oidcBindCookieSecure = "__Host-okuri_oidc_bind"
	oidcBindCookieDev    = "okuri_oidc_bind"
	minRSAModulusBits    = 2048
	minRSAPublicExponent = 3
	maxRSAExponentBytes  = 4
	bitsPerByte          = 8
	maxReturnToBytes     = 512
)

// OIDCOptions configures [NewOIDCHandler].
type OIDCOptions struct {
	IssuerURL      string
	ClientID       string
	ClientSecret   string
	RedirectURL    string
	ViewerGroups   []string
	OperatorGroups []string
	AdminGroups    []string
	SecureCookie   bool
	HTTPClient     *http.Client
	Now            func() time.Time
}

type oidcDiscoveryDoc struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
}

type oidcJWKS struct {
	Keys []oidcJWK `json:"keys"`
}

type oidcJWK struct {
	Kty string `json:"kty"`
	Use string `json:"use"`
	Alg string `json:"alg"`
	Kid string `json:"kid"`
	N   string `json:"n"`
	E   string `json:"e"`
}

type oidcPendingLogin struct {
	nonce        string
	codeVerifier string
	bindToken    string
	returnTo     string
	expiresAt    time.Time
}

type oidcTokenResponse struct {
	IDToken string `json:"id_token"`
}

type oidcJWTHeader struct {
	Alg string `json:"alg"`
	Kid string `json:"kid"`
}

type oidcIDTokenClaims struct {
	Issuer            string          `json:"iss"`
	Subject           string          `json:"sub"`
	ObjectID          string          `json:"oid"`
	Audience          json.RawMessage `json:"aud"`
	ExpiresAt         int64           `json:"exp"`
	NotBefore         int64           `json:"nbf"`
	Nonce             string          `json:"nonce"`
	PreferredUsername string          `json:"preferred_username"`
	UPN               string          `json:"upn"`
	Name              string          `json:"name"`
	Email             string          `json:"email"`
	Roles             []string        `json:"roles"`
	Groups            []string        `json:"groups"`
}

// OIDCHandler implements Microsoft Entra ID OpenID Connect Authorization Code + PKCE (S256)
// with singleflight-coalesced discovery & JWKS caching, RS256 verification, and RBAC mapping.
type OIDCHandler struct {
	opts       OIDCOptions
	sessions   *SessionStore
	httpClient *http.Client
	now        func() time.Time
	bindCookie string

	sf singleflight.Group

	metaMu      sync.Mutex
	metaDoc     oidcDiscoveryDoc
	metaExpires time.Time

	jwksMu        sync.Mutex
	jwksKeys      map[string]*rsa.PublicKey
	jwksExpires   time.Time
	jwksFetchedAt time.Time

	pendingMu sync.Mutex
	pending   map[string]oidcPendingLogin
}

// NewOIDCHandler constructs an [OIDCHandler] backed by sessions.
func NewOIDCHandler(opts OIDCOptions, sessions *SessionStore) *OIDCHandler {
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{
			Timeout: oidcHTTPTimeout,
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
			},
		}
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	bindName := oidcBindCookieDev
	if opts.SecureCookie {
		bindName = oidcBindCookieSecure
	}
	return &OIDCHandler{
		opts:       opts,
		sessions:   sessions,
		httpClient: client,
		now:        nowFn,
		bindCookie: bindName,
		jwksKeys:   make(map[string]*rsa.PublicKey),
		pending:    make(map[string]oidcPendingLogin),
	}
}

// HandleLogin starts the Authorization Code + PKCE (S256) redirect to Entra ID.
func (h *OIDCHandler) HandleLogin(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	if h == nil || h.sessions == nil {
		http.Error(w, "oidc handler unavailable", http.StatusInternalServerError)
		return
	}
	doc, err := h.getDiscovery(r.Context())
	if err != nil {
		http.Error(w, "oidc discovery failed", http.StatusBadGateway)
		return
	}
	authURL, err := url.Parse(doc.AuthorizationEndpoint)
	if err != nil {
		http.Error(w, "invalid oidc authorization endpoint", http.StatusBadGateway)
		return
	}
	state, err := randomBase64URL()
	if err != nil {
		http.Error(w, "failed to generate login state", http.StatusInternalServerError)
		return
	}
	nonce, err := randomBase64URL()
	if err != nil {
		http.Error(w, "failed to generate nonce", http.StatusInternalServerError)
		return
	}
	verifier, err := randomBase64URL()
	if err != nil {
		http.Error(w, "failed to generate pkce verifier", http.StatusInternalServerError)
		return
	}
	bindToken, err := randomBase64URL()
	if err != nil {
		http.Error(w, "failed to generate bind token", http.StatusInternalServerError)
		return
	}

	h.storePending(state, oidcPendingLogin{
		nonce:        nonce,
		codeVerifier: verifier,
		bindToken:    bindToken,
		returnTo:     sanitizeReturnTo(r.URL.Query().Get("next")),
		expiresAt:    h.now().UTC().Add(oidcLoginStateTTL),
	})

	//nolint:gosec // G124: Secure is enforced in production; configurable false only for local dev_mode.
	http.SetCookie(w, &http.Cookie{
		Name:     h.bindCookie,
		Value:    bindToken,
		Path:     "/",
		HttpOnly: true,
		Secure:   h.opts.SecureCookie,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(oidcLoginStateTTL.Seconds()),
	})

	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])

	q := authURL.Query()
	q.Set("response_type", "code")
	q.Set("client_id", h.opts.ClientID)
	q.Set("redirect_uri", h.opts.RedirectURL)
	q.Set("scope", "openid profile email")
	q.Set("state", state)
	q.Set("nonce", nonce)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	authURL.RawQuery = q.Encode()

	http.Redirect(w, r, authURL.String(), http.StatusFound)
}

// HandleCallback validates state, exchanges the authorization code with PKCE,
// verifies the RS256 ID token against Entra JWKS, and mints a server-side session.
func (h *OIDCHandler) HandleCallback(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	if h == nil || h.sessions == nil {
		http.Error(w, "oidc handler unavailable", http.StatusInternalServerError)
		return
	}
	state := strings.TrimSpace(r.URL.Query().Get("state"))
	code := strings.TrimSpace(r.URL.Query().Get("code"))
	if state == "" || code == "" {
		http.Error(w, ErrInvalidToken.Error(), http.StatusBadRequest)
		return
	}

	bindCookie, err := r.Cookie(h.bindCookie)
	if err != nil {
		http.Error(w, ErrInvalidToken.Error(), http.StatusUnauthorized)
		return
	}
	pending, ok := h.consumePending(state, bindCookie.Value)
	if !ok {
		http.Error(w, ErrInvalidToken.Error(), http.StatusUnauthorized)
		return
	}
	//nolint:gosec // G124: Secure is enforced in production; configurable false only for local dev_mode.
	http.SetCookie(w, &http.Cookie{
		Name:     h.bindCookie,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   h.opts.SecureCookie,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})

	doc, err := h.getDiscovery(r.Context())
	if err != nil {
		http.Error(w, "oidc discovery failed", http.StatusBadGateway)
		return
	}
	idToken, err := h.exchangeCode(r.Context(), doc.TokenEndpoint, code, pending.codeVerifier)
	if err != nil {
		http.Error(w, ErrInvalidToken.Error(), http.StatusUnauthorized)
		return
	}
	claims, err := h.verifyIDToken(r.Context(), doc, idToken, pending.nonce)
	if err != nil {
		http.Error(w, ErrInvalidToken.Error(), http.StatusUnauthorized)
		return
	}

	allClaims := make([]string, 0, len(claims.Groups)+len(claims.Roles))
	allClaims = append(allClaims, claims.Groups...)
	allClaims = append(allClaims, claims.Roles...)
	role := ResolveRole(allClaims, h.opts.ViewerGroups, h.opts.OperatorGroups, h.opts.AdminGroups)
	if role == RoleNone {
		http.Error(w, ErrForbidden.Error(), http.StatusForbidden)
		return
	}

	username := firstNonEmpty(claims.PreferredUsername, claims.UPN, claims.Email, claims.Subject)
	subject := firstNonEmpty(claims.ObjectID, claims.Subject)
	now := h.now().UTC()
	sessionExp := time.Unix(claims.ExpiresAt, 0).UTC()
	if !sessionExp.After(now) {
		// Token was accepted within clock skew; cap session lifetime to the skew window.
		sessionExp = now.Add(oidcClockSkew)
	}
	token, _, err := h.sessions.Create(Identity{
		Subject:     subject,
		Username:    username,
		DisplayName: claims.Name,
		Email:       claims.Email,
		Role:        role,
		Provider:    "oidc",
		ExpiresAt:   sessionExp,
	})
	if err != nil {
		http.Error(w, "session creation failed", http.StatusInternalServerError)
		return
	}
	h.sessions.SetCookie(w, token)
	target := sanitizeReturnTo(pending.returnTo)
	http.Redirect(w, r, target, http.StatusFound)
}

// sanitizeReturnTo ensures post-login redirects stay strictly on same-origin
// relative paths (preventing open redirects, scheme/protocol-relative URLs,
// header injection, and /auth/* redirect loops).
func sanitizeReturnTo(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > maxReturnToBytes || s[0] != '/' {
		return "/"
	}
	if len(s) > 1 && (s[1] == '/' || s[1] == '\\') {
		return "/"
	}
	if strings.ContainsAny(s, "\r\n\x00\\") {
		return "/"
	}
	parsed, err := url.Parse(s)
	if err != nil || parsed.Scheme != "" || parsed.Host != "" || !strings.HasPrefix(parsed.Path, "/") {
		return "/"
	}
	if strings.HasPrefix(strings.ToLower(parsed.Path), "/auth/") {
		return "/"
	}
	return parsed.RequestURI()
}

func (h *OIDCHandler) storePending(state string, entry oidcPendingLogin) {
	now := h.now().UTC()
	h.pendingMu.Lock()
	defer h.pendingMu.Unlock()
	for k, v := range h.pending {
		if !now.Before(v.expiresAt) {
			delete(h.pending, k)
		}
	}
	if len(h.pending) >= oidcMaxPendingLogins {
		var oldestKey string
		var oldestExp time.Time
		first := true
		for k, v := range h.pending {
			if first || v.expiresAt.Before(oldestExp) {
				oldestKey = k
				oldestExp = v.expiresAt
				first = false
			}
		}
		if !first {
			delete(h.pending, oldestKey)
		}
	}
	h.pending[state] = entry
}

func (h *OIDCHandler) consumePending(state, bindToken string) (oidcPendingLogin, bool) {
	now := h.now().UTC()
	h.pendingMu.Lock()
	entry, ok := h.pending[state]
	delete(h.pending, state)
	h.pendingMu.Unlock()

	if !ok || !now.Before(entry.expiresAt) {
		return oidcPendingLogin{}, false
	}
	if subtle.ConstantTimeCompare([]byte(entry.bindToken), []byte(bindToken)) != 1 {
		return oidcPendingLogin{}, false
	}
	return entry, true
}

func (h *OIDCHandler) getDiscovery(ctx context.Context) (oidcDiscoveryDoc, error) {
	now := h.now().UTC()
	h.metaMu.Lock()
	if h.metaDoc.Issuer != "" && now.Before(h.metaExpires) {
		doc := h.metaDoc
		h.metaMu.Unlock()
		return doc, nil
	}
	h.metaMu.Unlock()

	resCh := h.sf.DoChan("discovery", func() (any, error) {
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), oidcHTTPTimeout)
		defer cancel()

		metaURL := strings.TrimRight(h.opts.IssuerURL, "/") + "/.well-known/openid-configuration"
		var doc oidcDiscoveryDoc
		if fetchErr := h.fetchJSON(fetchCtx, metaURL, &doc); fetchErr != nil {
			return oidcDiscoveryDoc{}, fetchErr
		}
		if err := h.validateDiscoveryDoc(doc); err != nil {
			return oidcDiscoveryDoc{}, err
		}
		h.metaMu.Lock()
		h.metaDoc = doc
		h.metaExpires = h.now().UTC().Add(oidcMetadataCacheTTL)
		h.metaMu.Unlock()
		return doc, nil
	})
	select {
	case <-ctx.Done():
		return oidcDiscoveryDoc{}, fmt.Errorf("oidc discovery: %w", ctx.Err())
	case res := <-resCh:
		if res.Err != nil {
			return oidcDiscoveryDoc{}, fmt.Errorf("oidc discovery: %w", res.Err)
		}
		doc, ok := res.Val.(oidcDiscoveryDoc)
		if !ok {
			return oidcDiscoveryDoc{}, fmt.Errorf("%w: unexpected discovery cache type", ErrInvalidToken)
		}
		return doc, nil
	}
}

func (h *OIDCHandler) validateDiscoveryDoc(doc oidcDiscoveryDoc) error {
	if doc.Issuer == "" || doc.AuthorizationEndpoint == "" || doc.TokenEndpoint == "" || doc.JWKSURI == "" {
		return fmt.Errorf("%w: incomplete oidc discovery document", ErrInvalidToken)
	}
	// OIDC Discovery 1.0 §4.3: discovered issuer must match the configured issuer URL.
	if strings.TrimRight(doc.Issuer, "/") != strings.TrimRight(h.opts.IssuerURL, "/") {
		return fmt.Errorf("%w: discovery issuer %q does not match configured issuer", ErrInvalidToken, doc.Issuer)
	}
	for _, ep := range []string{doc.AuthorizationEndpoint, doc.TokenEndpoint, doc.JWKSURI} {
		if err := validateEndpointURL(ep, h.opts.SecureCookie); err != nil {
			return err
		}
	}
	return nil
}

func validateEndpointURL(rawURL string, requireHTTPS bool) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return fmt.Errorf("%w: malformed oidc endpoint URL", ErrInvalidToken)
	}
	if requireHTTPS {
		if !strings.EqualFold(u.Scheme, "https") {
			return fmt.Errorf("%w: oidc endpoint must use https", ErrInvalidToken)
		}
		return nil
	}
	if !strings.EqualFold(u.Scheme, "https") && !strings.EqualFold(u.Scheme, "http") {
		return fmt.Errorf("%w: unsupported oidc endpoint scheme %q", ErrInvalidToken, u.Scheme)
	}
	return nil
}

func (h *OIDCHandler) getSigningKey(ctx context.Context, jwksURI, kid string) (*rsa.PublicKey, error) {
	if pub, blocked := h.lookupCachedSigningKey(kid); pub != nil {
		return pub, nil
	} else if blocked {
		return nil, fmt.Errorf("%w: unknown signing key %q", ErrInvalidToken, kid)
	}

	resCh := h.sf.DoChan("jwks:"+jwksURI, func() (any, error) {
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), oidcHTTPTimeout)
		defer cancel()

		var jwks oidcJWKS
		if fetchErr := h.fetchJSON(fetchCtx, jwksURI, &jwks); fetchErr != nil {
			return nil, fetchErr
		}
		parsed := parseJWKSKeys(jwks)
		fetchedAt := h.now().UTC()
		h.jwksMu.Lock()
		h.jwksKeys = parsed
		h.jwksFetchedAt = fetchedAt
		h.jwksExpires = fetchedAt.Add(oidcMetadataCacheTTL)
		h.jwksMu.Unlock()
		return parsed, nil
	})
	select {
	case <-ctx.Done():
		return nil, fmt.Errorf("fetch jwks: %w", ctx.Err())
	case res := <-resCh:
		if res.Err != nil {
			return nil, fmt.Errorf("fetch jwks: %w", res.Err)
		}
		keys, ok := res.Val.(map[string]*rsa.PublicKey)
		if !ok {
			return nil, fmt.Errorf("%w: unexpected jwks cache type", ErrInvalidToken)
		}
		pub, ok := keys[kid]
		if !ok {
			return nil, fmt.Errorf("%w: unknown signing key %q", ErrInvalidToken, kid)
		}
		return pub, nil
	}
}

func (h *OIDCHandler) lookupCachedSigningKey(kid string) (*rsa.PublicKey, bool) {
	now := h.now().UTC()
	h.jwksMu.Lock()
	defer h.jwksMu.Unlock()
	if !now.Before(h.jwksExpires) {
		return nil, false
	}
	if k, ok := h.jwksKeys[kid]; ok {
		return k, false
	}
	// Prevent unknown-kid DoS/rate-limit stampede against the Entra JWKS endpoint.
	return nil, !h.jwksFetchedAt.IsZero() && now.Sub(h.jwksFetchedAt) < oidcJWKSMinRefresh
}

func parseJWKSKeys(jwks oidcJWKS) map[string]*rsa.PublicKey {
	parsed := make(map[string]*rsa.PublicKey, len(jwks.Keys))
	for _, k := range jwks.Keys {
		if k.Kty != "RSA" || k.Kid == "" {
			continue
		}
		// RFC 7517 §4.2-4.4: reject encryption-only keys and non-RS256 key algorithms.
		if k.Use != "" && k.Use != "sig" {
			continue
		}
		if k.Alg != "" && k.Alg != "RS256" {
			continue
		}
		if pub, err := parseRSAPublicKey(k.N, k.E); err == nil {
			parsed[k.Kid] = pub
		}
	}
	return parsed
}

func (h *OIDCHandler) exchangeCode(ctx context.Context, tokenEndpoint, code, verifier string) (string, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("client_id", h.opts.ClientID)
	form.Set("redirect_uri", h.opts.RedirectURL)
	form.Set("code", code)
	form.Set("code_verifier", verifier)
	if h.opts.ClientSecret != "" {
		form.Set("client_secret", h.opts.ClientSecret)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("build token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := h.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("token exchange: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%w: token endpoint returned status %d", ErrInvalidToken, resp.StatusCode)
	}
	body, err := readBoundedBody(resp.Body, oidcMaxBodyBytes)
	if err != nil {
		return "", fmt.Errorf("read token response: %w", err)
	}
	var tr oidcTokenResponse
	if err := json.Unmarshal(body, &tr); err != nil {
		return "", fmt.Errorf("%w: decode token response: %w", ErrInvalidToken, err)
	}
	if tr.IDToken == "" {
		return "", fmt.Errorf("%w: missing id_token", ErrInvalidToken)
	}
	return tr.IDToken, nil
}

func (h *OIDCHandler) verifyIDToken(
	ctx context.Context,
	doc oidcDiscoveryDoc,
	rawJWT string,
	expectedNonce string,
) (oidcIDTokenClaims, error) {
	parts := strings.Split(rawJWT, ".")
	if len(parts) != oidcJWTPartCount {
		return oidcIDTokenClaims{}, fmt.Errorf("%w: malformed jwt", ErrInvalidToken)
	}
	hdrBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return oidcIDTokenClaims{}, fmt.Errorf("%w: decode jwt header", ErrInvalidToken)
	}
	var hdr oidcJWTHeader
	if unmarshalErr := json.Unmarshal(hdrBytes, &hdr); unmarshalErr != nil {
		return oidcIDTokenClaims{}, fmt.Errorf("%w: unmarshal jwt header", ErrInvalidToken)
	}
	if hdr.Alg != "RS256" || hdr.Kid == "" {
		return oidcIDTokenClaims{}, fmt.Errorf("%w: unsupported jwt alg %q", ErrInvalidToken, hdr.Alg)
	}

	pub, err := h.getSigningKey(ctx, doc.JWKSURI, hdr.Kid)
	if err != nil {
		return oidcIDTokenClaims{}, err
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return oidcIDTokenClaims{}, fmt.Errorf("%w: decode jwt signature", ErrInvalidToken)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if verifyErr := rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest[:], sig); verifyErr != nil {
		return oidcIDTokenClaims{}, fmt.Errorf("%w: invalid jwt signature", ErrInvalidToken)
	}

	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return oidcIDTokenClaims{}, fmt.Errorf("%w: decode jwt payload", ErrInvalidToken)
	}
	var claims oidcIDTokenClaims
	if unmarshalErr := json.Unmarshal(payloadBytes, &claims); unmarshalErr != nil {
		return oidcIDTokenClaims{}, fmt.Errorf("%w: unmarshal jwt claims", ErrInvalidToken)
	}

	now := h.now().UTC()
	if claims.Issuer != doc.Issuer {
		return oidcIDTokenClaims{}, fmt.Errorf("%w: issuer mismatch", ErrInvalidToken)
	}
	if strings.TrimSpace(claims.Subject) == "" {
		return oidcIDTokenClaims{}, fmt.Errorf("%w: missing subject claim", ErrInvalidToken)
	}
	if claims.ExpiresAt <= 0 {
		return oidcIDTokenClaims{}, fmt.Errorf("%w: missing exp claim", ErrInvalidToken)
	}
	if !audienceContains(claims.Audience, h.opts.ClientID) {
		return oidcIDTokenClaims{}, fmt.Errorf("%w: audience mismatch", ErrInvalidToken)
	}
	if subtle.ConstantTimeCompare([]byte(claims.Nonce), []byte(expectedNonce)) != 1 {
		return oidcIDTokenClaims{}, fmt.Errorf("%w: nonce mismatch", ErrInvalidToken)
	}
	if now.After(time.Unix(claims.ExpiresAt, 0).Add(oidcClockSkew)) {
		return oidcIDTokenClaims{}, fmt.Errorf("%w: token expired", ErrInvalidToken)
	}
	if claims.NotBefore != 0 && now.Before(time.Unix(claims.NotBefore, 0).Add(-oidcClockSkew)) {
		return oidcIDTokenClaims{}, fmt.Errorf("%w: token not yet valid", ErrInvalidToken)
	}
	return claims, nil
}

func (h *OIDCHandler) fetchJSON(ctx context.Context, rawURL string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	resp, err := h.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("http get %q: %w", rawURL, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("http get %q: status %d", rawURL, resp.StatusCode)
	}
	body, err := readBoundedBody(resp.Body, oidcMaxBodyBytes)
	if err != nil {
		return fmt.Errorf("read response %q: %w", rawURL, err)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("decode json %q: %w", rawURL, err)
	}
	return nil
}

func readBoundedBody(r io.Reader, limit int64) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read response body: %w", err)
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("%w: response body exceeds %d byte limit", ErrInvalidToken, limit)
	}
	return body, nil
}

func parseRSAPublicKey(nB64, eB64 string) (*rsa.PublicKey, error) {
	nBytes, err := base64.RawURLEncoding.DecodeString(nB64)
	if err != nil {
		return nil, fmt.Errorf("decode rsa modulus: %w", err)
	}
	eBytes, err := base64.RawURLEncoding.DecodeString(eB64)
	if err != nil || len(eBytes) == 0 || len(eBytes) > maxRSAExponentBytes {
		return nil, fmt.Errorf("%w: invalid rsa exponent", ErrInvalidToken)
	}
	n := new(big.Int).SetBytes(nBytes)
	if n.BitLen() < minRSAModulusBits {
		return nil, fmt.Errorf("%w: rsa modulus too small (%d bits)", ErrInvalidToken, n.BitLen())
	}
	var e uint64
	for _, b := range eBytes {
		e = (e << bitsPerByte) | uint64(b)
	}
	if e < minRSAPublicExponent || e > math.MaxInt32 || e&1 == 0 {
		return nil, fmt.Errorf("%w: invalid rsa public exponent", ErrInvalidToken)
	}
	return &rsa.PublicKey{N: n, E: int(e)}, nil
}

func audienceContains(raw json.RawMessage, clientID string) bool {
	var single string
	if err := json.Unmarshal(raw, &single); err == nil {
		return single == clientID
	}
	var multi []string
	if err := json.Unmarshal(raw, &multi); err == nil {
		return slices.Contains(multi, clientID)
	}
	return false
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
