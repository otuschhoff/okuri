package carrierbridge

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/otuschhoff/okuri/config"
)

const (
	rateHTTPTimeout     = 7 * time.Second
	rateMaxBody         = 1 << 20 // 1 MiB
	rateCacheTTL        = 5 * time.Minute
	rateCacheMaxEntries = 256
	defaultMinDimCM     = 1.0
	defaultMinWeightKg  = 0.1
	mmPerCM             = 10.0
	shipCutoffUTCHour   = 14
	isoDatePrefixLen    = 10
	dhlDefaultBaseURL   = "https://express.api.dhl.com/mydhlapi"
	fedexDefaultBaseURL = "https://apis.fedex.com"
)

// RateAddress holds minimal origin/destination location fields required by carrier rating APIs.
type RateAddress struct {
	CountryCode string
	PostalCode  string
	CityName    string
}

// LiveRateRequest carries the normalized shipment parameters needed to request live
// contracted carrier rates across configured REST providers (DHL Express, FedEx, UPS).
type LiveRateRequest struct {
	CompanyCode     string
	Origin          RateAddress
	Destination     RateAddress
	Parcels         []ParcelDimensions
	CustomsRequired bool
	ShipDate        time.Time
}

type cachedLiveRates struct {
	quotes    []RateQuote
	notes     []string
	expiresAt time.Time
}

// RateClient queries configured native carrier REST Rating APIs concurrently with
// a bounded 5-minute TTL cache so interactive UI navigation stays instant.
type RateClient struct {
	httpClient *http.Client
	providers  map[string]config.CarrierProviderConfig
	now        func() time.Time

	mu    sync.Mutex
	cache map[string]cachedLiveRates
}

// NewRateClient constructs a TLS 1.2+ [RateClient] from configured carrier providers.
// Returns nil when no providers are configured.
func NewRateClient(providers map[string]config.CarrierProviderConfig) *RateClient {
	if len(providers) == 0 {
		return nil
	}
	norm := make(map[string]config.CarrierProviderConfig, len(providers))
	for k, v := range providers {
		norm[strings.ToLower(strings.TrimSpace(k))] = v
	}
	return &RateClient{
		httpClient: &http.Client{
			Timeout: rateHTTPTimeout,
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
			},
		},
		providers: norm,
		now:       time.Now,
		cache:     make(map[string]cachedLiveRates),
	}
}

// ResolveAccountNumber returns the shipper account number for companyCode from cfg,
// checking company_accounts[companyCode] (supporting "env:VAR_NAME"), then
// account_number, then account_number_env.
func ResolveAccountNumber(cfg config.CarrierProviderConfig, companyCode string) string {
	comp := strings.TrimSpace(companyCode)
	if comp != "" && len(cfg.CompanyAccounts) > 0 {
		if raw, ok := cfg.CompanyAccounts[comp]; ok {
			if resolved := resolveEnvPrefixed(raw); resolved != "" {
				return resolved
			}
		}
	}
	return resolveSecret(cfg.AccountNumber, cfg.AccountNumberEnv)
}

func resolveEnvPrefixed(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(trimmed), "env:") {
		return strings.TrimSpace(os.Getenv(strings.TrimSpace(trimmed[4:])))
	}
	return trimmed
}

func nextBusinessDay(now time.Time) time.Time {
	t := now.UTC()
	// Always plan for at least the next business morning so afternoon cutoffs never reject quotes.
	t = time.Date(t.Year(), t.Month(), t.Day(), isoDatePrefixLen, 0, 0, 0, time.UTC)
	if now.UTC().Hour() >= shipCutoffUTCHour {
		t = t.AddDate(0, 0, 1)
	}
	for t.Weekday() == time.Saturday || t.Weekday() == time.Sunday {
		t = t.AddDate(0, 0, 1)
	}
	return t
}

func buildRateCacheKey(req LiveRateRequest) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s|%s:%s:%s|%s:%s:%s|%t",
		strings.TrimSpace(req.CompanyCode),
		strings.ToUpper(strings.TrimSpace(req.Origin.CountryCode)),
		strings.TrimSpace(req.Origin.PostalCode),
		strings.ToLower(strings.TrimSpace(req.Origin.CityName)),
		strings.ToUpper(strings.TrimSpace(req.Destination.CountryCode)),
		strings.TrimSpace(req.Destination.PostalCode),
		strings.ToLower(strings.TrimSpace(req.Destination.CityName)),
		req.CustomsRequired,
	)
	for _, p := range req.Parcels {
		fmt.Fprintf(&b, "|%.2f:%.0fx%.0fx%.0f", p.GrossWeightKg, p.LengthMM, p.WidthMM, p.HeightMM)
	}
	return b.String()
}

func (c *RateClient) getCachedRates(key string, now time.Time) ([]RateQuote, []string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	hit, ok := c.cache[key]
	if !ok || !now.Before(hit.expiresAt) {
		return nil, nil, false
	}
	return append([]RateQuote(nil), hit.quotes...), append([]string(nil), hit.notes...), true
}

func (c *RateClient) putCachedRates(key string, now time.Time, quotes []RateQuote, notes []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.cache) >= rateCacheMaxEntries {
		for k, v := range c.cache {
			if !now.Before(v.expiresAt) {
				delete(c.cache, k)
			}
		}
		if len(c.cache) >= rateCacheMaxEntries {
			clear(c.cache)
		}
	}
	c.cache[key] = cachedLiveRates{
		quotes:    append([]RateQuote(nil), quotes...),
		notes:     append([]string(nil), notes...),
		expiresAt: now.Add(rateCacheTTL),
	}
}

// FetchLiveRates queries all configured & credentialed carriers concurrently and
// returns live contracted quotes plus non-fatal diagnostic notes (e.g. if one
// carrier's OAuth app lacks Rating API scope).
func (c *RateClient) FetchLiveRates(ctx context.Context, req LiveRateRequest) ([]RateQuote, []string) {
	if c == nil || len(c.providers) == 0 || len(req.Parcels) == 0 {
		return nil, nil
	}
	if strings.TrimSpace(req.Origin.CountryCode) == "" || strings.TrimSpace(req.Destination.CountryCode) == "" {
		return nil, nil
	}
	if req.ShipDate.IsZero() {
		req.ShipDate = nextBusinessDay(c.now())
	}

	key := buildRateCacheKey(req)
	now := c.now()
	if cachedQ, cachedN, ok := c.getCachedRates(key, now); ok {
		return cachedQ, cachedN
	}

	allQuotes, allNotes := c.fanOutLiveRates(ctx, req)
	c.putCachedRates(key, now, allQuotes, allNotes)
	return allQuotes, allNotes
}

func (c *RateClient) fanOutLiveRates(ctx context.Context, req LiveRateRequest) ([]RateQuote, []string) {
	type carrierRes struct {
		quotes []RateQuote
		note   string
	}
	names := make([]string, 0, len(c.providers))
	for k := range c.providers {
		names = append(names, k)
	}
	sort.Strings(names)

	results := make([]carrierRes, len(names))
	var wg sync.WaitGroup
	for idx, name := range names {
		cfg := c.providers[name]
		wg.Add(1)
		go func(i int, carrierName string, providerCfg config.CarrierProviderConfig) {
			defer wg.Done()
			qCtx, cancel := context.WithTimeout(ctx, rateHTTPTimeout)
			defer cancel()
			switch carrierName {
			case "dhl":
				qs, note := c.fetchDHLRates(qCtx, providerCfg, req)
				results[i] = carrierRes{quotes: qs, note: note}
			case "fedex", "fdx", "fed":
				qs, note := c.fetchFedExRates(qCtx, providerCfg, req)
				results[i] = carrierRes{quotes: qs, note: note}
			}
		}(idx, name, cfg)
	}
	wg.Wait()

	var allQuotes []RateQuote
	var allNotes []string
	for _, r := range results {
		allQuotes = append(allQuotes, r.quotes...)
		if r.note != "" {
			allNotes = append(allNotes, r.note)
		}
	}
	return allQuotes, allNotes
}

func readPossiblyGzippedBody(resp *http.Response) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(resp.Body, rateMaxBody))
	if err != nil {
		return nil, fmt.Errorf("read carrier response: %w", err)
	}
	if strings.EqualFold(resp.Header.Get("Content-Encoding"), "gzip") || (len(raw) >= 2 && raw[0] == 0x1f && raw[1] == 0x8b) {
		gz, gzErr := gzip.NewReader(bytes.NewReader(raw))
		if gzErr != nil {
			return raw, nil
		}
		defer func() { _ = gz.Close() }()
		dec, dErr := io.ReadAll(io.LimitReader(gz, rateMaxBody))
		if dErr != nil {
			return nil, fmt.Errorf("decompress carrier response: %w", dErr)
		}
		return dec, nil
	}
	return raw, nil
}

type dhlRatePostReq struct {
	CustomerDetails struct {
		ShipperDetails  dhlRatePlace `json:"shipperDetails"`
		ReceiverDetails dhlRatePlace `json:"receiverDetails"`
	} `json:"customerDetails"`
	Accounts                   []dhlRateAccount `json:"accounts"`
	PlannedShippingDateAndTime string           `json:"plannedShippingDateAndTime"`
	UnitOfMeasurement          string           `json:"unitOfMeasurement"`
	IsCustomsDeclarable        bool             `json:"isCustomsDeclarable"`
	Packages                   []dhlRatePackage `json:"packages"`
}

type dhlRatePlace struct {
	PostalCode  string `json:"postalCode"`
	CityName    string `json:"cityName"`
	CountryCode string `json:"countryCode"`
}

type dhlRateAccount struct {
	TypeCode string `json:"typeCode"`
	Number   string `json:"number"`
}

type dhlRatePackage struct {
	Weight     float64 `json:"weight"`
	Dimensions struct {
		Length float64 `json:"length"`
		Width  float64 `json:"width"`
		Height float64 `json:"height"`
	} `json:"dimensions"`
}

type dhlTotalPrice struct {
	CurrencyType  string  `json:"currencyType"`
	PriceCurrency string  `json:"priceCurrency"`
	Price         float64 `json:"price"`
}

type dhlRateResp struct {
	Products []struct {
		ProductName          string          `json:"productName"`
		ProductCode          string          `json:"productCode"`
		TotalPrice           []dhlTotalPrice `json:"totalPrice"`
		DeliveryCapabilities struct {
			EstimatedDeliveryDateAndTime string `json:"estimatedDeliveryDateAndTime"`
			TotalTransitDays             int    `json:"totalTransitDays"`
		} `json:"deliveryCapabilities"`
	} `json:"products"`
}

func (c *RateClient) fetchDHLRates(ctx context.Context, cfg config.CarrierProviderConfig, req LiveRateRequest) ([]RateQuote, string) {
	clientID := resolveSecret(cfg.ClientID, cfg.ClientIDEnv)
	clientSecret := resolveSecret(cfg.ClientSecret, cfg.ClientSecretEnv)
	if clientID == "" || clientSecret == "" {
		return nil, ""
	}
	account := ResolveAccountNumber(cfg, req.CompanyCode)
	if account == "" {
		return nil, "DHL Express live pricing skipped: no shipper account number configured for this sender."
	}

	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = dhlDefaultBaseURL
	}

	var payload dhlRatePostReq
	payload.CustomerDetails.ShipperDetails = dhlRatePlace{
		PostalCode:  strings.TrimSpace(req.Origin.PostalCode),
		CityName:    strings.TrimSpace(req.Origin.CityName),
		CountryCode: strings.ToUpper(strings.TrimSpace(req.Origin.CountryCode)),
	}
	payload.CustomerDetails.ReceiverDetails = dhlRatePlace{
		PostalCode:  strings.TrimSpace(req.Destination.PostalCode),
		CityName:    strings.TrimSpace(req.Destination.CityName),
		CountryCode: strings.ToUpper(strings.TrimSpace(req.Destination.CountryCode)),
	}
	payload.Accounts = []dhlRateAccount{{TypeCode: "shipper", Number: account}}
	payload.PlannedShippingDateAndTime = req.ShipDate.UTC().Format("2006-01-02T10:00:00") + "GMT+00:00"
	payload.UnitOfMeasurement = "metric"
	payload.IsCustomsDeclarable = req.CustomsRequired
	payload.Packages = make([]dhlRatePackage, 0, len(req.Parcels))
	for _, p := range req.Parcels {
		var dp dhlRatePackage
		dp.Weight = math.Max(roundKg(p.GrossWeightKg), defaultMinWeightKg)
		dp.Dimensions.Length = math.Max(math.Round(p.LengthMM/mmPerCM), defaultMinDimCM)
		dp.Dimensions.Width = math.Max(math.Round(p.WidthMM/mmPerCM), defaultMinDimCM)
		dp.Dimensions.Height = math.Max(math.Round(p.HeightMM/mmPerCM), defaultMinDimCM)
		payload.Packages = append(payload.Packages, dp)
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, ""
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/rates", bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, ""
	}
	httpReq.Header.Set(hdrAuthorization, "Basic "+base64.StdEncoding.EncodeToString([]byte(clientID+":"+clientSecret)))
	httpReq.Header.Set(hdrContentType, "application/json")
	httpReq.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, "DHL Express live rate lookup timed out or failed."
	}
	defer func() { _ = resp.Body.Close() }()

	raw, readErr := readPossiblyGzippedBody(resp)
	if readErr != nil {
		return nil, ""
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return nil, "DHL Express API credentials are not authorized for live rating."
		}
		return nil, fmt.Sprintf("DHL Express live rates unavailable for this address (HTTP %d).", resp.StatusCode)
	}

	var parsed dhlRateResp
	if uErr := json.Unmarshal(raw, &parsed); uErr != nil {
		return nil, ""
	}

	quotes := make([]RateQuote, 0, len(parsed.Products))
	for _, prod := range parsed.Products {
		priceVal, currency, ok := pickDHLBillingPrice(prod.TotalPrice)
		if !ok {
			continue
		}
		eta := formatTransitSummary(prod.DeliveryCapabilities.EstimatedDeliveryDateAndTime, prod.DeliveryCapabilities.TotalTransitDays)
		quotes = append(quotes, RateQuote{
			Carrier:       carrierNameDHL,
			ServiceCode:   strings.TrimSpace(prod.ProductCode),
			ServiceName:   strings.TrimSpace(prod.ProductName),
			Source:        QuoteSourceLiveAPI,
			EstimatedCost: &priceVal,
			Currency:      currency,
			EstimatedDays: eta,
			Reason:        "Live contracted rate via DHL Express API",
		})
	}
	return quotes, ""
}

func pickDHLBillingPrice(prices []dhlTotalPrice) (float64, string, bool) {
	for _, tp := range prices {
		if strings.EqualFold(tp.CurrencyType, "BILLC") && tp.Price > 0 {
			return tp.Price, strings.ToUpper(strings.TrimSpace(tp.PriceCurrency)), true
		}
	}
	for _, tp := range prices {
		if tp.Price > 0 {
			return tp.Price, strings.ToUpper(strings.TrimSpace(tp.PriceCurrency)), true
		}
	}
	return 0, "", false
}

func formatTransitSummary(isoETA string, days int) string {
	s := strings.TrimSpace(isoETA)
	if len(s) >= isoDatePrefixLen {
		datePart := s[:isoDatePrefixLen]
		if days > 0 {
			return fmt.Sprintf("Est. %s (%dd)", datePart, days)
		}
		return "Est. " + datePart
	}
	if days > 0 {
		return fmt.Sprintf("%d business day(s)", days)
	}
	return ""
}

type fedexRateResp struct {
	Output struct {
		RateReplyDetails []struct {
			ServiceType       string `json:"serviceType"`
			ServiceName       string `json:"serviceName"`
			OperationalDetail struct {
				DeliveryDate string `json:"deliveryDate"`
				TransitTime  string `json:"transitTime"`
			} `json:"operationalDetail"`
			RatedShipmentDetails []struct {
				RateType       string  `json:"rateType"`
				TotalNetCharge float64 `json:"totalNetCharge"`
				Currency       string  `json:"currency"`
			} `json:"ratedShipmentDetails"`
		} `json:"rateReplyDetails"`
	} `json:"output"`
}

func (c *RateClient) fetchFedExToken(ctx context.Context, tokenURL, clientID, clientSecret string) (string, string) {
	form := url.Values{}
	form.Set("grant_type", "client_credentials")
	form.Set("client_id", clientID)
	form.Set("client_secret", clientSecret)

	tokReq, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", ""
	}
	tokReq.Header.Set(hdrContentType, "application/x-www-form-urlencoded")
	tokResp, err := c.httpClient.Do(tokReq)
	if err != nil {
		return "", "FedEx OAuth token request failed."
	}
	defer func() { _ = tokResp.Body.Close() }()
	tokBody, _ := readPossiblyGzippedBody(tokResp)
	if tokResp.StatusCode < http.StatusOK || tokResp.StatusCode >= http.StatusMultipleChoices {
		return "", fmt.Sprintf("FedEx OAuth authentication failed (HTTP %d).", tokResp.StatusCode)
	}
	var tokParsed struct {
		AccessToken string `json:"access_token"`
	}
	if json.Unmarshal(tokBody, &tokParsed) != nil || tokParsed.AccessToken == "" {
		return "", ""
	}
	return tokParsed.AccessToken, ""
}

func buildFedExRatePayload(account string, req LiveRateRequest) map[string]any {
	pkgItems := make([]map[string]any, 0, len(req.Parcels))
	for _, p := range req.Parcels {
		item := map[string]any{
			"weight": map[string]any{
				"units": "KG",
				"value": math.Max(roundKg(p.GrossWeightKg), defaultMinWeightKg),
			},
		}
		if p.LengthMM > 0 && p.WidthMM > 0 && p.HeightMM > 0 {
			item["dimensions"] = map[string]any{
				"length": math.Max(math.Round(p.LengthMM/mmPerCM), defaultMinDimCM),
				"width":  math.Max(math.Round(p.WidthMM/mmPerCM), defaultMinDimCM),
				"height": math.Max(math.Round(p.HeightMM/mmPerCM), defaultMinDimCM),
				"units":  "CM",
			}
		}
		pkgItems = append(pkgItems, item)
	}
	return map[string]any{
		"accountNumber":                map[string]string{"value": account},
		"rateRequestControlParameters": map[string]any{"returnTransitTimes": true},
		"requestedShipment": map[string]any{
			"shipper": map[string]any{
				"address": map[string]string{
					"postalCode":  strings.TrimSpace(req.Origin.PostalCode),
					"countryCode": strings.ToUpper(strings.TrimSpace(req.Origin.CountryCode)),
				},
			},
			"recipient": map[string]any{
				"address": map[string]string{
					"postalCode":  strings.TrimSpace(req.Destination.PostalCode),
					"countryCode": strings.ToUpper(strings.TrimSpace(req.Destination.CountryCode)),
				},
			},
			"pickupType":                "DROPOFF_AT_FEDEX_LOCATION",
			"rateRequestType":           []string{"ACCOUNT", "LIST"},
			"requestedPackageLineItems": pkgItems,
		},
	}
}

func parseFedExRateQuotes(raw []byte) []RateQuote {
	var parsed fedexRateResp
	if json.Unmarshal(raw, &parsed) != nil {
		return nil
	}
	quotes := make([]RateQuote, 0, len(parsed.Output.RateReplyDetails))
	for _, d := range parsed.Output.RateReplyDetails {
		var cost float64
		var currency string
		for _, sd := range d.RatedShipmentDetails {
			if strings.EqualFold(sd.RateType, "ACCOUNT") && sd.TotalNetCharge > 0 {
				cost = sd.TotalNetCharge
				currency = sd.Currency
				break
			}
			if cost == 0 && sd.TotalNetCharge > 0 {
				cost = sd.TotalNetCharge
				currency = sd.Currency
			}
		}
		if cost <= 0 {
			continue
		}
		costCopy := cost
		quotes = append(quotes, RateQuote{
			Carrier:       carrierNameFedEx,
			ServiceCode:   strings.TrimSpace(d.ServiceType),
			ServiceName:   strings.TrimSpace(d.ServiceName),
			Source:        QuoteSourceLiveAPI,
			EstimatedCost: &costCopy,
			Currency:      strings.ToUpper(strings.TrimSpace(currency)),
			EstimatedDays: formatTransitSummary(d.OperationalDetail.DeliveryDate, 0),
			Reason:        "Live contracted rate via FedEx Rates API",
		})
	}
	return quotes
}

func (c *RateClient) fetchFedExRates(ctx context.Context, cfg config.CarrierProviderConfig, req LiveRateRequest) ([]RateQuote, string) {
	clientID := resolveSecret(cfg.ClientID, cfg.ClientIDEnv)
	clientSecret := resolveSecret(cfg.ClientSecret, cfg.ClientSecretEnv)
	if clientID == "" || clientSecret == "" {
		return nil, ""
	}
	account := ResolveAccountNumber(cfg, req.CompanyCode)
	if account == "" {
		return nil, "FedEx live pricing skipped: no shipper account number configured for this sender."
	}

	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = fedexDefaultBaseURL
	}
	tokenURL := strings.TrimSpace(cfg.TokenURL)
	if tokenURL == "" {
		tokenURL = base + "/oauth/token"
	}
	token, tokNote := c.fetchFedExToken(ctx, tokenURL, clientID, clientSecret)
	if token == "" {
		return nil, tokNote
	}

	bodyBytes, err := json.Marshal(buildFedExRatePayload(account, req))
	if err != nil {
		return nil, ""
	}
	rateReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/rate/v1/rates/quotes", bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, ""
	}
	rateReq.Header.Set(hdrAuthorization, "Bearer "+token)
	rateReq.Header.Set(hdrContentType, "application/json")
	rateReq.Header.Set("Accept", "application/json")

	rateResp, err := c.httpClient.Do(rateReq)
	if err != nil {
		return nil, "FedEx live rate lookup timed out or failed."
	}
	defer func() { _ = rateResp.Body.Close() }()
	raw, readErr := readPossiblyGzippedBody(rateResp)
	if readErr != nil {
		return nil, ""
	}
	if rateResp.StatusCode == http.StatusUnauthorized || rateResp.StatusCode == http.StatusForbidden {
		return nil, "FedEx credentials are currently scoped for Tracking only — add the Rates & Transit Times API in FedEx Developer Portal to display live FedEx prices."
	}
	if rateResp.StatusCode < http.StatusOK || rateResp.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Sprintf("FedEx live rates unavailable for this address (HTTP %d).", rateResp.StatusCode)
	}
	return parseFedExRateQuotes(raw), ""
}
