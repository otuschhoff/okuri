package web

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/sync/singleflight"

	"github.com/otuschhoff/okuri/auth"
)

const (
	addressLookupTimeout    = 4 * time.Second
	addressLookupCacheTTL   = 5 * time.Minute
	addressLookupCacheMax   = 512
	addressLookupMaxBody    = 256 << 10 // 256 KiB
	addressLookupMaxResults = 10
	jpPostalDigits          = 7
	frPostalDigits          = 5

	providerOpenPLZ    = "openplz"
	providerJPPostal   = "jp-postal"
	providerFRBAN      = "ban-fr"
	providerPostcodes  = "postcodes.io"
	providerROPostal   = "codul-postal.ro"
	providerPhoton     = "photon"
	providerZippopotam = "zippopotam"
)

// AddressSuggestion is a normalized postal/street autocomplete candidate returned by
// GET /api/address/lookup across all country providers.
type AddressSuggestion struct {
	Street     string `json:"street"`
	Zip        string `json:"zip"`
	City       string `json:"city"`
	State      string `json:"state,omitempty"`
	Country    string `json:"country"`
	Label      string `json:"label"`
	LocalLabel string `json:"local_label,omitempty"`
}

// AddressLookupResponse is the JSON payload returned by GET /api/address/lookup.
type AddressLookupResponse struct {
	Provider    string              `json:"provider"`
	Suggestions []AddressSuggestion `json:"suggestions"`
}

type addressLookupCacheEntry struct {
	resp      AddressLookupResponse
	expiresAt time.Time
}

type addressLookupEndpoints struct {
	openPLZ      string
	jpPostal     string
	frBAN        string
	postcodes    string
	roPostal     string
	nlPDOK       string
	noKartverket string
	brViaCEP     string
	inIndiaPost  string
	photon       string
	zippopotam   string
}

type addressLookupClient struct {
	httpClient *http.Client
	endpoints  addressLookupEndpoints
	mu         sync.RWMutex
	cache      map[string]addressLookupCacheEntry
	sf         singleflight.Group
}

func defaultAddressLookupEndpoints() addressLookupEndpoints {
	return addressLookupEndpoints{
		openPLZ:      "https://openplzapi.org",
		jpPostal:     "https://jp-postal-code-api.ttskch.com",
		frBAN:        "https://api-adresse.data.gouv.fr",
		postcodes:    "https://api.postcodes.io",
		roPostal:     "https://codul-postal.ro",
		nlPDOK:       "https://api.pdok.nl",
		noKartverket: "https://ws.geonorge.no",
		brViaCEP:     "https://viacep.com.br",
		inIndiaPost:  "https://api.postalpincode.in",
		photon:       "https://photon.komoot.io",
		zippopotam:   "https://api.zippopotam.us",
	}
}

func newAddressLookupClient(ep addressLookupEndpoints) *addressLookupClient {
	transport := &http.Transport{
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
		},
	}
	return &addressLookupClient{
		httpClient: &http.Client{
			Transport: transport,
			Timeout:   addressLookupTimeout,
		},
		endpoints: ep,
		cache:     make(map[string]addressLookupCacheEntry),
	}
}

func (s *Server) registerAddressLookupRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/address/lookup", s.guard(auth.RoleViewer, http.HandlerFunc(s.handleAddressLookup)))
}

func (s *Server) handleAddressLookup(w http.ResponseWriter, r *http.Request) {
	if !s.deps.Config.Server.IsAddressLookupEnabled() {
		writeJSON(w, http.StatusOK, AddressLookupResponse{
			Provider:    "disabled",
			Suggestions: []AddressSuggestion{},
		})
		return
	}
	q := r.URL.Query()
	country := strings.ToUpper(strings.TrimSpace(q.Get("country")))
	postal := strings.TrimSpace(q.Get("postal_code"))
	street := strings.TrimSpace(q.Get("street"))
	freeQuery := strings.TrimSpace(q.Get("q"))

	if postal == "" && street == "" && freeQuery == "" {
		writeJSON(w, http.StatusOK, AddressLookupResponse{
			Provider:    "",
			Suggestions: []AddressSuggestion{},
		})
		return
	}

	resp, err := s.addrLookup.Lookup(r.Context(), country, postal, street, freeQuery)
	if err != nil {
		// Upstream postal APIs are best-effort helpers; degrade gracefully to empty list.
		s.deps.Logger.DebugContext(r.Context(), "address lookup upstream error",
			"country", country, "error", err)
		writeJSON(w, http.StatusOK, AddressLookupResponse{
			Provider:    resp.Provider,
			Suggestions: []AddressSuggestion{},
		})
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (c *addressLookupClient) Lookup(
	ctx context.Context,
	country, postal, street, freeQuery string,
) (AddressLookupResponse, error) {
	cacheKey := country + "|" + postal + "|" + street + "|" + freeQuery
	if cached, ok := c.getCached(cacheKey); ok {
		return cached, nil
	}

	ch := c.sf.DoChan(cacheKey, func() (any, error) {
		if cached, ok := c.getCached(cacheKey); ok {
			return cached, nil
		}
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), addressLookupTimeout)
		defer cancel()
		return c.lookupUncached(fetchCtx, cacheKey, country, postal, street, freeQuery)
	})
	select {
	case <-ctx.Done():
		return AddressLookupResponse{}, fmt.Errorf("address lookup canceled: %w", ctx.Err())
	case res := <-ch:
		out, _ := res.Val.(AddressLookupResponse)
		return out, res.Err
	}
}

func (c *addressLookupClient) lookupUncached(
	ctx context.Context,
	cacheKey, country, postal, street, freeQuery string,
) (AddressLookupResponse, error) {
	var (
		resp AddressLookupResponse
		err  error
	)

	switch country {
	case "DE", "AT", "CH", "LI":
		resp, err = c.lookupOpenPLZ(ctx, country, postal, street, freeQuery)
	case "JP":
		resp, err = c.lookupJapan(ctx, postal, street, freeQuery)
	case "FR":
		resp, err = c.lookupFranceBAN(ctx, postal, street, freeQuery)
	case "GB", "UK":
		resp, err = c.lookupUK(ctx, postal, street, freeQuery)
	case "RO":
		resp, err = c.lookupRomania(ctx, postal, street, freeQuery)
	case "NL":
		resp, err = c.lookupNetherlandsPDOK(ctx, postal, street, freeQuery)
	case "NO":
		resp, err = c.lookupNorwayKartverket(ctx, postal, street, freeQuery)
	case "BR":
		resp, err = c.lookupBrazilViaCEP(ctx, postal, street, freeQuery)
	case "IN":
		resp, err = c.lookupIndiaPost(ctx, postal, street, freeQuery)
	default:
		resp, err = c.lookupGlobal(ctx, country, postal, street, freeQuery)
	}

	if err == nil {
		if resp.Suggestions == nil {
			resp.Suggestions = []AddressSuggestion{}
		}
		if len(resp.Suggestions) > addressLookupMaxResults {
			resp.Suggestions = resp.Suggestions[:addressLookupMaxResults]
		}
		c.setCached(cacheKey, resp)
	}
	return resp, err
}

func (c *addressLookupClient) getCached(key string) (AddressLookupResponse, bool) {
	c.mu.RLock()
	entry, ok := c.cache[key]
	c.mu.RUnlock()
	if !ok || time.Now().After(entry.expiresAt) {
		return AddressLookupResponse{}, false
	}
	return entry.resp, true
}

func (c *addressLookupClient) setCached(key string, resp AddressLookupResponse) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.cache) >= addressLookupCacheMax {
		clear(c.cache)
	}
	c.cache[key] = addressLookupCacheEntry{
		resp:      resp,
		expiresAt: time.Now().Add(addressLookupCacheTTL),
	}
}

//nolint:gosec // G704: upstream hosts are fixed, hardcoded public postal APIs.
func (c *addressLookupClient) fetchJSON(ctx context.Context, rawURL string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return fmt.Errorf("build lookup request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "okuri/1.0 (+https://github.com/otuschhoff/okuri)")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("execute lookup request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotFound {
		return nil
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("upstream status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, addressLookupMaxBody))
	if err != nil {
		return fmt.Errorf("read lookup body: %w", err)
	}
	if len(body) == 0 {
		return nil
	}
	if decErr := json.Unmarshal(body, dst); decErr != nil {
		return fmt.Errorf("decode lookup json: %w", decErr)
	}
	return nil
}

// --- OpenPLZ (DE, AT, CH, LI) ---

type openPLZLocality struct {
	PostalCode   string `json:"postalCode"`
	Name         string `json:"name"`
	FederalState struct {
		Name string `json:"name"`
	} `json:"federalState"`
	Canton struct {
		Name string `json:"name"`
	} `json:"canton"`
}

type openPLZStreet struct {
	Name         string `json:"name"`
	PostalCode   string `json:"postalCode"`
	Locality     string `json:"locality"`
	FederalState struct {
		Name string `json:"name"`
	} `json:"federalState"`
	Canton struct {
		Name string `json:"name"`
	} `json:"canton"`
}

func (c *addressLookupClient) lookupOpenPLZ(
	ctx context.Context,
	country, postal, street, freeQuery string,
) (AddressLookupResponse, error) {
	cc := strings.ToLower(country)
	streetQ := firstNonEmpty(street, freeQuery)

	if streetQ != "" {
		params := url.Values{}
		params.Set("name", streetQ)
		if postal != "" {
			params.Set("postalCode", postal)
		}
		params.Set("pageSize", "10")
		u := fmt.Sprintf("%s/%s/Streets?%s", strings.TrimRight(c.endpoints.openPLZ, "/"), cc, params.Encode())

		var items []openPLZStreet
		if err := c.fetchJSON(ctx, u, &items); err != nil {
			return AddressLookupResponse{Provider: providerOpenPLZ}, err
		}
		out := make([]AddressSuggestion, 0, len(items))
		for _, it := range items {
			st := firstNonEmpty(it.FederalState.Name, it.Canton.Name)
			out = append(out, AddressSuggestion{
				Street:  it.Name,
				Zip:     it.PostalCode,
				City:    it.Locality,
				State:   st,
				Country: country,
				Label:   formatSuggestionLabel(it.Name, it.PostalCode, it.Locality, st),
			})
		}
		return AddressLookupResponse{Provider: providerOpenPLZ, Suggestions: out}, nil
	}

	params := url.Values{}
	params.Set("postalCode", postal)
	params.Set("pageSize", "10")
	u := fmt.Sprintf("%s/%s/Localities?%s", strings.TrimRight(c.endpoints.openPLZ, "/"), cc, params.Encode())

	var locs []openPLZLocality
	if err := c.fetchJSON(ctx, u, &locs); err != nil {
		return AddressLookupResponse{Provider: providerOpenPLZ}, err
	}
	out := make([]AddressSuggestion, 0, len(locs))
	for _, it := range locs {
		st := firstNonEmpty(it.FederalState.Name, it.Canton.Name)
		out = append(out, AddressSuggestion{
			Zip:     it.PostalCode,
			City:    it.Name,
			State:   st,
			Country: country,
			Label:   formatSuggestionLabel("", it.PostalCode, it.Name, st),
		})
	}
	return AddressLookupResponse{Provider: providerOpenPLZ, Suggestions: out}, nil
}

// --- Japan (jp-postal-code-api + Photon fallback) ---

type jpPostalResponse struct {
	PostalCode string `json:"postalCode"`
	Addresses  []struct {
		JA struct {
			Prefecture string `json:"prefecture"`
			Address1   string `json:"address1"`
			Address2   string `json:"address2"`
			Address3   string `json:"address3"`
		} `json:"ja"`
		EN struct {
			Prefecture string `json:"prefecture"`
			Address1   string `json:"address1"`
			Address2   string `json:"address2"`
			Address3   string `json:"address3"`
		} `json:"en"`
	} `json:"addresses"`
}

func (c *addressLookupClient) lookupJapan(
	ctx context.Context,
	postal, street, freeQuery string,
) (AddressLookupResponse, error) {
	digits := digitsOnly(postal)
	if len(digits) == jpPostalDigits && street == "" {
		u := fmt.Sprintf("%s/api/v1/%s.json", strings.TrimRight(c.endpoints.jpPostal, "/"), digits)
		var payload jpPostalResponse
		if err := c.fetchJSON(ctx, u, &payload); err == nil && len(payload.Addresses) > 0 {
			formattedZip := digits[:3] + "-" + digits[3:]
			out := make([]AddressSuggestion, 0, len(payload.Addresses))
			for _, a := range payload.Addresses {
				enStreet := joinNonEmpty(", ", a.EN.Address2, a.EN.Address3)
				enCity := a.EN.Address1
				enState := a.EN.Prefecture
				jaFull := strings.TrimSpace(a.JA.Prefecture + a.JA.Address1 + a.JA.Address2 + a.JA.Address3)
				out = append(out, AddressSuggestion{
					Street:     enStreet,
					Zip:        formattedZip,
					City:       enCity,
					State:      enState,
					Country:    "JP",
					Label:      formatSuggestionLabel(enStreet, formattedZip, enCity, enState),
					LocalLabel: jaFull,
				})
			}
			return AddressLookupResponse{Provider: providerJPPostal, Suggestions: out}, nil
		}
	}
	return c.lookupPhoton(ctx, "JP", postal, street, freeQuery)
}

// --- France (Official Government BAN API) ---

type frBANResponse struct {
	Features []struct {
		Properties struct {
			Label    string `json:"label"`
			Name     string `json:"name"`
			Postcode string `json:"postcode"`
			City     string `json:"city"`
			Context  string `json:"context"`
		} `json:"properties"`
	} `json:"features"`
}

func (c *addressLookupClient) lookupFranceBAN(
	ctx context.Context,
	postal, street, freeQuery string,
) (AddressLookupResponse, error) {
	q := joinNonEmpty(" ", firstNonEmpty(street, freeQuery), postal)
	if q == "" {
		return AddressLookupResponse{Provider: providerFRBAN}, nil
	}
	params := url.Values{}
	params.Set("q", q)
	if digits := digitsOnly(postal); len(digits) == frPostalDigits {
		params.Set("postcode", digits)
	}
	params.Set("limit", "8")
	u := fmt.Sprintf("%s/search/?%s", strings.TrimRight(c.endpoints.frBAN, "/"), params.Encode())

	var payload frBANResponse
	if err := c.fetchJSON(ctx, u, &payload); err != nil {
		return AddressLookupResponse{Provider: providerFRBAN}, err
	}
	out := make([]AddressSuggestion, 0, len(payload.Features))
	for _, f := range payload.Features {
		p := f.Properties
		out = append(out, AddressSuggestion{
			Street:  p.Name,
			Zip:     p.Postcode,
			City:    p.City,
			State:   p.Context,
			Country: "FR",
			Label:   firstNonEmpty(p.Label, formatSuggestionLabel(p.Name, p.Postcode, p.City, "")),
		})
	}
	return AddressLookupResponse{Provider: providerFRBAN, Suggestions: out}, nil
}

// --- UK (Postcodes.io + Photon for street search) ---

type ukPostcodeResponse struct {
	Status int `json:"status"`
	Result *struct {
		Postcode      string `json:"postcode"`
		AdminDistrict string `json:"admin_district"`
		Region        string `json:"region"`
		Country       string `json:"country"`
	} `json:"result"`
}

func (c *addressLookupClient) lookupUK(
	ctx context.Context,
	postal, street, freeQuery string,
) (AddressLookupResponse, error) {
	if street == "" && freeQuery == "" && postal != "" {
		cleanPC := strings.ToUpper(strings.ReplaceAll(postal, " ", ""))
		u := fmt.Sprintf("%s/postcodes/%s", strings.TrimRight(c.endpoints.postcodes, "/"), url.PathEscape(cleanPC))
		var payload ukPostcodeResponse
		if err := c.fetchJSON(ctx, u, &payload); err == nil && payload.Result != nil {
			r := payload.Result
			city := firstNonEmpty(r.AdminDistrict, r.Region)
			return AddressLookupResponse{
				Provider: providerPostcodes,
				Suggestions: []AddressSuggestion{{
					Zip:     r.Postcode,
					City:    city,
					State:   r.Region,
					Country: "GB",
					Label:   formatSuggestionLabel("", r.Postcode, city, r.Region),
				}},
			}, nil
		}
	}
	return c.lookupPhoton(ctx, "GB", postal, street, freeQuery)
}

// --- Romania (codul-postal.ro Poșta Română dataset + Photon fallback) ---

type roPostalItem struct {
	Type      string `json:"type"`
	Name      string `json:"name"`
	Sub       string `json:"sub"`
	CodPostal string `json:"cod_postal"`
}

func (c *addressLookupClient) lookupRomania(
	ctx context.Context,
	postal, street, freeQuery string,
) (AddressLookupResponse, error) {
	q := joinNonEmpty(" ", firstNonEmpty(street, freeQuery), postal)
	if q == "" {
		return AddressLookupResponse{Provider: providerROPostal}, nil
	}
	params := url.Values{}
	params.Set("q", q)
	u := fmt.Sprintf("%s/api/search?%s", strings.TrimRight(c.endpoints.roPostal, "/"), params.Encode())

	var items []roPostalItem
	if err := c.fetchJSON(ctx, u, &items); err == nil && len(items) > 0 {
		out := make([]AddressSuggestion, 0, len(items))
		for _, it := range items {
			st, city, state := parseROItem(it)
			zip := firstNonEmpty(it.CodPostal, postal)
			if st == "" && city == "" && zip == "" {
				continue
			}
			out = append(out, AddressSuggestion{
				Street:  st,
				Zip:     zip,
				City:    city,
				State:   state,
				Country: "RO",
				Label:   formatSuggestionLabel(st, zip, city, state),
			})
		}
		if len(out) > 0 {
			return AddressLookupResponse{Provider: providerROPostal, Suggestions: out}, nil
		}
	}
	return c.lookupPhoton(ctx, "RO", postal, street, freeQuery)
}

func parseROItem(it roPostalItem) (string, string, string) {
	var street, city, state string
	parts := strings.Split(it.Sub, "·")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}

	if len(parts) > 0 {
		loc := parts[len(parts)-1]
		if c, county, ok := strings.Cut(loc, ","); ok {
			city = strings.TrimSpace(c)
			state = strings.TrimSpace(county)
		} else {
			city = loc
		}
	}
	for _, p := range parts {
		if strings.HasPrefix(p, "Sector ") && state == "" {
			state = p
		}
	}

	switch it.Type {
	case "strada":
		street = strings.TrimSpace(it.Name)
	case "cod":
		if len(parts) >= 2 && !strings.HasPrefix(parts[0], "nr.") && !strings.HasPrefix(parts[0], "Sector ") {
			street = parts[0]
		}
	default:
		if it.Name != "" && it.Name != it.CodPostal {
			city = firstNonEmpty(city, strings.TrimSpace(it.Name))
		}
	}
	return street, city, state
}

// --- Global (IT, KR, US, etc. via Photon + Zippopotam fallback) ---

type zippopotamResponse struct {
	PostCode string `json:"post code"`
	Places   []struct {
		PlaceName string `json:"place name"`
		State     string `json:"state"`
	} `json:"places"`
}

func (c *addressLookupClient) lookupGlobal(
	ctx context.Context,
	country, postal, street, freeQuery string,
) (AddressLookupResponse, error) {
	if street == "" && freeQuery == "" && postal != "" && len(country) == 2 {
		if resp, err := c.lookupZippopotam(ctx, country, postal); err == nil && len(resp.Suggestions) > 0 {
			return resp, nil
		}
	}
	return c.lookupPhoton(ctx, country, postal, street, freeQuery)
}

func (c *addressLookupClient) lookupZippopotam(
	ctx context.Context,
	country, postal string,
) (AddressLookupResponse, error) {
	u := fmt.Sprintf("%s/%s/%s",
		strings.TrimRight(c.endpoints.zippopotam, "/"),
		strings.ToLower(country),
		url.PathEscape(postal),
	)
	var payload zippopotamResponse
	if err := c.fetchJSON(ctx, u, &payload); err != nil {
		return AddressLookupResponse{Provider: providerZippopotam}, err
	}
	out := make([]AddressSuggestion, 0, len(payload.Places))
	for _, p := range payload.Places {
		out = append(out, AddressSuggestion{
			Zip:     firstNonEmpty(payload.PostCode, postal),
			City:    p.PlaceName,
			State:   p.State,
			Country: country,
			Label:   formatSuggestionLabel("", firstNonEmpty(payload.PostCode, postal), p.PlaceName, p.State),
		})
	}
	return AddressLookupResponse{Provider: providerZippopotam, Suggestions: out}, nil
}

type photonResponse struct {
	Features []struct {
		Properties struct {
			Name        string `json:"name"`
			Street      string `json:"street"`
			HouseNumber string `json:"housenumber"`
			Postcode    string `json:"postcode"`
			City        string `json:"city"`
			District    string `json:"district"`
			County      string `json:"county"`
			State       string `json:"state"`
			CountryCode string `json:"countrycode"`
			Type        string `json:"type"`
		} `json:"properties"`
	} `json:"features"`
}

func (c *addressLookupClient) lookupPhoton(
	ctx context.Context,
	country, postal, street, freeQuery string,
) (AddressLookupResponse, error) {
	parts := make([]string, 0, 3)
	if s := firstNonEmpty(street, freeQuery); s != "" {
		parts = append(parts, s)
	}
	if postal != "" {
		parts = append(parts, postal)
	}
	if country != "" && len(parts) == 1 {
		parts = append(parts, country)
	}
	q := strings.Join(parts, " ")
	if q == "" {
		return AddressLookupResponse{Provider: providerPhoton}, errors.New("empty query")
	}

	params := url.Values{}
	params.Set("q", q)
	params.Set("limit", "10")
	params.Set("lang", "en")
	u := fmt.Sprintf("%s/api/?%s", strings.TrimRight(c.endpoints.photon, "/"), params.Encode())

	var payload photonResponse
	if err := c.fetchJSON(ctx, u, &payload); err != nil {
		return AddressLookupResponse{Provider: providerPhoton}, err
	}

	out := make([]AddressSuggestion, 0, len(payload.Features))
	for _, f := range payload.Features {
		p := f.Properties
		cc := strings.ToUpper(strings.TrimSpace(p.CountryCode))
		if country != "" && cc != "" && cc != country {
			continue
		}
		stName := p.Street
		if stName == "" && (p.Type == "street" || p.Type == "house") {
			stName = p.Name
		}
		if stName != "" && p.HouseNumber != "" {
			stName = stName + " " + p.HouseNumber
		}
		city := firstNonEmpty(p.City, p.District, p.County)
		zip := firstNonEmpty(p.Postcode, postal)
		if stName == "" && city == "" && zip == "" {
			continue
		}
		out = append(out, AddressSuggestion{
			Street:  stName,
			Zip:     zip,
			City:    city,
			State:   p.State,
			Country: firstNonEmpty(cc, country),
			Label:   formatSuggestionLabel(stName, zip, city, p.State),
		})
	}
	return AddressLookupResponse{Provider: providerPhoton, Suggestions: out}, nil
}

func digitsOnly(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func joinNonEmpty(sep string, vals ...string) string {
	nonEmpty := make([]string, 0, len(vals))
	for _, v := range vals {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			nonEmpty = append(nonEmpty, trimmed)
		}
	}
	return strings.Join(nonEmpty, sep)
}

func formatSuggestionLabel(street, zip, city, state string) string {
	zipCity := joinNonEmpty(" ", zip, city)
	base := joinNonEmpty(", ", street, zipCity)
	if state != "" && !strings.EqualFold(state, city) {
		return base + " (" + state + ")"
	}
	return base
}
