package main

import (
	"log/slog"
	"testing"
	"time"

	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/web"
)

func TestBuildCarrierBridgeModes(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	logger := slog.New(slog.DiscardHandler)
	sse := web.NewSSEHub(8, 8)

	// Disabled mode returns nil collaborators and a safe no-op stopper.
	w := buildCarrierBridge(ctx, config.CarrierBridgeConfig{Mode: config.CarrierModeDisabled}, sse, logger)
	w.stop()
	if w.provider != nil || w.queue != nil || w.soap != nil {
		t.Fatalf("disabled mode returned non-nil collaborators: %+v", w)
	}

	// Mode A (SOAP) returns SOAPAdapter + WorkerQueue and shuts down cleanly.
	w = buildCarrierBridge(ctx, config.CarrierBridgeConfig{
		Mode:         config.CarrierModeSOAP,
		SOAPEndpoint: "https://carrier.example.internal/soap",
		Workers:      2,
		QueueSize:    8,
		Timeout:      5 * time.Second,
	}, sse, logger)
	if w.provider == nil || w.queue == nil || w.soap == nil {
		t.Fatalf("SOAP mode expected non-nil provider, queue, and soapAdapter")
	}
	w.stop()

	// Mode B (Native REST) returns Router + WorkerQueue (nil soapAdapter) and shuts down cleanly.
	w = buildCarrierBridge(ctx, config.CarrierBridgeConfig{
		Mode:          config.CarrierModeNative,
		EnabledNative: []string{"DHL", "FEDEX", "UPS"},
		Workers:       2,
		QueueSize:     8,
		Timeout:       5 * time.Second,
	}, sse, logger)
	if w.provider == nil || w.queue == nil || w.soap != nil {
		t.Fatalf("Native mode expected provider+queue and nil soapAdapter, got %+v", w)
	}
	w.stop()
}
