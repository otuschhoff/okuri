package carrierbridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

const (
	oauthTokenDefaultTTL  = 5 * time.Minute
	oauthTokenMinTTL      = 30 * time.Second
	oauthTokenMaxTTL      = 2 * time.Hour
	oauthTokenExpirySkew  = 60 * time.Second
	oauthCacheMaxEntries  = 32
	oauthFetchHTTPTimeout = 8 * time.Second
)

type cachedOAuthToken struct {
	token     string
	expiresAt time.Time
}

// oauthTokenCache provides thread-safe, singleflight-coalesced OAuth2
// client_credentials token caching shared across Rating and Tracking requests.
//
// Special cases documented:
//   - Server expires_in values are shortened by oauthTokenExpirySkew (60s) and
//     clamped to [30s, 2h] so near-expiry tokens are never sent across the wire.
//   - Outbound token exchanges detach caller cancellation via [context.WithoutCancel]
//     bounded by oauthFetchHTTPTimeout so one cancelled UI tab cannot fail an
//     in-flight token fetch shared with concurrent callers.
//   - Callers receiving HTTP 401 on an API call should invoke Invalidate() and
//     retry once to recover from server-side token revocation.
type oauthTokenCache struct {
	httpClient *http.Client
	now        func() time.Time

	mu    sync.RWMutex
	items map[string]cachedOAuthToken
	sf    singleflight.Group
}

func newOAuthTokenCache(httpClient *http.Client, now func() time.Time) *oauthTokenCache {
	if now == nil {
		now = time.Now
	}
	return &oauthTokenCache{
		httpClient: httpClient,
		now:        now,
		items:      make(map[string]cachedOAuthToken),
	}
}

func oauthCacheKey(tokenURL, clientID string) string {
	return strings.TrimSpace(tokenURL) + "|" + strings.TrimSpace(clientID)
}

func (c *oauthTokenCache) Get(ctx context.Context, tokenURL, clientID, clientSecret string) (string, int, error) {
	key := oauthCacheKey(tokenURL, clientID)
	now := c.now()

	c.mu.RLock()
	if hit, ok := c.items[key]; ok && now.Before(hit.expiresAt) {
		c.mu.RUnlock()
		return hit.token, http.StatusOK, nil
	}
	c.mu.RUnlock()

	type sfOut struct {
		token  string
		status int
	}
	ch := c.sf.DoChan(key, func() (any, error) {
		// Double-check cache after winning singleflight slot.
		curNow := c.now()
		c.mu.RLock()
		if hit, ok := c.items[key]; ok && curNow.Before(hit.expiresAt) {
			c.mu.RUnlock()
			return sfOut{token: hit.token, status: http.StatusOK}, nil
		}
		c.mu.RUnlock()

		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), oauthFetchHTTPTimeout)
		defer cancel()
		tok, ttl, status, err := c.exchange(fetchCtx, tokenURL, clientID, clientSecret)
		if err != nil {
			return sfOut{status: status}, err
		}
		c.store(key, tok, c.now().Add(ttl))
		return sfOut{token: tok, status: status}, nil
	})

	select {
	case <-ctx.Done():
		return "", 0, fmt.Errorf("oauth token wait canceled: %w", ctx.Err())
	case res := <-ch:
		out, _ := res.Val.(sfOut)
		if res.Err != nil {
			return "", out.status, res.Err
		}
		return out.token, out.status, nil
	}
}

func (c *oauthTokenCache) Invalidate(tokenURL, clientID string) {
	key := oauthCacheKey(tokenURL, clientID)
	c.mu.Lock()
	delete(c.items, key)
	c.mu.Unlock()
}

func (c *oauthTokenCache) store(key, token string, expiresAt time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.items) >= oauthCacheMaxEntries {
		now := c.now()
		for k, v := range c.items {
			if !now.Before(v.expiresAt) {
				delete(c.items, k)
			}
		}
		if len(c.items) >= oauthCacheMaxEntries {
			clear(c.items)
		}
	}
	c.items[key] = cachedOAuthToken{token: token, expiresAt: expiresAt}
}

func computeOAuthTokenTTL(expiresInSec int) time.Duration {
	if expiresInSec <= 0 {
		return oauthTokenDefaultTTL
	}
	ttl := time.Duration(expiresInSec)*time.Second - oauthTokenExpirySkew
	if ttl < oauthTokenMinTTL {
		return oauthTokenMinTTL
	}
	if ttl > oauthTokenMaxTTL {
		return oauthTokenMaxTTL
	}
	return ttl
}

func (c *oauthTokenCache) exchange(ctx context.Context, tokenURL, clientID, clientSecret string) (string, time.Duration, int, error) {
	form := url.Values{
		"grant_type":    {"client_credentials"},
		"client_id":     {clientID},
		"client_secret": {clientSecret},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", 0, 0, fmt.Errorf("build oauth request: %w", err)
	}
	req.Header.Set(hdrContentType, "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", 0, 0, fmt.Errorf("execute oauth request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, readErr := readPossiblyGzippedBody(resp)
	if readErr != nil {
		return "", 0, resp.StatusCode, readErr
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return "", 0, resp.StatusCode, fmt.Errorf("oauth endpoint returned HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if uErr := json.Unmarshal(body, &parsed); uErr != nil {
		return "", 0, resp.StatusCode, fmt.Errorf("decode oauth response: %w", uErr)
	}
	if strings.TrimSpace(parsed.AccessToken) == "" {
		return "", 0, resp.StatusCode, errors.New("empty access_token from carrier oauth endpoint")
	}
	return parsed.AccessToken, computeOAuthTokenTTL(parsed.ExpiresIn), resp.StatusCode, nil
}
