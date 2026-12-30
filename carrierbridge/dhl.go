package carrierbridge

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// DHLProvider implements [CarrierProvider] against the native DHL Parcel/Express REST API.
type DHLProvider struct {
	client    *restClient
	accountNo string
}

// NewDHLProvider constructs a Mode B [DHLProvider].
func NewDHLProvider(opts NativeProviderOptions) *DHLProvider {
	return &DHLProvider{
		client:    newRESTClient(opts),
		accountNo: strings.TrimSpace(opts.AccountNo),
	}
}

type dhlOrderReq struct {
	AccountNumber string `json:"accountNumber"`
	Product       string `json:"product"`
	Reference     string `json:"refNo,omitempty"`
	Consignee     struct {
		Name       string `json:"name1"`
		Street     string `json:"addressStreet"`
		PostalCode string `json:"postalCode"`
		City       string `json:"city"`
		Country    string `json:"country"`
	} `json:"consignee"`
	WeightKG string `json:"weightKg"`
}

type dhlOrderResp struct {
	ShipmentNo string `json:"shipmentNo"`
	LabelB64   string `json:"labelB64"`
	Status     string `json:"status"`
}

// CreateLabel creates a DHL shipment and decodes the carrier-certified PDF label.
func (p *DHLProvider) CreateLabel(ctx context.Context, req LabelRequest) (LabelResponse, error) {
	payload := dhlOrderReq{
		AccountNumber: p.accountNo,
		Product:       req.ServiceType,
		Reference:     req.Reference,
		WeightKG:      req.GrossWeight.String(),
	}
	payload.Consignee.Name = req.RecipientName
	payload.Consignee.Street = req.Street
	payload.Consignee.PostalCode = req.Zip
	payload.Consignee.City = req.City
	payload.Consignee.Country = req.CountryISO

	var out dhlOrderResp
	if err := p.client.doJSON(ctx, http.MethodPost, "/orders", payload, &out); err != nil {
		return LabelResponse{}, fmt.Errorf("dhl create label: %w", err)
	}
	return buildLabelResponse(out.ShipmentNo, out.LabelB64, out.Status)
}

// ReprintLabel fetches an existing DHL label PDF by tracking number.
func (p *DHLProvider) ReprintLabel(ctx context.Context, req LabelRequest) (LabelResponse, error) {
	return p.GetStatus(ctx, req)
}

// CancelLabel cancels a DHL shipment by tracking number.
func (p *DHLProvider) CancelLabel(ctx context.Context, req LabelRequest) (LabelResponse, error) {
	path := "/orders?shipment=" + url.QueryEscape(strings.TrimSpace(req.TrackingNumber))
	var out dhlOrderResp
	if err := p.client.doJSON(ctx, http.MethodDelete, path, nil, &out); err != nil {
		return LabelResponse{}, fmt.Errorf("dhl cancel label: %w", err)
	}
	return LabelResponse{TrackingNumber: req.TrackingNumber, RawResponse: out.Status}, nil
}

// GetStatus retrieves current status and label PDF for a DHL shipment.
func (p *DHLProvider) GetStatus(ctx context.Context, req LabelRequest) (LabelResponse, error) {
	path := "/orders?shipment=" + url.QueryEscape(strings.TrimSpace(req.TrackingNumber))
	var out dhlOrderResp
	if err := p.client.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return LabelResponse{}, fmt.Errorf("dhl get status: %w", err)
	}
	return buildLabelResponse(out.ShipmentNo, out.LabelB64, out.Status)
}

// DailyClosing submits a DHL manifest closing request and returns the manifest PDF.
func (p *DHLProvider) DailyClosing(ctx context.Context, req ClosingRequest) (ClosingResponse, error) {
	return doDailyClosingREST(ctx, p.client, "DHL", "/manifests", jsonKeyAccountNumber, p.accountNo, req.Station, "manifestB64")
}
