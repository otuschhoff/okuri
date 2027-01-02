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
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/otuschhoff/okuri/config"
)

const (
	rateHTTPTimeout       = 7 * time.Second
	rateMaxBody           = 1 << 20 // 1 MiB
	rateSuccessTTL        = 15 * time.Minute
	rateNegativeTTL       = 45 * time.Second
	rateCacheMaxEntries   = 256
	rateAuthCooldownTTL   = 30 * time.Minute
	rate429DefaultBackoff = 60 * time.Second
	rate429MinBackoff     = 5 * time.Second
	rate429MaxBackoff     = 15 * time.Minute
	maxInFlightPerCarrier = 3
	defaultMinDimCM       = 1.0
	defaultMinWeightKg    = 0.1
	mmPerCM               = 10.0
	shipCutoffUTCHour     = 14
	isoDatePrefixLen      = 10
	dhlDefaultBaseURL     = "https://express.api.dhl.com/mydhlapi"
	fedexDefaultBaseURL   = "https://apis.fedex.com"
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
	CompanyCode       string
	Origin            RateAddress
	Destination       RateAddress
	Parcels           []ParcelDimensions
	CustomsRequired   bool
	RequirePickup     bool
	InsuranceValue    float64
	InsuranceCurrency string
	ShipDate          time.Time
}

type cachedLiveRates struct {
	quotes    []RateQuote
	notes     []string
	expiresAt time.Time
}

type carrierCooldownEntry struct {
	until time.Time
	note  string
}

// RateClient queries configured native carrier REST Rating APIs concurrently with:
//   - singleflight request coalescing per unique (origin, destination, parcels, customs) key,
//   - differential TTL caching (15m for valid quotes, 45s for transient failures),
//   - singleflight-coalesced OAuth2 token caching,
//   - per-carrier circuit-breaker cooldowns on HTTP 401/403 (30m) and HTTP 429 (Retry-After),
//   - per-carrier bounded concurrency semaphores (max 3 simultaneous outbound calls per carrier).
type RateClient struct {
	httpClient *http.Client
	providers  map[string]config.CarrierProviderConfig
	now        func() time.Time
	tokens     *oauthTokenCache

	mu        sync.Mutex
	cache     map[string]cachedLiveRates
	cooldowns map[string]carrierCooldownEntry
	sems      map[string]chan struct{}
	sf        singleflight.Group
}

// NewRateClient constructs a TLS 1.2+ [RateClient] from configured carrier providers.
// Returns nil when no providers are configured.
func NewRateClient(providers map[string]config.CarrierProviderConfig) *RateClient {
	if len(providers) == 0 {
		return nil
	}
	norm := make(map[string]config.CarrierProviderConfig, len(providers))
	sems := make(map[string]chan struct{}, len(providers))
	for k, v := range providers {
		ck := strings.ToLower(strings.TrimSpace(k))
		norm[ck] = v
		sems[ck] = make(chan struct{}, maxInFlightPerCarrier)
	}
	httpCli := &http.Client{
		Timeout: rateHTTPTimeout,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		},
	}
	return &RateClient{
		httpClient: httpCli,
		providers:  norm,
		now:        time.Now,
		tokens:     newOAuthTokenCache(httpCli, time.Now),
		cache:      make(map[string]cachedLiveRates),
		cooldowns:  make(map[string]carrierCooldownEntry),
		sems:       sems,
	}
}

// WithClock overrides the internal clock for deterministic unit testing.
func (c *RateClient) WithClock(now func() time.Time) *RateClient {
	if c == nil || now == nil {
		return c
	}
	c.now = now
	c.tokens.now = now
	return c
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
	fmt.Fprintf(&b, "%s|%s:%s:%s|%s:%s:%s|%t|pu:%t|ins:%.2f:%s",
		strings.TrimSpace(req.CompanyCode),
		strings.ToUpper(strings.TrimSpace(req.Origin.CountryCode)),
		strings.TrimSpace(req.Origin.PostalCode),
		strings.ToLower(strings.TrimSpace(req.Origin.CityName)),
		strings.ToUpper(strings.TrimSpace(req.Destination.CountryCode)),
		strings.TrimSpace(req.Destination.PostalCode),
		strings.ToLower(strings.TrimSpace(req.Destination.CityName)),
		req.CustomsRequired,
		req.RequirePickup,
		req.InsuranceValue,
		strings.ToUpper(strings.TrimSpace(req.InsuranceCurrency)),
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
	ttl := rateSuccessTTL
	if len(quotes) == 0 {
		ttl = rateNegativeTTL
	}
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
		expiresAt: now.Add(ttl),
	}
}

func (c *RateClient) checkCooldown(carrier string) (string, bool) {
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	cd, ok := c.cooldowns[carrier]
	if !ok {
		return "", false
	}
	if !now.Before(cd.until) {
		delete(c.cooldowns, carrier)
		return "", false
	}
	return cd.note, true
}

func (c *RateClient) setCooldown(carrier string, dur time.Duration, note string) {
	c.mu.Lock()
	c.cooldowns[carrier] = carrierCooldownEntry{
		until: c.now().Add(dur),
		note:  note,
	}
	c.mu.Unlock()
}

func parseRetryAfter(raw string, now time.Time) time.Duration {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return rate429DefaultBackoff
	}
	if secs, err := strconv.Atoi(trimmed); err == nil && secs > 0 {
		return clampBackoff(time.Duration(secs) * time.Second)
	}
	if dt, err := http.ParseTime(trimmed); err == nil {
		return clampBackoff(dt.Sub(now))
	}
	return rate429DefaultBackoff
}

func clampBackoff(d time.Duration) time.Duration {
	if d < rate429MinBackoff {
		return rate429MinBackoff
	}
	if d > rate429MaxBackoff {
		return rate429MaxBackoff
	}
	return d
}

func (c *RateClient) acquireCarrierSlot(ctx context.Context, carrier string) (func(), bool) {
	sem := c.sems[carrier]
	if sem == nil {
		return func() {}, true
	}
	select {
	case sem <- struct{}{}:
		return func() { <-sem }, true
	case <-ctx.Done():
		return nil, false
	}
}

type liveRateResult struct {
	quotes []RateQuote
	notes  []string
}

// FetchLiveRates queries all configured & credentialed carriers concurrently with
// singleflight request coalescing, differential TTL caching, OAuth token reuse,
// and per-carrier cooldown / concurrency protection.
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
	if cachedQ, cachedN, ok := c.getCachedRates(key, c.now()); ok {
		return cachedQ, cachedN
	}

	// Singleflight coalesces concurrent cold lookups for the same shipment/route.
	// Detach caller cancellation so one closed tab cannot abort a shared fetch.
	ch := c.sf.DoChan(key, func() (any, error) {
		if cachedQ, cachedN, ok := c.getCachedRates(key, c.now()); ok {
			return liveRateResult{quotes: cachedQ, notes: cachedN}, nil
		}
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rateHTTPTimeout)
		defer cancel()
		qs, ns := c.fanOutLiveRates(fetchCtx, req)
		c.putCachedRates(key, c.now(), qs, ns)
		return liveRateResult{quotes: qs, notes: ns}, nil
	})

	select {
	case <-ctx.Done():
		return nil, nil
	case res := <-ch:
		out, _ := res.Val.(liveRateResult)
		return append([]RateQuote(nil), out.quotes...), append([]string(nil), out.notes...)
	}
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
			if cdNote, cooling := c.checkCooldown(carrierName); cooling {
				results[i] = carrierRes{note: cdNote}
				return
			}
			release, ok := c.acquireCarrierSlot(ctx, carrierName)
			if !ok {
				return
			}
			defer release()

			qCtx, cancel := context.WithTimeout(ctx, rateHTTPTimeout)
			defer cancel()
			switch carrierName {
			case "dhl":
				qs, note := c.fetchDHLRates(qCtx, providerCfg, req)
				results[i] = carrierRes{quotes: qs, note: note}
			case "fedex", "fdx", "fed":
				qs, note := c.fetchFedExRates(qCtx, carrierName, providerCfg, req)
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

type dhlValueAddedService struct {
	ServiceCode string  `json:"serviceCode"`
	Value       float64 `json:"value,omitempty"`
	Currency    string  `json:"currency,omitempty"`
}

type dhlRatePostReq struct {
	CustomerDetails struct {
		ShipperDetails  dhlRatePlace `json:"shipperDetails"`
		ReceiverDetails dhlRatePlace `json:"receiverDetails"`
	} `json:"customerDetails"`
	Accounts                   []dhlRateAccount       `json:"accounts"`
	PlannedShippingDateAndTime string                 `json:"plannedShippingDateAndTime"`
	UnitOfMeasurement          string                 `json:"unitOfMeasurement"`
	IsCustomsDeclarable        bool                   `json:"isCustomsDeclarable"`
	ValueAddedServices         []dhlValueAddedService `json:"valueAddedServices,omitempty"`
	Packages                   []dhlRatePackage       `json:"packages"`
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

type dhlPriceBreakdown struct {
	CurrencyType string `json:"currencyType"`
	Breakdown    []struct {
		Name        string  `json:"name"`
		ServiceCode string  `json:"serviceCode"`
		Price       float64 `json:"price"`
	} `json:"breakdown"`
}

type dhlRateResp struct {
	Products []struct {
		ProductName            string              `json:"productName"`
		ProductCode            string              `json:"productCode"`
		TotalPrice             []dhlTotalPrice     `json:"totalPrice"`
		DetailedPriceBreakdown []dhlPriceBreakdown `json:"detailedPriceBreakdown"`
		DeliveryCapabilities   struct {
			EstimatedDeliveryDateAndTime string `json:"estimatedDeliveryDateAndTime"`
			TotalTransitDays             int    `json:"totalTransitDays"`
		} `json:"deliveryCapabilities"`
	} `json:"products"`
}

func buildDHLRatePayload(account string, req LiveRateRequest) dhlRatePostReq {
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
	if req.InsuranceValue > 0 {
		insCurr := strings.ToUpper(strings.TrimSpace(req.InsuranceCurrency))
		if insCurr == "" {
			insCurr = "EUR"
		}
		payload.ValueAddedServices = []dhlValueAddedService{{
			ServiceCode: "II",
			Value:       req.InsuranceValue,
			Currency:    insCurr,
		}}
	}
	payload.Packages = make([]dhlRatePackage, 0, len(req.Parcels))
	for _, p := range req.Parcels {
		var dp dhlRatePackage
		dp.Weight = math.Max(roundKg(p.GrossWeightKg), defaultMinWeightKg)
		dp.Dimensions.Length = math.Max(math.Round(p.LengthMM/mmPerCM), defaultMinDimCM)
		dp.Dimensions.Width = math.Max(math.Round(p.WidthMM/mmPerCM), defaultMinDimCM)
		dp.Dimensions.Height = math.Max(math.Round(p.HeightMM/mmPerCM), defaultMinDimCM)
		payload.Packages = append(payload.Packages, dp)
	}
	return payload
}

func parseDHLRateQuotes(raw []byte, req LiveRateRequest) []RateQuote {
	var parsed dhlRateResp
	if uErr := json.Unmarshal(raw, &parsed); uErr != nil {
		return nil
	}
	isIntraEU := IsEUCountry(req.Origin.CountryCode) && IsEUCountry(req.Destination.CountryCode)
	quotes := make([]RateQuote, 0, len(parsed.Products))
	for _, prod := range parsed.Products {
		priceVal, currency, ok := pickDHLBillingPrice(prod.TotalPrice)
		if !ok {
			continue
		}
		code := strings.TrimSpace(prod.ProductCode)
		name := normalizeDHLProductName(prod.ProductName, code, isIntraEU)
		days := prod.DeliveryCapabilities.TotalTransitDays
		q := RateQuote{
			Carrier:         carrierNameDHL,
			ServiceCode:     code,
			ServiceName:     name,
			Source:          QuoteSourceLiveAPI,
			EstimatedCost:   &priceVal,
			Currency:        currency,
			EstimatedDays:   formatTransitSummary(prod.DeliveryCapabilities.EstimatedDeliveryDateAndTime, days),
			TransitDays:     days,
			TimeDefinite:    DetectTimeDefinite(name),
			CustomsIncluded: true,
			PickupIncluded:  code != "7" && code != "8",
			TrackingLevel:   TrackingLevelFull,
			Reason:          "Live contracted rate via DHL Express API (sender pickup incl.)",
		}
		if req.InsuranceValue > 0 {
			iv := req.InsuranceValue
			q.InsuredValue = &iv
			if insFee, found := extractDHLInsuranceFee(prod.DetailedPriceBreakdown); found {
				q.InsuranceCost = &insFee
			}
		}
		quotes = append(quotes, q)
	}
	return quotes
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
	bodyBytes, err := json.Marshal(buildDHLRatePayload(account, req))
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
	if resp.StatusCode == http.StatusTooManyRequests {
		backoff := parseRetryAfter(resp.Header.Get("Retry-After"), c.now())
		note := fmt.Sprintf("DHL Express rate limit reached (HTTP 429) — pausing live DHL rate queries for %s.", backoff.Round(time.Second))
		c.setCooldown("dhl", backoff, note)
		return nil, note
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		note := "DHL Express API credentials are not authorized for live rating."
		c.setCooldown("dhl", rateAuthCooldownTTL, note)
		return nil, note
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Sprintf("DHL Express live rates unavailable for this address (HTTP %d).", resp.StatusCode)
	}
	return parseDHLRateQuotes(raw, req), ""
}

func normalizeDHLProductName(rawName, productCode string, isIntraEU bool) string {
	name := strings.TrimSpace(rawName)
	code := strings.ToUpper(strings.TrimSpace(productCode))
	// DHL labels intra-EU express (product code U) as "EXPRESS WORLDWIDE"; rename cleanly
	// on intra-EU lanes so agents see its true EU Express role rather than "Worldwide".
	if isIntraEU && (code == "U" || strings.EqualFold(name, "EXPRESS WORLDWIDE")) {
		return "Express EU"
	}
	return name
}

func extractDHLInsuranceFee(breakdowns []dhlPriceBreakdown) (float64, bool) {
	for _, bd := range breakdowns {
		if !strings.EqualFold(bd.CurrencyType, "BILLC") {
			continue
		}
		for _, item := range bd.Breakdown {
			if strings.EqualFold(item.ServiceCode, "II") || strings.Contains(strings.ToUpper(item.Name), "INSURANCE") {
				if item.Price > 0 {
					return item.Price, true
				}
			}
		}
	}
	return 0, false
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
	pickupType := "USE_SCHEDULED_PICKUP"
	if !req.RequirePickup {
		pickupType = "DROPOFF_AT_FEDEX_LOCATION"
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
			"pickupType":                pickupType,
			"rateRequestType":           []string{"ACCOUNT", "LIST"},
			"requestedPackageLineItems": pkgItems,
		},
	}
}

func parseFedExRateQuotes(raw []byte, pickupIncluded bool) []RateQuote {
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
		svcName := strings.TrimSpace(d.ServiceName)
		quotes = append(quotes, RateQuote{
			Carrier:         carrierNameFedEx,
			ServiceCode:     strings.TrimSpace(d.ServiceType),
			ServiceName:     svcName,
			Source:          QuoteSourceLiveAPI,
			EstimatedCost:   &costCopy,
			Currency:        strings.ToUpper(strings.TrimSpace(currency)),
			EstimatedDays:   formatTransitSummary(d.OperationalDetail.DeliveryDate, 0),
			TimeDefinite:    DetectTimeDefinite(svcName),
			CustomsIncluded: true,
			PickupIncluded:  pickupIncluded,
			IsFreight:       strings.Contains(strings.ToUpper(svcName), "FREIGHT"),
			TrackingLevel:   TrackingLevelFull,
			Reason:          "Live contracted rate via FedEx Rates API",
		})
	}
	return quotes
}

func (c *RateClient) doFedExRateHTTP(ctx context.Context, rateURL, token string, bodyBytes []byte) ([]byte, int, string, error) {
	rateReq, err := http.NewRequestWithContext(ctx, http.MethodPost, rateURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, 0, "", fmt.Errorf("build fedex rate request: %w", err)
	}
	rateReq.Header.Set(hdrAuthorization, "Bearer "+token)
	rateReq.Header.Set(hdrContentType, "application/json")
	rateReq.Header.Set("Accept", "application/json")

	rateResp, err := c.httpClient.Do(rateReq)
	if err != nil {
		return nil, 0, "", fmt.Errorf("execute fedex rate request: %w", err)
	}
	defer func() { _ = rateResp.Body.Close() }()
	raw, readErr := readPossiblyGzippedBody(rateResp)
	return raw, rateResp.StatusCode, rateResp.Header.Get("Retry-After"), readErr
}

func (c *RateClient) callFedExRatesWithTokenRetry(
	ctx context.Context,
	rateURL, tokenURL, clientID, clientSecret, token string,
	bodyBytes []byte,
) ([]byte, int, string, error) {
	raw, status, retryAfter, err := c.doFedExRateHTTP(ctx, rateURL, token, bodyBytes)
	if err != nil || status != http.StatusUnauthorized {
		return raw, status, retryAfter, err
	}
	// Cached OAuth token may have been revoked server-side; invalidate and retry once.
	c.tokens.Invalidate(tokenURL, clientID)
	freshTok, _, fErr := c.tokens.Get(ctx, tokenURL, clientID, clientSecret)
	if fErr != nil {
		return nil, status, retryAfter, fErr
	}
	if freshTok == "" {
		return raw, status, retryAfter, nil
	}
	return c.doFedExRateHTTP(ctx, rateURL, freshTok, bodyBytes)
}

func (c *RateClient) fetchFedExRates(ctx context.Context, carrierKey string, cfg config.CarrierProviderConfig, req LiveRateRequest) ([]RateQuote, string) {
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
	token, tokStatus, tokErr := c.tokens.Get(ctx, tokenURL, clientID, clientSecret)
	if tokErr != nil {
		if tokStatus == http.StatusUnauthorized || tokStatus == http.StatusForbidden {
			note := "FedEx OAuth credentials rejected — verify client ID/secret in carrier configuration."
			c.setCooldown(carrierKey, rateAuthCooldownTTL, note)
			return nil, note
		}
		return nil, "FedEx OAuth authentication failed."
	}

	bodyBytes, err := json.Marshal(buildFedExRatePayload(account, req))
	if err != nil {
		return nil, ""
	}
	raw, status, retryAfter, httpErr := c.callFedExRatesWithTokenRetry(
		ctx, base+"/rate/v1/rates/quotes", tokenURL, clientID, clientSecret, token, bodyBytes,
	)
	if httpErr != nil {
		return nil, "FedEx live rate lookup timed out or failed."
	}
	return c.interpretFedExRateResponse(carrierKey, raw, status, retryAfter, req.RequirePickup)
}

func (c *RateClient) interpretFedExRateResponse(carrierKey string, raw []byte, status int, retryAfter string, pickupIncluded bool) ([]RateQuote, string) {
	if status == http.StatusTooManyRequests {
		backoff := parseRetryAfter(retryAfter, c.now())
		note := fmt.Sprintf("FedEx rate limit reached (HTTP 429) — pausing live FedEx rate queries for %s.", backoff.Round(time.Second))
		c.setCooldown(carrierKey, backoff, note)
		return nil, note
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		note := "FedEx credentials are currently scoped for Tracking only — add the Rates & Transit Times API in FedEx Developer Portal to display live FedEx prices."
		c.setCooldown(carrierKey, rateAuthCooldownTTL, note)
		return nil, note
	}
	if status < http.StatusOK || status >= http.StatusMultipleChoices {
		return nil, fmt.Sprintf("FedEx live rates unavailable for this address (HTTP %d).", status)
	}
	return parseFedExRateQuotes(raw, pickupIncluded), ""
}
