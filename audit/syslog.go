package audit

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/otuschhoff/okuri/internal/textutil"
)

const (
	syslogBufferSize     = 256
	defaultSyslogTimeout = 5 * time.Second
	maxCloseDrainWindow  = 500 * time.Millisecond
	syslogSeverityInfo   = 6
	syslogFacilityShift  = 8
	syslogDefaultLocal0  = 16
	syslogMaxFacility    = 23
	maxSyslogTagLen      = 48
	maxSyslogHostLen     = 64
	maxSyslogMsgBytes    = 2048
)

// SyslogOptions configures [NewSyslogSink].
type SyslogOptions struct {
	Network  string // "udp", "tcp", or "tcp+tls"
	Address  string
	Tag      string
	Hostname string
	Facility int
	Timeout  time.Duration
}

// SyslogSink ships RFC 5424 audit records asynchronously over UDP, TCP, or TLS 1.2+ TCP
// without ever blocking callers; full buffers drop frames and increment [SyslogSink.Dropped].
type SyslogSink struct {
	network  string
	address  string
	tag      string
	hostname string
	facility int
	timeout  time.Duration
	pid      int

	mu         sync.Mutex
	closed     bool
	ch         chan string
	stopCancel context.CancelFunc
	wg         sync.WaitGroup
	dropped    atomic.Int64
}

// NewSyslogSink constructs and starts a non-blocking RFC 5424 [SyslogSink].
func NewSyslogSink(ctx context.Context, opts SyslogOptions) (*SyslogSink, error) {
	addr := strings.TrimSpace(opts.Address)
	if addr == "" {
		return nil, errors.New("syslog: address is required")
	}
	network := strings.ToLower(strings.TrimSpace(opts.Network))
	if network == "" {
		network = "udp"
	}
	if network != "udp" && network != "tcp" && network != "tcp+tls" {
		return nil, fmt.Errorf("syslog: unsupported network %q (want udp, tcp, or tcp+tls)", network)
	}
	tag := textutil.SingleLineUTF8(strings.TrimSpace(opts.Tag), maxSyslogTagLen)
	if tag == "" {
		tag = "okuri"
	}
	host := textutil.SingleLineUTF8(strings.TrimSpace(opts.Hostname), maxSyslogHostLen)
	if host == "" {
		h, _ := os.Hostname()
		host = textutil.SingleLineUTF8(h, maxSyslogHostLen)
		if host == "" {
			host = "-"
		}
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultSyslogTimeout
	}
	facility := opts.Facility
	if facility < 0 || facility > syslogMaxFacility {
		facility = syslogDefaultLocal0
	}

	runCtx, stopCancel := context.WithCancel(context.WithoutCancel(ctx))
	s := &SyslogSink{
		network:    network,
		address:    addr,
		tag:        tag,
		hostname:   host,
		facility:   facility,
		timeout:    timeout,
		pid:        os.Getpid(),
		ch:         make(chan string, syslogBufferSize),
		stopCancel: stopCancel,
	}
	s.wg.Add(1)
	go s.run(runCtx)
	return s, nil
}

// Send formats ev as an RFC 5424 syslog frame and enqueues it non-blockingly.
func (s *SyslogSink) Send(ev Event, ts time.Time) {
	if s == nil {
		return
	}
	frame := s.formatRFC5424(ev, ts)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	select {
	case s.ch <- frame:
	default:
		s.dropped.Add(1)
	}
	s.mu.Unlock()
}

// Dropped returns the count of syslog frames dropped due to a full buffer.
func (s *SyslogSink) Dropped() int64 {
	if s == nil {
		return 0
	}
	return s.dropped.Load()
}

// Close drains queued syslog messages up to a bounded window, then cancels any
// blocked dial so shutdown never stalls on an unreachable remote syslog server.
func (s *SyslogSink) Close() error {
	if s == nil {
		return nil
	}
	var timer *time.Timer
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.ch)
		if s.stopCancel != nil {
			timer = time.AfterFunc(min(s.timeout, maxCloseDrainWindow), s.stopCancel)
		}
	}
	s.mu.Unlock()
	s.wg.Wait()
	if timer != nil {
		timer.Stop()
	}
	if s.stopCancel != nil {
		s.stopCancel()
	}
	return nil
}

func (s *SyslogSink) formatRFC5424(ev Event, ts time.Time) string {
	pri := s.facility*syslogFacilityShift + syslogSeverityInfo
	msg := fmt.Sprintf(
		"actor=%s role=%s action=%s resource=%s resource_id=%s outcome=%s detail=%s",
		textutil.SingleLineUTF8(ev.Actor, maxAuditFieldLen),
		textutil.SingleLineUTF8(ev.Role, maxAuditFieldLen),
		textutil.SingleLineUTF8(ev.Action, maxAuditFieldLen),
		textutil.SingleLineUTF8(ev.Resource, maxAuditFieldLen),
		textutil.SingleLineUTF8(ev.ResourceID, maxAuditFieldLen),
		textutil.SingleLineUTF8(ev.Outcome, maxAuditFieldLen),
		textutil.SingleLineUTF8(ev.Detail, maxAuditFieldLen),
	)
	msg = textutil.SingleLineUTF8(msg, maxSyslogMsgBytes)
	return fmt.Sprintf(
		"<%d>1 %s %s %s %d audit - %s\n",
		pri,
		ts.UTC().Format(time.RFC3339Nano),
		s.hostname,
		s.tag,
		s.pid,
		msg,
	)
}

func (s *SyslogSink) run(baseCtx context.Context) {
	defer s.wg.Done()
	defer func() {
		_ = recover()
	}()
	var conn net.Conn
	defer func() {
		if conn != nil {
			_ = conn.Close()
		}
	}()

	for frame := range s.ch {
		if baseCtx.Err() != nil {
			s.dropped.Add(1)
			continue
		}
		if conn == nil {
			c, err := s.dial(baseCtx)
			if err != nil {
				s.dropped.Add(1)
				continue
			}
			conn = c
		}
		_ = conn.SetWriteDeadline(time.Now().Add(s.timeout))
		if _, err := conn.Write([]byte(frame)); err != nil {
			_ = conn.Close()
			conn = nil
			s.dropped.Add(1)
		}
	}
}

func (s *SyslogSink) dial(baseCtx context.Context) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: s.timeout}
	ctx, cancel := context.WithTimeout(baseCtx, s.timeout)
	defer cancel()

	if s.network == "tcp+tls" {
		tlsDialer := &tls.Dialer{
			NetDialer: dialer,
			Config:    &tls.Config{MinVersion: tls.VersionTLS12},
		}
		c, err := tlsDialer.DialContext(ctx, "tcp", s.address)
		if err != nil {
			return nil, fmt.Errorf("dial syslog tls: %w", err)
		}
		return c, nil
	}
	c, err := dialer.DialContext(ctx, s.network, s.address)
	if err != nil {
		return nil, fmt.Errorf("dial syslog %s: %w", s.network, err)
	}
	return c, nil
}
