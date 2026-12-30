package carrierbridge

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

// FedExProvider implements [CarrierProvider] against the native FedEx Ship REST API.
type FedExProvider struct {
	client    *restClient
	accountNo string
}

// NewFedExProvider constructs a Mode B [FedExProvider].
func NewFedExProvider(opts NativeProviderOptions) *FedExProvider {
	return &FedExProvider{
		client:    newRESTClient(opts),
		accountNo: strings.TrimSpace(opts.AccountNo),
	}
}

type fedexShipReq struct {
	AccountNumber string `json:"accountNumber"`
	ServiceType   string `json:"serviceType"`
	RecipientName string `json:"recipientName"`
	Street        string `json:"street"`
	PostalCode    string `json:"postalCode"`
	City          string `json:"city"`
	CountryCode   string `json:"countryCode"`
	WeightKG      string `json:"weightKg"`
	Reference     string `json:"reference,omitempty"`
}

type fedexShipResp struct {
	MasterTrackingNumber string `json:"masterTrackingNumber"`
	EncodedLabel         string `json:"encodedLabel"`
	Status               string `json:"status"`
}

// CreateLabel creates a FedEx shipment and decodes the returned PDF label.
//
//nolint:dupl // distinct carrier API (FedEx Ship v1) with same 9-field request shape as UPS.
func (p *FedExProvider) CreateLabel(ctx context.Context, req LabelRequest) (LabelResponse, error) {
	payload := fedexShipReq{
		AccountNumber: p.accountNo,
		ServiceType:   req.ServiceType,
		RecipientName: req.RecipientName,
		Street:        req.Street,
		PostalCode:    req.Zip,
		City:          req.City,
		CountryCode:   req.CountryISO,
		WeightKG:      req.GrossWeight.String(),
		Reference:     req.Reference,
	}
	var out fedexShipResp
	if err := p.client.doJSON(ctx, http.MethodPost, "/ship/v1/shipments", payload, &out); err != nil {
		return LabelResponse{}, fmt.Errorf("fedex create label: %w", err)
	}
	return buildLabelResponse(out.MasterTrackingNumber, out.EncodedLabel, out.Status)
}

// ReprintLabel retrieves status/label details for a FedEx shipment.
func (p *FedExProvider) ReprintLabel(ctx context.Context, req LabelRequest) (LabelResponse, error) {
	return p.GetStatus(ctx, req)
}

// CancelLabel cancels a FedEx shipment by tracking number.
func (p *FedExProvider) CancelLabel(ctx context.Context, req LabelRequest) (LabelResponse, error) {
	payload := map[string]string{
		jsonKeyAccountNumber: p.accountNo,
		"trackingNumber":     strings.TrimSpace(req.TrackingNumber),
	}
	var out fedexShipResp
	if err := p.client.doJSON(ctx, http.MethodPut, "/ship/v1/shipments/cancel", payload, &out); err != nil {
		return LabelResponse{}, fmt.Errorf("fedex cancel label: %w", err)
	}
	return LabelResponse{TrackingNumber: req.TrackingNumber, RawResponse: out.Status}, nil
}

// GetStatus queries FedEx tracking status for a tracking number.
func (p *FedExProvider) GetStatus(ctx context.Context, req LabelRequest) (LabelResponse, error) {
	payload := map[string]string{
		"trackingNumber": strings.TrimSpace(req.TrackingNumber),
	}
	var out fedexShipResp
	if err := p.client.doJSON(ctx, http.MethodPost, "/track/v1/trackingnumbers", payload, &out); err != nil {
		return LabelResponse{}, fmt.Errorf("fedex get status: %w", err)
	}
	return buildLabelResponse(out.MasterTrackingNumber, out.EncodedLabel, out.Status)
}

// DailyClosing submits a FedEx end-of-day closing request and decodes the manifest PDF.
func (p *FedExProvider) DailyClosing(ctx context.Context, req ClosingRequest) (ClosingResponse, error) {
	return doDailyClosingREST(ctx, p.client, "FEDEX", "/ship/v1/endofday", jsonKeyAccountNumber, p.accountNo, req.Station, "encodedManifest")
}
