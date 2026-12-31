// Package telemetry provides optional InfluxDB v2 Line Protocol observability
// for pushing runtime, database, and background-job metrics to a target service.
package telemetry

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/jobs"
)

const (
	defaultInfluxTimeout    = 10 * time.Second
	maxInfluxErrorBodyBytes = 4096
	influxHealthProbeLimit  = 3 * time.Second
	influxTagHost           = "host"
)

// ErrInfluxWrite indicates an InfluxDB v2 write request failed.
var ErrInfluxWrite = errors.New("influxdb write failed")

// Point represents a single InfluxDB v2 Line Protocol data point.
type Point struct {
	Measurement string
	Tags        map[string]string
	Fields      map[string]any
	Timestamp   time.Time
}

// InfluxSender pushes Line Protocol batches to an InfluxDB v2 /api/v2/write endpoint.
type InfluxSender struct {
	writeURL   string
	token      string
	httpClient *http.Client
}

// NewInfluxSender constructs an [InfluxSender] from cfg and token.
func NewInfluxSender(cfg config.InfluxDBConfig, token string, httpClient *http.Client) (*InfluxSender, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
	if base == "" || strings.TrimSpace(cfg.Org) == "" || strings.TrimSpace(cfg.Bucket) == "" {
		return nil, fmt.Errorf("%w: url, org, and bucket are required", ErrInfluxWrite)
	}
	u, err := url.Parse(base + "/api/v2/write")
	if err != nil {
		return nil, fmt.Errorf("%w: parse url: %w", ErrInfluxWrite, err)
	}
	q := u.Query()
	q.Set("org", strings.TrimSpace(cfg.Org))
	q.Set("bucket", strings.TrimSpace(cfg.Bucket))
	q.Set("precision", "ns")
	u.RawQuery = q.Encode()

	client := httpClient
	if client == nil {
		timeout := cfg.Timeout
		if timeout <= 0 {
			timeout = defaultInfluxTimeout
		}
		client = &http.Client{
			Timeout: timeout,
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{
					MinVersion:         tls.VersionTLS12,
					InsecureSkipVerify: cfg.InsecureSkipVerify, //nolint:gosec // G402: gated by config.Server.DevMode=true
				},
			},
		}
	}
	return &InfluxSender{
		writeURL:   u.String(),
		token:      strings.TrimSpace(token),
		httpClient: client,
	}, nil
}

// Push encodes points as InfluxDB v2 Line Protocol and writes them via HTTP POST.
func (s *InfluxSender) Push(ctx context.Context, points []Point) error {
	if s == nil || len(points) == 0 {
		return nil
	}
	if ctx == nil {
		return fmt.Errorf("%w: context is nil", ErrInfluxWrite)
	}
	body := EncodeLineProtocol(points)
	if len(body) == 0 {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.writeURL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%w: build request: %w", ErrInfluxWrite, err)
	}
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	if s.token != "" {
		req.Header.Set("Authorization", "Token "+s.token)
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("%w: post: %w", ErrInfluxWrite, err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxInfluxErrorBodyBytes))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("%w: http status %d", ErrInfluxWrite, resp.StatusCode)
	}
	return nil
}

// NewInfluxJob returns a scheduled [jobs.Job] that periodically collects runtime,
// database health, and scheduler metrics and pushes them to sender.
func NewInfluxJob(
	sender *InfluxSender,
	prefix string,
	host string,
	interval time.Duration,
	primaryDB *db.Handle,
	sched *jobs.Scheduler,
) jobs.Job {
	if strings.TrimSpace(prefix) == "" {
		prefix = "okuri"
	}
	if strings.TrimSpace(host) == "" {
		host = "unknown"
	}
	return jobs.Job{
		Name:     "influxdb-metrics-push",
		Interval: interval,
		Fn: func(ctx context.Context) error {
			now := time.Now().UTC()
			var mem runtime.MemStats
			runtime.ReadMemStats(&mem)

			points := []Point{
				{
					Measurement: prefix + "_runtime",
					Tags:        map[string]string{influxTagHost: host},
					Fields: map[string]any{
						"goroutines":     runtime.NumGoroutine(),
						"heap_alloc_b":   int64(mem.HeapAlloc),    //nolint:gosec // G115: heap alloc fits signed int64
						"heap_inuse_b":   int64(mem.HeapInuse),    //nolint:gosec // G115: heap inuse fits signed int64
						"gc_pause_total": int64(mem.PauseTotalNs), //nolint:gosec // G115: gc pause fits signed int64
					},
					Timestamp: now,
				},
			}

			if primaryDB != nil {
				st := db.Ping(ctx, primaryDB, influxHealthProbeLimit)
				healthy := 0
				if st.Healthy {
					healthy = 1
				}
				points = append(points, Point{
					Measurement: prefix + "_db",
					Tags:        map[string]string{influxTagHost: host, "dialect": string(st.Dialect)},
					Fields: map[string]any{
						"healthy":    healthy,
						"latency_us": st.Latency.Microseconds(),
					},
					Timestamp: now,
				})
			}

			if sched != nil {
				for _, js := range sched.Status() {
					points = append(points, Point{
						Measurement: prefix + "_job",
						Tags:        map[string]string{influxTagHost: host, "job": js.Name},
						Fields: map[string]any{
							"runs":   js.RunCount,
							"panics": js.PanicCount,
						},
						Timestamp: now,
					})
				}
			}

			return sender.Push(ctx, points)
		},
	}
}

// EncodeLineProtocol formats points into InfluxDB v2 Line Protocol bytes.
func EncodeLineProtocol(points []Point) []byte {
	var buf bytes.Buffer
	for _, p := range points {
		encodePoint(&buf, p)
	}
	return buf.Bytes()
}

func encodePoint(buf *bytes.Buffer, p Point) {
	if strings.TrimSpace(p.Measurement) == "" || len(p.Fields) == 0 {
		return
	}
	buf.WriteString(escapeMeasurement(p.Measurement))
	writeSortedTags(buf, p.Tags)
	buf.WriteByte(' ')
	writeSortedFields(buf, p.Fields)
	if !p.Timestamp.IsZero() {
		buf.WriteByte(' ')
		buf.WriteString(strconv.FormatInt(p.Timestamp.UTC().UnixNano(), 10))
	}
	buf.WriteByte('\n')
}

func writeSortedTags(buf *bytes.Buffer, tags map[string]string) {
	if len(tags) == 0 {
		return
	}
	keys := make([]string, 0, len(tags))
	for k := range tags {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if tags[k] == "" {
			continue
		}
		buf.WriteByte(',')
		buf.WriteString(escapeTag(k))
		buf.WriteByte('=')
		buf.WriteString(escapeTag(tags[k]))
	}
}

func writeSortedFields(buf *bytes.Buffer, fields map[string]any) {
	fkeys := make([]string, 0, len(fields))
	for k := range fields {
		fkeys = append(fkeys, k)
	}
	sort.Strings(fkeys)
	first := true
	for _, k := range fkeys {
		formatted, ok := formatFieldValue(fields[k])
		if !ok {
			continue
		}
		if !first {
			buf.WriteByte(',')
		}
		first = false
		buf.WriteString(escapeTag(k))
		buf.WriteByte('=')
		buf.WriteString(formatted)
	}
}

func escapeMeasurement(s string) string {
	r := strings.NewReplacer(",", `\,`, " ", `\ `, "\n", "", "\r", "")
	return r.Replace(s)
}

func escapeTag(s string) string {
	r := strings.NewReplacer(",", `\,`, "=", `\=`, " ", `\ `, "\n", "", "\r", "")
	return r.Replace(s)
}

func formatFieldValue(v any) (string, bool) {
	switch val := v.(type) {
	case int:
		return strconv.Itoa(val) + "i", true
	case int64:
		return strconv.FormatInt(val, 10) + "i", true
	case float64:
		return strconv.FormatFloat(val, 'f', -1, 64), true
	case bool:
		return strconv.FormatBool(val), true
	case string:
		esc := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", "").Replace(val)
		return `"` + esc + `"`, true
	default:
		return "", false
	}
}
