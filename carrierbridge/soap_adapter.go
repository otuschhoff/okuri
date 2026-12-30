package carrierbridge

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	defaultSOAPTimeout   = 30 * time.Second
	defaultSOAPNamespace = "urn:okuri:carrier-executor"
	maxSOAPResponseBytes = 4 << 20  // 4 MiB cap
	maxPDFReadBytes      = 16 << 20 // 16 MiB cap
	archiveDirPerm       = 0o750
	archiveFilePerm      = 0o600
	archiveTimeFormat    = "20060102-150405.000"
)

// SOAPAdapterOptions configures [NewSOAPAdapter].
type SOAPAdapterOptions struct {
	Endpoint   string
	Namespace  string
	ArchiveDir string
	PDFRootDir string
	HTTPClient *http.Client
	Now        func() time.Time
}

// SOAPAdapter implements [CarrierProvider] against a Mode A SOAP 1.1 workflow-executor
// endpoint, with optional atomic OUTG/RESP XML archiving and [os.Root]-confined PDF pickup.
type SOAPAdapter struct {
	endpoint   string
	namespace  string
	archiveDir string
	pdfRootDir string
	httpClient *http.Client
	now        func() time.Time
}

// NewSOAPAdapter constructs a Mode A [SOAPAdapter].
func NewSOAPAdapter(opts SOAPAdapterOptions) *SOAPAdapter {
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{
			Timeout: defaultSOAPTimeout,
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
			},
		}
	}
	ns := strings.TrimSpace(opts.Namespace)
	if ns == "" {
		ns = defaultSOAPNamespace
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &SOAPAdapter{
		endpoint:   strings.TrimSpace(opts.Endpoint),
		namespace:  ns,
		archiveDir: strings.TrimSpace(opts.ArchiveDir),
		pdfRootDir: strings.TrimSpace(opts.PDFRootDir),
		httpClient: client,
		now:        nowFn,
	}
}

type workItemXML struct {
	XMLName        xml.Name `xml:"WorkItem"`
	ConsignmentID  int      `xml:"ConsignmentID,omitempty"`
	PackingGUID    string   `xml:"PackingGUID,omitempty"`
	Carrier        string   `xml:"Carrier"`
	Station        string   `xml:"Station,omitempty"`
	ServiceType    string   `xml:"ServiceType,omitempty"`
	RecipientName  string   `xml:"RecipientName,omitempty"`
	Street         string   `xml:"Street,omitempty"`
	Zip            string   `xml:"Zip,omitempty"`
	City           string   `xml:"City,omitempty"`
	CountryISO     string   `xml:"CountryISO,omitempty"`
	GrossWeight    string   `xml:"GrossWeight,omitempty"`
	TrackingNumber string   `xml:"TrackingNumber,omitempty"`
	Reference      string   `xml:"Reference,omitempty"`
}

type workItemResponseXML struct {
	XMLName        xml.Name `xml:"WorkItem"`
	TrackingNumber string   `xml:"TrackingNumber"`
	NVE            string   `xml:"NVE"`
	LabelPDFPath   string   `xml:"LabelPDFPath"`
	ManifestPath   string   `xml:"ManifestPDFPath"`
	ErrorMessage   string   `xml:"ErrorMessage"`
}

type soapEnvelopeReq struct {
	XMLName xml.Name    `xml:"soapenv:Envelope"`
	SoapNS  string      `xml:"xmlns:soapenv,attr"`
	Body    soapBodyReq `xml:"soapenv:Body"`
}

type soapBodyReq struct {
	Execute soapExecuteReq
}

type soapExecuteReq struct {
	XMLName            xml.Name `xml:"Execute"`
	Xmlns              string   `xml:"xmlns,attr"`
	Command            string   `xml:"command"`
	SerializedWorkItem string   `xml:"serializedWorkItem"`
}

type soapEnvelopeResp struct {
	Body soapBodyResp `xml:"Body"`
}

type soapBodyResp struct {
	Fault           *soapFault       `xml:"Fault"`
	ExecuteResponse *soapExecuteResp `xml:"ExecuteResponse"`
}

type soapFault struct {
	Code   string `xml:"faultcode"`
	String string `xml:"faultstring"`
}

type soapExecuteResp struct {
	Items []string `xml:"ExecuteResult>string"`
}

// CreateLabel invokes CmdLabelStore on the Mode A SOAP executor.
func (a *SOAPAdapter) CreateLabel(ctx context.Context, req LabelRequest) (LabelResponse, error) {
	return a.execLabelCommand(ctx, CmdLabelStore, req)
}

// ReprintLabel invokes CmdLabelReprint on the Mode A SOAP executor.
func (a *SOAPAdapter) ReprintLabel(ctx context.Context, req LabelRequest) (LabelResponse, error) {
	return a.execLabelCommand(ctx, CmdLabelReprint, req)
}

// CancelLabel invokes CmdLabelStorno on the Mode A SOAP executor.
func (a *SOAPAdapter) CancelLabel(ctx context.Context, req LabelRequest) (LabelResponse, error) {
	return a.execLabelCommand(ctx, CmdLabelStorno, req)
}

// GetStatus invokes CmdLabelStatus on the Mode A SOAP executor.
func (a *SOAPAdapter) GetStatus(ctx context.Context, req LabelRequest) (LabelResponse, error) {
	return a.execLabelCommand(ctx, CmdLabelStatus, req)
}

// DailyClosing invokes CmdDailyClosingFull (or CmdDailyClosingFlag) on the Mode A SOAP executor.
func (a *SOAPAdapter) DailyClosing(ctx context.Context, req ClosingRequest) (ClosingResponse, error) {
	cmd := CmdDailyClosingFlag
	if req.Full {
		cmd = CmdDailyClosingFull
	}
	payload, err := xml.Marshal(workItemXML{
		Carrier: req.Carrier,
		Station: req.Station,
	})
	if err != nil {
		return ClosingResponse{}, fmt.Errorf("marshal closing workitem: %w", err)
	}
	items, err := a.Execute(ctx, cmd, string(payload), req.JobID)
	if err != nil {
		return ClosingResponse{}, err
	}
	resp := ClosingResponse{Carrier: req.Carrier, Station: req.Station}
	if len(items) > 0 {
		resp.RawResponse = items[0]
		var parsed workItemResponseXML
		if uErr := xml.Unmarshal([]byte(items[0]), &parsed); uErr == nil {
			if parsed.ErrorMessage != "" {
				return ClosingResponse{}, fmt.Errorf("%w: %s", ErrSOAPFault, parsed.ErrorMessage)
			}
			resp.ManifestPDFPath = parsed.ManifestPath
		}
	}
	return resp, nil
}

func (a *SOAPAdapter) execLabelCommand(ctx context.Context, cmd string, req LabelRequest) (LabelResponse, error) {
	payload, err := xml.Marshal(workItemXML{
		ConsignmentID:  req.ConsignmentID,
		PackingGUID:    req.PackingGUID,
		Carrier:        req.Carrier,
		Station:        req.Station,
		ServiceType:    req.ServiceType,
		RecipientName:  req.RecipientName,
		Street:         req.Street,
		Zip:            req.Zip,
		City:           req.City,
		CountryISO:     req.CountryISO,
		GrossWeight:    req.GrossWeight.String(),
		TrackingNumber: req.TrackingNumber,
		Reference:      req.Reference,
	})
	if err != nil {
		return LabelResponse{}, fmt.Errorf("marshal label workitem: %w", err)
	}
	items, err := a.Execute(ctx, cmd, string(payload), req.JobID)
	if err != nil {
		return LabelResponse{}, err
	}
	var out LabelResponse
	if len(items) > 0 {
		out.RawResponse = items[0]
		var parsed workItemResponseXML
		if uErr := xml.Unmarshal([]byte(items[0]), &parsed); uErr == nil {
			if parsed.ErrorMessage != "" {
				return LabelResponse{}, fmt.Errorf("%w: %s", ErrSOAPFault, parsed.ErrorMessage)
			}
			out.TrackingNumber = parsed.TrackingNumber
			out.NVE = parsed.NVE
			out.LabelPDFPath = parsed.LabelPDFPath
		}
	}
	return out, nil
}

// Execute sends a raw SOAP 1.1 Execute(command, serializedWorkItem) call and optionally archives OUTG/RESP XML.
func (a *SOAPAdapter) Execute(ctx context.Context, command, serializedWorkItem, correlationID string) ([]string, error) {
	env := soapEnvelopeReq{
		SoapNS: "http://schemas.xmlsoap.org/soap/envelope/",
		Body: soapBodyReq{
			Execute: soapExecuteReq{
				Xmlns:              a.namespace,
				Command:            command,
				SerializedWorkItem: serializedWorkItem,
			},
		},
	}
	reqBody, err := xml.Marshal(env)
	if err != nil {
		return nil, fmt.Errorf("marshal soap envelope: %w", err)
	}

	if a.archiveDir != "" {
		if archErr := a.writeArchiveAtomic(command, correlationID, "OUTG", []byte(serializedWorkItem)); archErr != nil {
			return nil, archErr
		}
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.endpoint, bytes.NewReader(reqBody))
	if err != nil {
		return nil, fmt.Errorf("build soap request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "text/xml; charset=utf-8")
	httpReq.Header.Set("SOAPAction", `"`+strings.TrimRight(a.namespace, "/")+`/Executor/Execute"`)

	resp, err := a.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("soap execute %s: %w", command, err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxSOAPResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("read soap response: %w", err)
	}
	if a.archiveDir != "" {
		_ = a.writeArchiveAtomic(command, correlationID, "RESP", respBytes)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: http status %d", ErrSOAPFault, resp.StatusCode)
	}

	var parsed soapEnvelopeResp
	if err := xml.Unmarshal(respBytes, &parsed); err != nil {
		return nil, fmt.Errorf("%w: decode soap response: %w", ErrSOAPFault, err)
	}
	if parsed.Body.Fault != nil {
		return nil, fmt.Errorf("%w: %s (%s)", ErrSOAPFault, parsed.Body.Fault.String, parsed.Body.Fault.Code)
	}
	if parsed.Body.ExecuteResponse == nil {
		return nil, fmt.Errorf("%w: missing ExecuteResponse element", ErrSOAPFault)
	}
	return parsed.Body.ExecuteResponse.Items, nil
}

// ReadPDF safely reads a generated carrier label or manifest PDF relative to PDFRootDir using [os.Root],
// blocking path-traversal escapes, symlinks leaving the root, and non-PDF extensions.
func (a *SOAPAdapter) ReadPDF(relPath string) ([]byte, error) {
	if a.pdfRootDir == "" {
		return nil, fmt.Errorf("%w: pdf root directory not configured", ErrPathEscape)
	}
	cleaned := filepath.Clean(strings.TrimSpace(relPath))
	if cleaned == "" || cleaned == "." || filepath.IsAbs(cleaned) || strings.HasPrefix(cleaned, "..") {
		return nil, fmt.Errorf("%w: %q", ErrPathEscape, relPath)
	}
	if !strings.EqualFold(filepath.Ext(cleaned), ".pdf") {
		return nil, fmt.Errorf("%w: only .pdf files may be read (%q)", ErrPathEscape, relPath)
	}

	root, err := os.OpenRoot(a.pdfRootDir)
	if err != nil {
		return nil, fmt.Errorf("open pdf root: %w", err)
	}
	defer func() { _ = root.Close() }()

	f, err := root.Open(filepath.ToSlash(cleaned))
	if err != nil {
		return nil, fmt.Errorf("%w: open %q: %w", ErrPathEscape, relPath, err)
	}
	defer func() { _ = f.Close() }()

	data, err := io.ReadAll(io.LimitReader(f, maxPDFReadBytes))
	if err != nil {
		return nil, fmt.Errorf("read pdf %q: %w", relPath, err)
	}
	return data, nil
}

func (a *SOAPAdapter) writeArchiveAtomic(command, corrID, suffix string, content []byte) error {
	if err := os.MkdirAll(a.archiveDir, archiveDirPerm); err != nil {
		return fmt.Errorf("create archive dir: %w", err)
	}
	safeCmd := strings.NewReplacer(":", "-", "/", "-", "\\", "-", " ", "_").Replace(command)
	safeCorr := strings.NewReplacer(":", "-", "/", "-", "\\", "-", " ", "_", "..", "").Replace(strings.TrimSpace(corrID))
	if safeCorr == "" {
		safeCorr = "nocorr"
	}
	ts := a.now().UTC().Format(archiveTimeFormat)
	finalName := fmt.Sprintf("%s-%s-%s-%s.xml", ts, safeCmd, safeCorr, suffix)
	finalPath := filepath.Join(a.archiveDir, finalName)

	tmp, err := os.CreateTemp(a.archiveDir, ".okuri-arch-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp archive: %w", err)
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("write temp archive: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("close temp archive: %w", err)
	}
	if err := os.Chmod(tmpPath, archiveFilePerm); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("chmod temp archive: %w", err)
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("rename temp archive: %w", err)
	}
	return nil
}
