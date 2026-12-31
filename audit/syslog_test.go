package audit_test

import (
	"bufio"
	"context"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/otuschhoff/okuri/audit"
)

func TestSyslogSinkRFC5424OverTCPAndSanitization(t *testing.T) {
	t.Parallel()

	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen tcp: %v", err)
	}
	defer func() { _ = ln.Close() }()

	received := make(chan string, 1)
	go func() {
		conn, aErr := ln.Accept()
		if aErr != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		line, rErr := bufio.NewReader(conn).ReadString('\n')
		if rErr == nil {
			received <- line
		}
	}()

	sink, err := audit.NewSyslogSink(t.Context(), audit.SyslogOptions{
		Network:  "tcp",
		Address:  ln.Addr().String(),
		Tag:      "okuri-test",
		Hostname: "host01",
		Facility: 16,
		Timeout:  2 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewSyslogSink: %v", err)
	}

	logger := audit.NewLogger(slog.New(slog.DiscardHandler)).WithSyslog(sink)
	logger.Record(context.Background(), audit.Event{
		Actor:      "alice",
		Role:       "admin",
		Action:     "transition",
		Resource:   "consignment",
		ResourceID: "42",
		Outcome:    audit.OutcomeSuccess,
		Detail:     "line1\r\n<134>forged",
	})
	if closeErr := sink.Close(); closeErr != nil {
		t.Fatalf("sink.Close: %v", closeErr)
	}

	select {
	case msg := <-received:
		if !strings.HasPrefix(msg, "<134>1 ") || !strings.Contains(msg, " host01 okuri-test ") {
			t.Fatalf("unexpected RFC 5424 header: %q", msg)
		}
		if strings.Contains(strings.TrimSuffix(msg, "\n"), "\n") || strings.Contains(msg, "\r") {
			t.Fatalf("syslog frame contains unescaped CRLF injection: %q", msg)
		}
		if !strings.Contains(msg, "actor=alice") || !strings.Contains(msg, "resource_id=42") {
			t.Fatalf("missing audit fields in syslog frame: %q", msg)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for RFC 5424 syslog frame")
	}

	if _, badErr := audit.NewSyslogSink(t.Context(), audit.SyslogOptions{Network: "icmp", Address: "127.0.0.1:514"}); badErr == nil {
		t.Fatal("expected error for unsupported syslog network")
	}
}

func TestSyslogSinkCloseAbortsBlockedDialsPromptly(t *testing.T) {
	t.Parallel()

	// RFC 5737 TEST-NET-1 non-routable address with a 5s dial timeout; Close() must cancel promptly.
	sink, err := audit.NewSyslogSink(t.Context(), audit.SyslogOptions{
		Network: "tcp",
		Address: "192.0.2.1:6514",
		Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewSyslogSink: %v", err)
	}
	for range 5 {
		sink.Send(audit.Event{Actor: "alice", Action: "test", Outcome: audit.OutcomeSuccess}, time.Now().UTC())
	}

	started := time.Now()
	if closeErr := sink.Close(); closeErr != nil {
		t.Fatalf("Close: %v", closeErr)
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("Close blocked for %s, expected prompt cancellation", elapsed)
	}
}
