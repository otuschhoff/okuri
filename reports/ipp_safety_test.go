package reports_test

import (
	"errors"
	"testing"

	"github.com/otuschhoff/okuri/reports"
)

func TestIPPClientProactiveNilGuards(t *testing.T) {
	t.Parallel()

	var nilClient *reports.IPPClient
	if _, err := nilClient.PrintPDF(t.Context(), "http://192.0.2.1:631/printers/p1", "doc", "alice", []byte("%PDF-1.4")); !errors.Is(err, reports.ErrIPPFailed) {
		t.Fatalf("nil IPPClient err = %v, want ErrIPPFailed", err)
	}

	cli := reports.NewIPPClient(nil)
	//nolint:staticcheck // intentionally testing proactive nil-context rejection
	if _, err := cli.PrintPDF(nil, "http://192.0.2.1:631/printers/p1", "doc", "alice", []byte("%PDF-1.4")); !errors.Is(err, reports.ErrIPPFailed) {
		t.Fatalf("nil context PrintPDF err = %v, want ErrIPPFailed", err)
	}
}
