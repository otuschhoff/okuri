package reports

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

const (
	defaultIPPTimeout   = 15 * time.Second
	maxIPPResponseBytes = 1 << 20 // 1 MiB cap
	ippHeaderReserve    = 256
	maxIPPURILen        = 1023 // RFC 8011 uri syntax max length
	maxIPPNameLen       = 255  // RFC 8011 nameWithoutLanguage max length

	ippVersionMajor  byte   = 1
	ippVersionMinor  byte   = 1
	ippOpPrintJob    uint16 = 0x0002
	ippStatusMaxOK   uint16 = 0x00ff
	ippMinRespHeader        = 8

	ippTagOpAttrs      byte = 0x01
	ippTagEndOfAttrs   byte = 0x03
	ippTagNameWithoutL byte = 0x42
	ippTagURI          byte = 0x45
	ippTagCharset      byte = 0x47
	ippTagNaturalLang  byte = 0x48
	ippTagMimeMedia    byte = 0x49
)

// IPPClient submits PDF print jobs to RFC 8011 IPP/CUPS printers over HTTP/HTTPS
// in pure Go with explicit context timeouts and TLS 1.2+ enforcement.
type IPPClient struct {
	httpClient *http.Client
	reqID      atomic.Uint32
}

// NewIPPClient constructs an [IPPClient] with a bounded, TLS 1.2+ HTTP client.
func NewIPPClient(httpClient *http.Client) *IPPClient {
	if httpClient == nil {
		httpClient = &http.Client{
			Timeout: defaultIPPTimeout,
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
			},
		}
	}
	return &IPPClient{httpClient: httpClient}
}

// PrintPDF submits pdfData to printerURL using an IPP v1.1 Print-Job (0x0002) request.
// Returns the IPP status code on success (0x0000..0x00FF) or an error wrapping [ErrIPPFailed].
func (c *IPPClient) PrintPDF(
	ctx context.Context,
	printerURL string,
	jobName string,
	requestingUser string,
	pdfData []byte,
) (uint16, error) {
	if c == nil || c.httpClient == nil {
		return 0, fmt.Errorf("%w: ipp client is not initialized", ErrIPPFailed)
	}
	if ctx == nil {
		return 0, fmt.Errorf("%w: context is nil", ErrIPPFailed)
	}
	target, httpURL, err := validateAndNormalizeIPPURL(printerURL)
	if err != nil {
		return 0, err
	}
	if len(pdfData) == 0 {
		return 0, fmt.Errorf("%w: pdf payload is empty", ErrIPPFailed)
	}
	jobName = strings.TrimSpace(jobName)
	if jobName == "" {
		jobName = "okuri-document"
	}
	requestingUser = strings.TrimSpace(requestingUser)
	if requestingUser == "" {
		requestingUser = "okuri"
	}
	if len(jobName) > maxIPPNameLen || len(requestingUser) > maxIPPNameLen {
		return 0, fmt.Errorf("%w: job name and requesting user must not exceed %d bytes", ErrIPPFailed, maxIPPNameLen)
	}

	reqID := c.reqID.Add(1)
	body := encodeIPPPrintJob(reqID, target, requestingUser, jobName, pdfData)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, httpURL, bytes.NewReader(body))
	if err != nil {
		return 0, fmt.Errorf("%w: build request: %w", ErrIPPFailed, err)
	}
	req.Header.Set("Content-Type", "application/ipp")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("%w: http post: %w", ErrIPPFailed, err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxIPPResponseBytes))
	if err != nil {
		return 0, fmt.Errorf("%w: read response: %w", ErrIPPFailed, err)
	}
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("%w: http status %d", ErrIPPFailed, resp.StatusCode)
	}
	if len(respBytes) < ippMinRespHeader {
		return 0, fmt.Errorf("%w: truncated ipp response (%d bytes)", ErrIPPFailed, len(respBytes))
	}
	if respReqID := binary.BigEndian.Uint32(respBytes[4:8]); respReqID != reqID {
		return 0, fmt.Errorf("%w: response request-id mismatch (got %d, want %d)", ErrIPPFailed, respReqID, reqID)
	}
	statusCode := binary.BigEndian.Uint16(respBytes[2:4])
	if statusCode > ippStatusMaxOK {
		return statusCode, fmt.Errorf("%w: ipp status 0x%04x", ErrIPPFailed, statusCode)
	}
	return statusCode, nil
}

func validateAndNormalizeIPPURL(raw string) (string, string, error) {
	target := strings.TrimSpace(raw)
	if target == "" {
		return "", "", fmt.Errorf("%w: printer URL is required", ErrIPPFailed)
	}
	if len(target) > maxIPPURILen {
		return "", "", fmt.Errorf("%w: printer URL exceeds %d bytes", ErrIPPFailed, maxIPPURILen)
	}
	parsed, err := url.Parse(target)
	if err != nil || parsed.Host == "" {
		return "", "", fmt.Errorf("%w: invalid printer URL %q", ErrIPPFailed, target)
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https":
		return target, target, nil
	case "ipp":
		parsed.Scheme = "http"
		return target, parsed.String(), nil
	case "ipps":
		parsed.Scheme = "https"
		return target, parsed.String(), nil
	default:
		return "", "", fmt.Errorf("%w: unsupported printer URL scheme %q", ErrIPPFailed, parsed.Scheme)
	}
}

func encodeIPPPrintJob(reqID uint32, printerURI, user, jobName string, pdfData []byte) []byte {
	var buf bytes.Buffer
	buf.Grow(len(pdfData) + ippHeaderReserve)

	buf.WriteByte(ippVersionMajor)
	buf.WriteByte(ippVersionMinor)
	var u16 [2]byte
	binary.BigEndian.PutUint16(u16[:], ippOpPrintJob)
	buf.Write(u16[:])
	var u32 [4]byte
	binary.BigEndian.PutUint32(u32[:], reqID)
	buf.Write(u32[:])

	buf.WriteByte(ippTagOpAttrs)
	writeIPPAttr(&buf, ippTagCharset, "attributes-charset", "utf-8")
	writeIPPAttr(&buf, ippTagNaturalLang, "attributes-natural-language", "en")
	writeIPPAttr(&buf, ippTagURI, "printer-uri", printerURI)
	writeIPPAttr(&buf, ippTagNameWithoutL, "requesting-user-name", user)
	writeIPPAttr(&buf, ippTagNameWithoutL, "job-name", jobName)
	writeIPPAttr(&buf, ippTagMimeMedia, "document-format", "application/pdf")
	buf.WriteByte(ippTagEndOfAttrs)
	buf.Write(pdfData)

	return buf.Bytes()
}

func writeIPPAttr(buf *bytes.Buffer, tag byte, name, value string) {
	buf.WriteByte(tag)
	var nLen [2]byte
	binary.BigEndian.PutUint16(nLen[:], uint16(len(name))) //nolint:gosec // G115: static short IPP attribute names
	buf.Write(nLen[:])
	buf.WriteString(name)
	var vLen [2]byte
	binary.BigEndian.PutUint16(vLen[:], uint16(len(value))) //nolint:gosec // G115: short IPP attribute values
	buf.Write(vLen[:])
	buf.WriteString(value)
}
