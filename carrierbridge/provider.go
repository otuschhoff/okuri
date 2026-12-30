// Package carrierbridge implements okuri's carrier label and daily-closing
// integration layer, supporting Mode A (SOAP 1.1 workflow-executor adapter)
// and Mode B (native carrier REST providers) behind a single bounded worker queue.
package carrierbridge

import (
	"context"
	"time"

	"github.com/otuschhoff/okuri/domain"
)

// Error is a constant sentinel error type compatible with gochecknoglobals.
type Error string

// Error implements the error interface.
func (e Error) Error() string {
	return string(e)
}

const (
	// ErrQueueFull indicates the bounded carrier worker queue rejected a job due to backpressure.
	ErrQueueFull Error = "carrier bridge queue is full"
	// ErrShuttingDown indicates the carrier worker queue is draining and no longer accepts jobs.
	ErrShuttingDown Error = "carrier bridge is shutting down"
	// ErrInvalidCarrier indicates an unrecognized or unconfigured carrier code.
	ErrInvalidCarrier Error = "invalid or unconfigured carrier"
	// ErrSOAPFault indicates the remote SOAP workflow executor returned a fault or HTTP error.
	ErrSOAPFault Error = "carrier soap endpoint fault"
	// ErrPathEscape indicates a requested PDF path attempted to escape the configured root directory.
	ErrPathEscape Error = "pdf path outside configured root"
	// ErrUnsupportedCommand indicates an unsupported carrier command was requested.
	ErrUnsupportedCommand Error = "unsupported carrier command"
)

// Mode A SOAP workflow-executor command constants.
const (
	CmdLabelStore            = "Label:Store"
	CmdLabelRetry            = "Label:Retry"
	CmdLabelReprint          = "Label:Reprint"
	CmdLabelStatus           = "Label:Status"
	CmdLabelStorno           = "Label:Storno"
	CmdDailyClosingFlag      = "DailyClosing:Flag"
	CmdDailyClosingFull      = "DailyClosing:Full"
	CmdDailyClosingEdiStatus = "DailyClosing:EdiStatus"
)

// Job event status constants published to [EventSink].
const (
	EventStatusQueued    = "queued"
	EventStatusRunning   = "running"
	EventStatusSucceeded = "succeeded"
	EventStatusFailed    = "failed"
)

// LabelRequest carries the consignment and parcel parameters needed to create, reprint,
// query, or cancel a carrier shipping label.
type LabelRequest struct {
	JobID          string         `json:"job_id"`
	ConsignmentID  int            `json:"consignment_id"`
	PackingGUID    string         `json:"packing_guid"`
	Carrier        string         `json:"carrier"`
	Station        string         `json:"station"`
	ServiceType    string         `json:"service_type,omitempty"`
	RecipientName  string         `json:"recipient_name"`
	Street         string         `json:"street"`
	Zip            string         `json:"zip"`
	City           string         `json:"city"`
	CountryISO     string         `json:"country_iso"`
	GrossWeight    domain.Decimal `json:"gross_weight"`
	TrackingNumber string         `json:"tracking_number,omitempty"`
	Reference      string         `json:"reference,omitempty"`
}

// LabelResponse holds the carrier tracking identifier and optional PDF label payload or path.
type LabelResponse struct {
	TrackingNumber string `json:"tracking_number"`
	NVE            string `json:"nve,omitempty"`
	LabelPDFPath   string `json:"label_pdf_path,omitempty"`
	LabelPDF       []byte `json:"-"`
	RawResponse    string `json:"raw_response,omitempty"`
}

// ClosingRequest carries parameters for a carrier end-of-day closing run.
type ClosingRequest struct {
	JobID   string `json:"job_id"`
	Carrier string `json:"carrier"`
	Station string `json:"station"`
	Full    bool   `json:"full"`
}

// ClosingResponse holds the outcome and manifest PDF path/bytes for a daily closing run.
type ClosingResponse struct {
	Carrier         string `json:"carrier"`
	Station         string `json:"station"`
	ManifestPDFPath string `json:"manifest_pdf_path,omitempty"`
	ManifestPDF     []byte `json:"-"`
	RawResponse     string `json:"raw_response,omitempty"`
}

// CarrierEvent is emitted to [EventSink] as queued carrier jobs progress.
type CarrierEvent struct {
	JobID          string    `json:"job_id"`
	Command        string    `json:"command"`
	Carrier        string    `json:"carrier"`
	ConsignmentID  int       `json:"consignment_id,omitempty"`
	Status         string    `json:"status"`
	TrackingNumber string    `json:"tracking_number,omitempty"`
	Error          string    `json:"error,omitempty"`
	Timestamp      time.Time `json:"timestamp"`
}

// CarrierProvider abstracts Mode A (SOAP 1.1) and Mode B (native REST) carrier backends.
type CarrierProvider interface {
	CreateLabel(ctx context.Context, req LabelRequest) (LabelResponse, error)
	ReprintLabel(ctx context.Context, req LabelRequest) (LabelResponse, error)
	CancelLabel(ctx context.Context, req LabelRequest) (LabelResponse, error)
	GetStatus(ctx context.Context, req LabelRequest) (LabelResponse, error)
	DailyClosing(ctx context.Context, req ClosingRequest) (ClosingResponse, error)
}

// EventSink receives asynchronous [CarrierEvent] updates without coupling carrierbridge to web/SSE.
type EventSink interface {
	Publish(ev CarrierEvent)
}
