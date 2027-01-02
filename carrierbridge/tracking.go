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
	"os"
	"strings"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/otuschhoff/okuri/config"
)

const (
	trackingHTTPTimeout     = 8 * time.Second
	trackingMaxBody         = 512 << 10 // 512 KiB
	jsonFieldTrackingNumber = "trackingNumber"
	hdrAuthorization        = "Authorization"
	hdrContentType          = "Content-Type"
	carrierNameDHL          = "DHL"
	carrierNameFedEx        = "FedEx"
)

// ErrTrackingNotConfigured is returned when no REST credentials exist for the requested carrier.
var ErrTrackingNotConfigured = errors.New("carrier tracking API credentials are not configured")

// TrackingEvent is a normalized milestone fetched from a carrier tracking API.
type TrackingEvent struct {
	TrackingID  string `json:"tracking_id"`
	Carrier     string `json:"carrier"`
	EventTime   string `json:"event_time"`
	StatusCode  string `json:"status_code"`
	Description string `json:"description"`
	Location    string `json:"location"`
	Source      string `json:"source"`
}

// TrackingClient queries DHL, FedEx, or UPS native tracking APIs when configured,
// using singleflight-coalesced OAuth2 token caching and concurrent request coalescing
// per (carrier, trackingID).
type TrackingClient struct {
	httpClient *http.Client
	providers  map[string]config.CarrierProviderConfig
	tokens     *oauthTokenCache
	sf         singleflight.Group
}

// NewTrackingClient constructs a TLS 1.2+ [TrackingClient] from configured carrier providers.
func NewTrackingClient(providers map[string]config.CarrierProviderConfig) *TrackingClient {
	norm := make(map[string]config.CarrierProviderConfig, len(providers))
	for k, v := range providers {
		norm[strings.ToLower(strings.TrimSpace(k))] = v
	}
	httpCli := &http.Client{
		Timeout: trackingHTTPTimeout,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		},
	}
	return &TrackingClient{
		httpClient: httpCli,
		providers:  norm,
		tokens:     newOAuthTokenCache(httpCli, time.Now),
	}
}

func resolveSecret(direct, envName string) string {
	if v := strings.TrimSpace(direct); v != "" {
		return v
	}
	if e := strings.TrimSpace(envName); e != "" {
		return strings.TrimSpace(os.Getenv(e))
	}
	return ""
}

// HasProvider reports whether tracking API credentials exist for carrier ("DHL", "FedEx", "UPS").
func (c *TrackingClient) HasProvider(carrier string) bool {
	if c == nil {
		return false
	}
	cfg, ok := c.providers[strings.ToLower(strings.TrimSpace(carrier))]
	if !ok {
		return false
	}
	return resolveSecret(cfg.ClientID, cfg.ClientIDEnv) != "" ||
		resolveSecret(cfg.APIKey, cfg.APIKeyEnv) != ""
}

// FetchEvents retrieves normalized tracking events from the carrier's official REST API.
// Concurrent requests for the same (carrier, trackingID) coalesce via singleflight so
// simultaneous UI refreshes or manual sync clicks only issue one outbound carrier call.
func (c *TrackingClient) FetchEvents(ctx context.Context, carrier, trackingID string) ([]TrackingEvent, error) {
	if c == nil {
		return nil, ErrTrackingNotConfigured
	}
	code := strings.ToLower(strings.TrimSpace(carrier))
	tid := strings.TrimSpace(trackingID)
	cfg, ok := c.providers[code]
	if !ok || (resolveSecret(cfg.ClientID, cfg.ClientIDEnv) == "" && resolveSecret(cfg.APIKey, cfg.APIKeyEnv) == "") {
		return nil, fmt.Errorf("%w for carrier %q", ErrTrackingNotConfigured, carrier)
	}
	sfKey := code + "|" + strings.ToUpper(tid)
	ch := c.sf.DoChan(sfKey, func() (any, error) {
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), trackingHTTPTimeout)
		defer cancel()
		switch code {
		case "dhl":
			return c.fetchDHL(fetchCtx, cfg, tid)
		case "fedex", "fdx", "fed":
			return c.fetchFedEx(fetchCtx, cfg, tid)
		case "ups":
			return c.fetchUPS(fetchCtx, cfg, tid)
		default:
			return nil, fmt.Errorf("%w: unsupported carrier %q", ErrInvalidCarrier, carrier)
		}
	})
	select {
	case <-ctx.Done():
		return nil, fmt.Errorf("tracking fetch canceled: %w", ctx.Err())
	case res := <-ch:
		if res.Err != nil {
			return nil, res.Err
		}
		events, _ := res.Val.([]TrackingEvent)
		return append([]TrackingEvent(nil), events...), nil
	}
}

type dhlTrackResp struct {
	Shipments []struct {
		Events []struct {
			Timestamp   string `json:"timestamp"`
			StatusCode  string `json:"statusCode"`
			Description string `json:"description"`
			Location    struct {
				Address struct {
					AddressLocality string `json:"addressLocality"`
					CountryCode     string `json:"countryCode"`
				} `json:"address"`
			} `json:"location"`
		} `json:"events"`
	} `json:"shipments"`
}

func (c *TrackingClient) fetchDHL(ctx context.Context, cfg config.CarrierProviderConfig, trackingID string) ([]TrackingEvent, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	lowerBase := strings.ToLower(base)
	apiKey := resolveSecret(cfg.APIKey, cfg.APIKeyEnv)
	clientID := resolveSecret(cfg.ClientID, cfg.ClientIDEnv)
	clientSecret := resolveSecret(cfg.ClientSecret, cfg.ClientSecretEnv)

	if apiKey == "" && clientID != "" && clientSecret != "" {
		if strings.Contains(lowerBase, "wsbexpress") {
			return c.fetchDHLWSBExpress(ctx, base, clientID, clientSecret, trackingID)
		}
		return c.fetchMyDHLExpress(ctx, base, clientID, clientSecret, trackingID)
	}

	if base == "" {
		base = "https://api-eu.dhl.com"
	}
	u := fmt.Sprintf("%s/track/shipments?trackingNumber=%s", base, url.QueryEscape(trackingID))
	if apiKey == "" {
		apiKey = clientID
	}
	var payload dhlTrackResp
	if err := c.doReq(ctx, http.MethodGet, u, nil, map[string]string{"DHL-API-Key": apiKey}, &payload); err != nil {
		return nil, fmt.Errorf("dhl track %q: %w", trackingID, err)
	}
	var out []TrackingEvent
	for _, s := range payload.Shipments {
		for _, ev := range s.Events {
			loc := joinTrackLoc(ev.Location.Address.AddressLocality, ev.Location.Address.CountryCode)
			out = append(out, TrackingEvent{
				TrackingID:  trackingID,
				Carrier:     carrierNameDHL,
				EventTime:   strings.TrimSpace(ev.Timestamp),
				StatusCode:  strings.TrimSpace(ev.StatusCode),
				Description: strings.TrimSpace(ev.Description),
				Location:    loc,
				Source:      "dhl_api",
			})
		}
	}
	return out, nil
}

type myDHLExpressTrackResp struct {
	Shipments []struct {
		Events []struct {
			Date        string `json:"date"`
			Time        string `json:"time"`
			TypeCode    string `json:"typeCode"`
			Description string `json:"description"`
			ServiceArea []struct {
				Code        string `json:"code"`
				Description string `json:"description"`
			} `json:"serviceArea"`
		} `json:"events"`
	} `json:"shipments"`
}

func (c *TrackingClient) fetchMyDHLExpress(ctx context.Context, base, username, password, trackingID string) ([]TrackingEvent, error) {
	if base == "" {
		base = "https://express.api.dhl.com/mydhlapi"
	}
	u := fmt.Sprintf("%s/shipments/%s/tracking", base, url.PathEscape(trackingID))
	basic := base64.StdEncoding.EncodeToString([]byte(username + ":" + password))
	var payload myDHLExpressTrackResp
	if err := c.doReq(ctx, http.MethodGet, u, nil, map[string]string{
		hdrAuthorization: "Basic " + basic,
	}, &payload); err != nil {
		return nil, fmt.Errorf("mydhl express track %q: %w", trackingID, err)
	}
	var out []TrackingEvent
	for _, s := range payload.Shipments {
		for _, ev := range s.Events {
			ts := strings.TrimSpace(ev.Date)
			if t := strings.TrimSpace(ev.Time); t != "" {
				ts = ts + "T" + t + "Z"
			}
			loc := ""
			if len(ev.ServiceArea) > 0 {
				loc = strings.TrimSpace(ev.ServiceArea[0].Description)
				if loc == "" {
					loc = strings.TrimSpace(ev.ServiceArea[0].Code)
				}
			}
			out = append(out, TrackingEvent{
				TrackingID:  trackingID,
				Carrier:     carrierNameDHL,
				EventTime:   ts,
				StatusCode:  strings.TrimSpace(ev.TypeCode),
				Description: strings.TrimSpace(ev.Description),
				Location:    loc,
				Source:      "mydhl_express",
			})
		}
	}
	return out, nil
}

type dhlWSBTrackResp struct {
	TrackShipmentRequestResponse struct {
		TrackingResponse struct {
			TrackingResponse struct {
				AWBInfo struct {
					ArrayOfAWBInfoItem []struct {
						ShipmentInfo struct {
							ShipmentEvent struct {
								ArrayOfShipmentEventItem []struct {
									Date         string `json:"Date"`
									Time         string `json:"Time"`
									ServiceEvent struct {
										EventCode   string `json:"EventCode"`
										Description string `json:"Description"`
									} `json:"ServiceEvent"`
									ServiceArea struct {
										ServiceAreaCode string `json:"ServiceAreaCode"`
										Description     string `json:"Description"`
									} `json:"ServiceArea"`
								} `json:"ArrayOfShipmentEventItem"`
							} `json:"ShipmentEvent"`
						} `json:"ShipmentInfo"`
					} `json:"ArrayOfAWBInfoItem"`
				} `json:"AWBInfo"`
			} `json:"TrackingResponse"`
		} `json:"trackingResponse"`
	} `json:"trackShipmentRequestResponse"`
}

func (c *TrackingClient) fetchDHLWSBExpress(ctx context.Context, base, siteID, password, trackingID string) ([]TrackingEvent, error) {
	if base == "" {
		base = "https://wsbexpress.dhl.com/rest/gbl"
	}
	reqPayload := map[string]any{
		"trackShipmentRequest": map[string]any{
			"trackingRequest": map[string]any{
				"TrackingRequest": map[string]any{
					"Request": map[string]any{
						"ServiceHeader": map[string]any{
							"MessageTime":      time.Now().UTC().Format("2006-01-02T15:04:05Z"),
							"MessageReference": "okuri-track-" + trackingID,
						},
					},
					"AWBNumber": map[string]any{
						"ArrayOfAWBNumberItem": []string{trackingID},
					},
					"LevelOfDetails": "ALL_CHECK_POINTS",
					"PiecesEnabled":  "S",
				},
			},
		},
	}
	body, err := json.Marshal(reqPayload)
	if err != nil {
		return nil, fmt.Errorf("marshal dhl wsb track req: %w", err)
	}
	basic := base64.StdEncoding.EncodeToString([]byte(siteID + ":" + password))
	var payload dhlWSBTrackResp
	if err := c.doReq(ctx, http.MethodPost, base+"/TrackingRequest", body, map[string]string{
		hdrAuthorization: "Basic " + basic,
		hdrContentType:   "application/json",
	}, &payload); err != nil {
		return nil, fmt.Errorf("dhl wsbexpress track %q: %w", trackingID, err)
	}
	var out []TrackingEvent
	for _, item := range payload.TrackShipmentRequestResponse.TrackingResponse.TrackingResponse.AWBInfo.ArrayOfAWBInfoItem {
		for _, ev := range item.ShipmentInfo.ShipmentEvent.ArrayOfShipmentEventItem {
			ts := strings.TrimSpace(ev.Date)
			if t := strings.TrimSpace(ev.Time); t != "" {
				ts = ts + "T" + t + "Z"
			}
			loc := strings.TrimSpace(ev.ServiceArea.Description)
			if loc == "" {
				loc = strings.TrimSpace(ev.ServiceArea.ServiceAreaCode)
			}
			out = append(out, TrackingEvent{
				TrackingID:  trackingID,
				Carrier:     carrierNameDHL,
				EventTime:   ts,
				StatusCode:  strings.TrimSpace(ev.ServiceEvent.EventCode),
				Description: strings.TrimSpace(ev.ServiceEvent.Description),
				Location:    loc,
				Source:      "dhl_wsbexpress",
			})
		}
	}
	return out, nil
}

type fedexTrackResp struct {
	Output struct {
		CompleteTrackResults []struct {
			TrackResults []struct {
				ScanEvents []struct {
					Date             string `json:"date"`
					EventType        string `json:"eventType"`
					EventDescription string `json:"eventDescription"`
					ScanLocation     struct {
						City        string `json:"city"`
						CountryCode string `json:"countryCode"`
					} `json:"scanLocation"`
				} `json:"scanEvents"`
			} `json:"trackResults"`
		} `json:"completeTrackResults"`
	} `json:"output"`
}

func (c *TrackingClient) fetchFedEx(ctx context.Context, cfg config.CarrierProviderConfig, trackingID string) ([]TrackingEvent, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = "https://apis.fedex.com"
	}
	tok, err := c.fetchOAuthToken(ctx, cfg, base+"/oauth/token")
	if err != nil {
		return nil, fmt.Errorf("fedex oauth: %w", err)
	}
	body, err := json.Marshal(map[string]any{
		"includeDetailedScans": true,
		"trackingInfo": []map[string]any{
			{"trackingNumberInfo": map[string]string{jsonFieldTrackingNumber: trackingID}},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("marshal fedex track req: %w", err)
	}
	var payload fedexTrackResp
	if err := c.doReq(ctx, http.MethodPost, base+"/track/v1/trackingnumbers", body, map[string]string{
		hdrAuthorization: "Bearer " + tok,
		hdrContentType:   "application/json",
	}, &payload); err != nil {
		return nil, fmt.Errorf("fedex track %q: %w", trackingID, err)
	}
	var out []TrackingEvent
	for _, ctr := range payload.Output.CompleteTrackResults {
		for _, tr := range ctr.TrackResults {
			for _, ev := range tr.ScanEvents {
				loc := joinTrackLoc(ev.ScanLocation.City, ev.ScanLocation.CountryCode)
				out = append(out, TrackingEvent{
					TrackingID:  trackingID,
					Carrier:     carrierNameFedEx,
					EventTime:   strings.TrimSpace(ev.Date),
					StatusCode:  strings.TrimSpace(ev.EventType),
					Description: strings.TrimSpace(ev.EventDescription),
					Location:    loc,
					Source:      "fedex_api",
				})
			}
		}
	}
	return out, nil
}

type upsTrackResp struct {
	TrackResponse struct {
		Shipment []struct {
			Package []struct {
				Activity []struct {
					Date     string `json:"date"`
					Time     string `json:"time"`
					Location struct {
						Address struct {
							City        string `json:"city"`
							CountryCode string `json:"countryCode"`
						} `json:"address"`
					} `json:"location"`
					Status struct {
						Code        string `json:"code"`
						Description string `json:"description"`
					} `json:"status"`
				} `json:"activity"`
			} `json:"package"`
		} `json:"shipment"`
	} `json:"trackResponse"`
}

func (c *TrackingClient) fetchUPS(ctx context.Context, cfg config.CarrierProviderConfig, trackingID string) ([]TrackingEvent, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = "https://onlinetools.ups.com"
	}
	tok, err := c.fetchOAuthToken(ctx, cfg, base+"/security/v1/oauth/token")
	if err != nil {
		return nil, fmt.Errorf("ups oauth: %w", err)
	}
	u := fmt.Sprintf("%s/api/track/v1/details/%s", base, url.PathEscape(trackingID))
	var payload upsTrackResp
	if err := c.doReq(ctx, http.MethodGet, u, nil, map[string]string{
		hdrAuthorization: "Bearer " + tok,
		"transId":        trackingID,
		"transactionSrc": "okuri",
	}, &payload); err != nil {
		return nil, fmt.Errorf("ups track %q: %w", trackingID, err)
	}
	var out []TrackingEvent
	for _, s := range payload.TrackResponse.Shipment {
		for _, pkg := range s.Package {
			for _, act := range pkg.Activity {
				loc := joinTrackLoc(act.Location.Address.City, act.Location.Address.CountryCode)
				out = append(out, TrackingEvent{
					TrackingID:  trackingID,
					Carrier:     "UPS",
					EventTime:   formatUPSDateTime(act.Date, act.Time),
					StatusCode:  strings.TrimSpace(act.Status.Code),
					Description: strings.TrimSpace(act.Status.Description),
					Location:    loc,
					Source:      "ups_api",
				})
			}
		}
	}
	return out, nil
}

func (c *TrackingClient) fetchOAuthToken(ctx context.Context, cfg config.CarrierProviderConfig, defaultURL string) (string, error) {
	tokenURL := strings.TrimSpace(cfg.TokenURL)
	if tokenURL == "" {
		tokenURL = defaultURL
	}
	tok, _, err := c.tokens.Get(
		ctx,
		tokenURL,
		resolveSecret(cfg.ClientID, cfg.ClientIDEnv),
		resolveSecret(cfg.ClientSecret, cfg.ClientSecretEnv),
	)
	if err != nil {
		return "", err
	}
	return tok, nil
}

func (c *TrackingClient) doReq(
	ctx context.Context,
	method, rawURL string,
	body []byte,
	headers map[string]string,
	dst any,
) error {
	var r io.Reader
	if len(body) > 0 {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, r)
	if err != nil {
		return fmt.Errorf("build tracking request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("execute tracking request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("carrier tracking HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, trackingMaxBody))
	if err != nil {
		return fmt.Errorf("read tracking response: %w", err)
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return fmt.Errorf("decode tracking json: %w", err)
	}
	return nil
}

func joinTrackLoc(city, cc string) string {
	city, cc = strings.TrimSpace(city), strings.TrimSpace(cc)
	if city != "" && cc != "" {
		return city + ", " + cc
	}
	if city != "" {
		return city
	}
	return cc
}

func formatUPSDateTime(d, t string) string {
	const (
		upsDateLen = 8
		upsTimeLen = 6
	)
	d, t = strings.TrimSpace(d), strings.TrimSpace(t)
	if len(d) == upsDateLen && len(t) >= upsTimeLen {
		return fmt.Sprintf("%s-%s-%sT%s:%s:%sZ", d[0:4], d[4:6], d[6:8], t[0:2], t[2:4], t[4:6])
	}
	return strings.TrimSpace(d + " " + t)
}
