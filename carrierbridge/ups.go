package carrierbridge

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// UPSProvider implements [CarrierProvider] against the native UPS Shipping REST API.
type UPSProvider struct {
	client    *restClient
	accountNo string
}

// NewUPSProvider constructs a Mode B [UPSProvider].
func NewUPSProvider(opts NativeProviderOptions) *UPSProvider {
	return &UPSProvider{
		client:    newRESTClient(opts),
		accountNo: strings.TrimSpace(opts.AccountNo),
	}
}

type upsShipReq struct {
	ShipperNumber string `json:"shipperNumber"`
	ServiceCode   string `json:"serviceCode"`
	RecipientName string `json:"recipientName"`
	AddressLine   string `json:"addressLine"`
	PostalCode    string `json:"postalCode"`
	City          string `json:"city"`
	CountryCode   string `json:"countryCode"`
	WeightKG      string `json:"weightKg"`
	Reference     string `json:"reference,omitempty"`
}

type upsShipResp struct {
	TrackingNumber string `json:"trackingNumber"`
	GraphicImage   string `json:"graphicImage"`
	Status         string `json:"status"`
}

// CreateLabel creates a UPS shipment and decodes the returned PDF label.
//
//nolint:dupl // distinct carrier API (UPS v2403) with same 9-field request shape as FedEx.
func (p *UPSProvider) CreateLabel(ctx context.Context, req LabelRequest) (LabelResponse, error) {
	payload := upsShipReq{
		ShipperNumber: p.accountNo,
		ServiceCode:   req.ServiceType,
		RecipientName: req.RecipientName,
		AddressLine:   req.Street,
		PostalCode:    req.Zip,
		City:          req.City,
		CountryCode:   req.CountryISO,
		WeightKG:      req.GrossWeight.String(),
		Reference:     req.Reference,
	}
	var out upsShipResp
	if err := p.client.doJSON(ctx, http.MethodPost, "/api/shipments/v2403/ship", payload, &out); err != nil {
		return LabelResponse{}, fmt.Errorf("ups create label: %w", err)
	}
	return buildLabelResponse(out.TrackingNumber, out.GraphicImage, out.Status)
}

// ReprintLabel retrieves status/label details for a UPS shipment.
func (p *UPSProvider) ReprintLabel(ctx context.Context, req LabelRequest) (LabelResponse, error) {
	return p.GetStatus(ctx, req)
}

// CancelLabel voids a UPS shipment by tracking number.
func (p *UPSProvider) CancelLabel(ctx context.Context, req LabelRequest) (LabelResponse, error) {
	path := "/api/shipments/v2403/cancel/" + url.PathEscape(strings.TrimSpace(req.TrackingNumber))
	var out upsShipResp
	if err := p.client.doJSON(ctx, http.MethodDelete, path, nil, &out); err != nil {
		return LabelResponse{}, fmt.Errorf("ups cancel label: %w", err)
	}
	return LabelResponse{TrackingNumber: req.TrackingNumber, RawResponse: out.Status}, nil
}

// GetStatus retrieves UPS tracking details for a shipment.
func (p *UPSProvider) GetStatus(ctx context.Context, req LabelRequest) (LabelResponse, error) {
	path := "/api/track/v1/details/" + url.PathEscape(strings.TrimSpace(req.TrackingNumber))
	var out upsShipResp
	if err := p.client.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return LabelResponse{}, fmt.Errorf("ups get status: %w", err)
	}
	return buildLabelResponse(out.TrackingNumber, out.GraphicImage, out.Status)
}

// DailyClosing submits a UPS manifest closing request and decodes the manifest PDF.
func (p *UPSProvider) DailyClosing(ctx context.Context, req ClosingRequest) (ClosingResponse, error) {
	return doDailyClosingREST(ctx, p.client, "UPS", "/api/shipments/v2403/manifest", "shipperNumber", p.accountNo, req.Station, "manifestPdf")
}
