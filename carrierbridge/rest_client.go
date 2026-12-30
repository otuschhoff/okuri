package carrierbridge

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

const (
	// ErrRateLimited indicates the carrier REST API returned HTTP 429 Too Many Requests.
	ErrRateLimited Error = "carrier api rate limited"
	// ErrCarrierAuth indicates OAuth2 token acquisition or bearer authentication failed.
	ErrCarrierAuth Error = "carrier api authentication failed"
	// ErrCarrierAPI indicates the carrier REST API returned a non-2xx error response.
	ErrCarrierAPI Error = "carrier api request failed"

	defaultRESTTimeout   = 30 * time.Second
	maxRESTResponseBytes = 8 << 20 // 8 MiB cap for base64 PDFs
	tokenRefreshMargin   = 60 * time.Second
	tokenLoadTimeout     = 10 * time.Second
	defaultTokenTTL      = 300 * time.Second

	jsonKeyAccountNumber = "accountNumber"
	jsonKeyStation       = "station"
)

// NativeProviderOptions configures a native Mode B carrier REST provider (DHL, FedEx, or UPS).
type NativeProviderOptions struct {
	BaseURL      string
	TokenURL     string
	ClientID     string
	ClientSecret string
	AccountNo    string
	HTTPClient   *http.Client
	Now          func() time.Time
}

type oauthTokenResp struct {
	AccessToken string `json:"access_token"`
	ExpiresIn   int64  `json:"expires_in"`
}

// restClient encapsulates singleflight-coalesced OAuth2 client-credentials caching
// and bounded JSON HTTP execution shared by DHL, FedEx, and UPS providers.
type restClient struct {
	baseURL      string
	tokenURL     string
	clientID     string
	clientSecret string
	httpClient   *http.Client
	now          func() time.Time

	sf        singleflight.Group
	tokMu     sync.Mutex
	token     string
	expiresAt time.Time
}

func newRESTClient(opts NativeProviderOptions) *restClient {
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{
			Timeout: defaultRESTTimeout,
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
			},
		}
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &restClient{
		baseURL:      strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/"),
		tokenURL:     strings.TrimSpace(opts.TokenURL),
		clientID:     strings.TrimSpace(opts.ClientID),
		clientSecret: opts.ClientSecret,
		httpClient:   client,
		now:          nowFn,
	}
}

func (c *restClient) accessToken(ctx context.Context) (string, error) {
	now := c.now().UTC()
	c.tokMu.Lock()
	if c.token != "" && now.Add(tokenRefreshMargin).Before(c.expiresAt) {
		tok := c.token
		c.tokMu.Unlock()
		return tok, nil
	}
	c.tokMu.Unlock()

	v, err, _ := c.sf.Do("oauth2", func() (any, error) {
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), tokenLoadTimeout)
		defer cancel()
		return c.fetchToken(fetchCtx)
	})
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrCarrierAuth, err)
	}
	tok, ok := v.(string)
	if !ok || tok == "" {
		return "", fmt.Errorf("%w: empty access token", ErrCarrierAuth)
	}
	return tok, nil
}

func (c *restClient) invalidateToken() {
	c.tokMu.Lock()
	c.token = ""
	c.expiresAt = time.Time{}
	c.tokMu.Unlock()
}

func (c *restClient) fetchToken(ctx context.Context) (string, error) {
	form := url.Values{}
	form.Set("grant_type", "client_credentials")
	form.Set("client_id", c.clientID)
	form.Set("client_secret", c.clientSecret)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("build token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("request token: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("token endpoint status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxRESTResponseBytes))
	if err != nil {
		return "", fmt.Errorf("read token response: %w", err)
	}
	var tr oauthTokenResp
	if err := json.Unmarshal(body, &tr); err != nil {
		return "", fmt.Errorf("decode token response: %w", err)
	}
	if strings.TrimSpace(tr.AccessToken) == "" {
		return "", errors.New("missing access_token in response")
	}
	ttl := defaultTokenTTL
	if tr.ExpiresIn > 0 {
		ttl = time.Duration(tr.ExpiresIn) * time.Second
	}
	c.tokMu.Lock()
	c.token = tr.AccessToken
	c.expiresAt = c.now().UTC().Add(ttl)
	c.tokMu.Unlock()
	return tr.AccessToken, nil
}

// doJSON executes an authenticated JSON request, retrying once on HTTP 401 after refreshing OAuth2 token.
func (c *restClient) doJSON(ctx context.Context, method, path string, reqPayload, respOut any) error {
	var bodyBytes []byte
	if reqPayload != nil {
		var err error
		bodyBytes, err = json.Marshal(reqPayload)
		if err != nil {
			return fmt.Errorf("marshal carrier request: %w", err)
		}
	}

	const maxAuthAttempts = 2
	for attempt := range maxAuthAttempts {
		retryAuth, err := c.doJSONOnce(ctx, method, path, bodyBytes, respOut, attempt == 0)
		if retryAuth {
			c.invalidateToken()
			continue
		}
		return err
	}
	return ErrCarrierAuth
}

func (c *restClient) doJSONOnce(
	ctx context.Context,
	method string,
	path string,
	bodyBytes []byte,
	respOut any,
	allowAuthRetry bool,
) (bool, error) {
	tok, err := c.accessToken(ctx)
	if err != nil {
		return false, err
	}
	var bodyReader io.Reader
	if len(bodyBytes) > 0 {
		bodyReader = bytes.NewReader(bodyBytes)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return false, fmt.Errorf("build carrier request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/json")
	if len(bodyBytes) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return false, fmt.Errorf("carrier http %s %s: %w", method, path, err)
	}
	respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, maxRESTResponseBytes))
	_ = resp.Body.Close()
	if readErr != nil {
		return false, fmt.Errorf("read carrier response: %w", readErr)
	}

	if resp.StatusCode == http.StatusUnauthorized && allowAuthRetry {
		return true, nil
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return false, fmt.Errorf("%w: retry-after=%q", ErrRateLimited, resp.Header.Get("Retry-After"))
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return false, fmt.Errorf("%w: %s %s returned status %d", ErrCarrierAPI, method, path, resp.StatusCode)
	}
	if respOut != nil && len(respBody) > 0 {
		if err := json.Unmarshal(respBody, respOut); err != nil {
			return false, fmt.Errorf("decode carrier response: %w", err)
		}
	}
	return false, nil
}

func buildLabelResponse(tracking, b64PDF, status string) (LabelResponse, error) {
	pdf, err := decodePDFBase64(b64PDF)
	if err != nil {
		return LabelResponse{}, err
	}
	return LabelResponse{
		TrackingNumber: tracking,
		LabelPDF:       pdf,
		RawResponse:    status,
	}, nil
}

func doDailyClosingREST(
	ctx context.Context,
	client *restClient,
	carrier string,
	path string,
	accountKey string,
	accountNo string,
	station string,
	pdfField string,
) (ClosingResponse, error) {
	payload := map[string]string{
		accountKey:     accountNo,
		jsonKeyStation: station,
	}
	var raw map[string]string
	if err := client.doJSON(ctx, http.MethodPost, path, payload, &raw); err != nil {
		return ClosingResponse{}, fmt.Errorf("%s daily closing: %w", strings.ToLower(carrier), err)
	}
	pdf, err := decodePDFBase64(raw[pdfField])
	if err != nil {
		return ClosingResponse{}, err
	}
	return ClosingResponse{
		Carrier:     carrier,
		Station:     station,
		ManifestPDF: pdf,
		RawResponse: raw["status"],
	}, nil
}

func decodePDFBase64(b64 string) ([]byte, error) {
	trimmed := strings.TrimSpace(b64)
	if trimmed == "" {
		return nil, nil
	}
	pdf, err := base64.StdEncoding.DecodeString(trimmed)
	if err != nil {
		return nil, fmt.Errorf("decode carrier label pdf base64: %w", err)
	}
	return pdf, nil
}

// Router dispatches [CarrierProvider] calls to registered native Mode B providers by carrier code.
type Router struct {
	providers map[string]CarrierProvider
}

// NewRouter constructs a [Router] from carrier-code-to-provider mappings (case-insensitive).
// Aliases "FDX" and "FED" automatically resolve to "FEDEX" if registered.
func NewRouter(providers map[string]CarrierProvider) *Router {
	norm := make(map[string]CarrierProvider, len(providers))
	for k, v := range providers {
		if v != nil {
			norm[normalizeCarrierCode(k)] = v
		}
	}
	return &Router{providers: norm}
}

func normalizeCarrierCode(code string) string {
	upper := strings.ToUpper(strings.TrimSpace(code))
	switch upper {
	case "FDX", "FED":
		return "FEDEX"
	default:
		return upper
	}
}

//nolint:ireturn // dispatches to registered CarrierProvider implementation.
func (r *Router) lookup(carrier string) (CarrierProvider, error) {
	p, ok := r.providers[normalizeCarrierCode(carrier)]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrInvalidCarrier, carrier)
	}
	return p, nil
}

// CreateLabel delegates to the registered provider for req.Carrier.
func (r *Router) CreateLabel(ctx context.Context, req LabelRequest) (LabelResponse, error) {
	p, err := r.lookup(req.Carrier)
	if err != nil {
		return LabelResponse{}, err
	}
	return p.CreateLabel(ctx, req) //nolint:wrapcheck // preserves CarrierProvider sentinel errors
}

// ReprintLabel delegates to the registered provider for req.Carrier.
func (r *Router) ReprintLabel(ctx context.Context, req LabelRequest) (LabelResponse, error) {
	p, err := r.lookup(req.Carrier)
	if err != nil {
		return LabelResponse{}, err
	}
	return p.ReprintLabel(ctx, req) //nolint:wrapcheck // preserves CarrierProvider sentinel errors
}

// CancelLabel delegates to the registered provider for req.Carrier.
func (r *Router) CancelLabel(ctx context.Context, req LabelRequest) (LabelResponse, error) {
	p, err := r.lookup(req.Carrier)
	if err != nil {
		return LabelResponse{}, err
	}
	return p.CancelLabel(ctx, req) //nolint:wrapcheck // preserves CarrierProvider sentinel errors
}

// GetStatus delegates to the registered provider for req.Carrier.
func (r *Router) GetStatus(ctx context.Context, req LabelRequest) (LabelResponse, error) {
	p, err := r.lookup(req.Carrier)
	if err != nil {
		return LabelResponse{}, err
	}
	return p.GetStatus(ctx, req) //nolint:wrapcheck // preserves CarrierProvider sentinel errors
}

// DailyClosing delegates to the registered provider for req.Carrier.
func (r *Router) DailyClosing(ctx context.Context, req ClosingRequest) (ClosingResponse, error) {
	p, err := r.lookup(req.Carrier)
	if err != nil {
		return ClosingResponse{}, err
	}
	return p.DailyClosing(ctx, req) //nolint:wrapcheck // preserves CarrierProvider sentinel errors
}
