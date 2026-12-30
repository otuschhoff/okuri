package carrierbridge_test

import (
	"context"
	"encoding/xml"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/otuschhoff/okuri/carrierbridge"
	"github.com/otuschhoff/okuri/domain"
)

type spySink struct {
	mu     sync.Mutex
	events []carrierbridge.CarrierEvent
}

func (s *spySink) Publish(ev carrierbridge.CarrierEvent) {
	s.mu.Lock()
	s.events = append(s.events, ev)
	s.mu.Unlock()
}

func (s *spySink) snapshot() []carrierbridge.CarrierEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]carrierbridge.CarrierEvent, len(s.events))
	copy(out, s.events)
	return out
}

func TestSOAPAdapterCommandsArchivingAndPDFRoot(t *testing.T) {
	t.Parallel()

	var lastCommand atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var env struct {
			Body struct {
				Execute struct {
					Command string `xml:"command"`
				} `xml:"Execute"`
			} `xml:"Body"`
		}
		if err := xml.NewDecoder(r.Body).Decode(&env); err != nil {
			http.Error(w, "bad xml", http.StatusBadRequest)
			return
		}
		cmd := env.Body.Execute.Command
		lastCommand.Store(cmd)
		w.Header().Set("Content-Type", "text/xml; charset=utf-8")

		if cmd == carrierbridge.CmdLabelStorno {
			_, _ = w.Write([]byte(`<Envelope><Body><ExecuteResponse><ExecuteResult><string>&lt;WorkItem&gt;&lt;TrackingNumber&gt;TRK-CANCELLED&lt;/TrackingNumber&gt;&lt;/WorkItem&gt;</string></ExecuteResult></ExecuteResponse></Body></Envelope>`))
			return
		}
		_, _ = w.Write([]byte(`<Envelope><Body><ExecuteResponse><ExecuteResult><string>&lt;WorkItem&gt;&lt;TrackingNumber&gt;DHL-12345&lt;/TrackingNumber&gt;&lt;NVE&gt;00340001&lt;/NVE&gt;&lt;LabelPDFPath&gt;701/DHL/label.pdf&lt;/LabelPDFPath&gt;&lt;ManifestPDFPath&gt;701/DHL/closing.pdf&lt;/ManifestPDFPath&gt;&lt;/WorkItem&gt;</string></ExecuteResult></ExecuteResponse></Body></Envelope>`))
	}))
	defer srv.Close()

	archDir := filepath.Join(t.TempDir(), "archive")
	pdfRoot := filepath.Join(t.TempDir(), "pdfs")
	if err := os.MkdirAll(filepath.Join(pdfRoot, "701", "DHL"), 0o750); err != nil {
		t.Fatalf("mkdir pdf root: %v", err)
	}
	if err := os.WriteFile(filepath.Join(pdfRoot, "701", "DHL", "label.pdf"), []byte("%PDF-1.7 test"), 0o600); err != nil {
		t.Fatalf("write pdf: %v", err)
	}

	adapter := carrierbridge.NewSOAPAdapter(carrierbridge.SOAPAdapterOptions{
		Endpoint:   srv.URL,
		ArchiveDir: archDir,
		PDFRootDir: pdfRoot,
		HTTPClient: srv.Client(),
	})

	ctx := context.Background()
	weight, _ := domain.ParseDecimal("4.5000")
	resp, err := adapter.CreateLabel(ctx, carrierbridge.LabelRequest{
		JobID:         "job-1",
		ConsignmentID: 100,
		Carrier:       "DHL",
		Station:       "701",
		GrossWeight:   weight,
	})
	if err != nil || resp.TrackingNumber != "DHL-12345" || resp.NVE != "00340001" {
		t.Fatalf("CreateLabel = (%+v, %v)", resp, err)
	}
	if lastCommand.Load() != carrierbridge.CmdLabelStore {
		t.Fatalf("command = %v, want %s", lastCommand.Load(), carrierbridge.CmdLabelStore)
	}

	if _, cErr := adapter.CancelLabel(ctx, carrierbridge.LabelRequest{JobID: "job-2", Carrier: "DHL"}); cErr != nil {
		t.Fatalf("CancelLabel: %v", cErr)
	}
	closing, err := adapter.DailyClosing(ctx, carrierbridge.ClosingRequest{JobID: "job-3", Carrier: "DHL", Station: "701", Full: true})
	if err != nil || closing.ManifestPDFPath != "701/DHL/closing.pdf" {
		t.Fatalf("DailyClosing = (%+v, %v)", closing, err)
	}

	// Verify atomic OUTG/RESP archive files were written.
	archFiles, err := os.ReadDir(archDir)
	if err != nil || len(archFiles) < 2 {
		t.Fatalf("archive files = (%d, %v), want >= 2", len(archFiles), err)
	}

	// Verify os.Root PDF read succeeds for valid relative path and rejects traversal / non-PDF.
	pdfBytes, err := adapter.ReadPDF("701/DHL/label.pdf")
	if err != nil || !strings.HasPrefix(string(pdfBytes), "%PDF-1.7") {
		t.Fatalf("ReadPDF valid = (%q, %v)", string(pdfBytes), err)
	}
	for _, bad := range []string{"../secret.pdf", "/etc/passwd", "701/DHL/note.txt"} {
		if _, badErr := adapter.ReadPDF(bad); !errors.Is(badErr, carrierbridge.ErrPathEscape) {
			t.Errorf("ReadPDF(%q) err = %v, want ErrPathEscape", bad, badErr)
		}
	}
}

func TestWorkerQueueBackpressureRetriesPanicRecoveryAndDrain(t *testing.T) {
	t.Parallel()

	sink := &spySink{}
	q := carrierbridge.NewWorkerQueue(carrierbridge.QueueOptions{
		Workers:        1,
		QueueSize:      1,
		MaxRetries:     1,
		RetryBaseDelay: 5 * time.Millisecond,
		JobTimeout:     2 * time.Second,
		Sink:           sink,
	})

	// 1. Job that panics on attempt 0 and succeeds on retry attempt 1.
	var attempts atomic.Int32
	done := make(chan struct{})
	if err := q.Submit(carrierbridge.Job{
		ID:      "job-retry",
		Command: carrierbridge.CmdLabelStore,
		Carrier: "FEDEX",
		Run: func(_ context.Context) (string, error) {
			if attempts.Add(1) == 1 {
				panic("transient nil deref")
			}
			close(done)
			return "FDX-777", nil
		},
	}); err != nil {
		t.Fatalf("Submit retry job: %v", err)
	}

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for retried job")
	}

	// 2. Backpressure test: block the single worker and overflow queue size 1.
	blocker := make(chan struct{})
	started := make(chan struct{})
	_ = q.Submit(carrierbridge.Job{
		ID: "job-block-1",
		Run: func(_ context.Context) (string, error) {
			close(started)
			<-blocker
			return "", nil
		},
	})
	<-started
	_ = q.Submit(carrierbridge.Job{ID: "job-block-2", Run: func(_ context.Context) (string, error) { return "", nil }})
	if err := q.Submit(carrierbridge.Job{ID: "job-overflow", Run: func(_ context.Context) (string, error) { return "", nil }}); !errors.Is(err, carrierbridge.ErrQueueFull) {
		t.Fatalf("overflow submit err = %v, want ErrQueueFull", err)
	}
	close(blocker)

	// 3. Graceful Shutdown drains and rejects subsequent submits.
	shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := q.Shutdown(shutCtx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if err := q.Submit(carrierbridge.Job{ID: "after-close"}); !errors.Is(err, carrierbridge.ErrShuttingDown) {
		t.Fatalf("submit after shutdown err = %v, want ErrShuttingDown", err)
	}

	foundSuccess := false
	for _, ev := range sink.snapshot() {
		if ev.JobID == "job-retry" && ev.Status == carrierbridge.EventStatusSucceeded && ev.TrackingNumber == "FDX-777" {
			foundSuccess = true
		}
	}
	if !foundSuccess {
		t.Fatalf("expected succeeded event for job-retry, got %+v", sink.snapshot())
	}
}
