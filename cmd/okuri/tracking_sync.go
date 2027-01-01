package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/otuschhoff/okuri/carrierbridge"
	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/jobs"
	v2 "github.com/otuschhoff/okuri/v2"
)

const (
	trackingSyncInterval  = 15 * time.Minute
	trackingSyncTimeout   = 4 * time.Minute
	trackingSyncLookback  = 365 * 24 * time.Hour
	trackingSyncCooldown  = 6 * time.Hour
	trackingSyncBatchSize = 25
	trackingSyncPaceDelay = 300 * time.Millisecond
)

func registerTrackingSyncJob(
	sched *jobs.Scheduler,
	cfg config.Config,
	v2Store *v2.Store,
	logger *slog.Logger,
) (func(context.Context), error) {
	noop := func(context.Context) {}
	if v2Store == nil || len(cfg.CarrierBridge.Providers) == 0 {
		return noop, nil
	}
	tc := carrierbridge.NewTrackingClient(cfg.CarrierBridge.Providers)
	if !tc.HasProvider("dhl") && !tc.HasProvider("fedex") && !tc.HasProvider("ups") {
		return noop, nil
	}

	runBatch := func(ctx context.Context) error {
		return runTrackingSyncBatch(ctx, tc, v2Store, cfg.Server.HiddenCompanies, logger)
	}

	if err := sched.Register(jobs.Job{
		Name:     "tracking-events-sync",
		Interval: trackingSyncInterval,
		Timeout:  trackingSyncTimeout,
		Fn:       runBatch,
	}); err != nil {
		return noop, fmt.Errorf("register tracking-events-sync: %w", err)
	}

	return func(ctx context.Context) {
		syncCtx, cancel := context.WithTimeout(ctx, trackingSyncTimeout)
		defer cancel()
		if err := runBatch(syncCtx); err != nil && ctx.Err() == nil {
			logger.WarnContext(ctx, "initial tracking events sync failed", "error", err.Error())
		}
	}, nil
}

func runTrackingSyncBatch(
	ctx context.Context,
	tc *carrierbridge.TrackingClient,
	v2Store *v2.Store,
	hiddenCompanies []string,
	logger *slog.Logger,
) error {
	if !v2Store.Ready(ctx) {
		return nil
	}
	now := time.Now().UTC()
	cutoffDate := now.Add(-trackingSyncLookback).Format(time.DateOnly)
	cooldownBefore := now.Add(-trackingSyncCooldown).Format(time.RFC3339)

	candidates, err := v2Store.ListPendingTrackingSync(ctx, cutoffDate, cooldownBefore, trackingSyncBatchSize, hiddenCompanies...)
	if err != nil {
		return fmt.Errorf("list pending tracking sync: %w", err)
	}
	if len(candidates) == 0 {
		return nil
	}

	var syncedCount, insertedEvents int64
	for idx, cand := range candidates {
		if ctx.Err() != nil {
			break
		}
		if !tc.HasProvider(cand.Carrier) {
			continue
		}
		if idx > 0 {
			if waitErr := waitWithContext(ctx, trackingSyncPaceDelay); waitErr != nil {
				return waitErr
			}
		}
		if inserted, ok := syncOneTrackingID(ctx, tc, v2Store, cand); ok {
			syncedCount++
			insertedEvents += inserted
		}
	}

	if syncedCount > 0 {
		logger.InfoContext(ctx, "proactive tracking events sync completed",
			"shipments_synced", syncedCount,
			"events_inserted", insertedEvents)
	}
	return nil
}

func waitWithContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return fmt.Errorf("tracking sync canceled: %w", ctx.Err())
	case <-timer.C:
		return nil
	}
}

func syncOneTrackingID(
	ctx context.Context,
	tc *carrierbridge.TrackingClient,
	v2Store *v2.Store,
	cand v2.TrackingSyncCandidate,
) (int64, bool) {
	attemptISO := time.Now().UTC().Format(time.RFC3339)
	fetched, fErr := tc.FetchEvents(ctx, cand.Carrier, cand.TrackingID)
	if fErr != nil {
		_ = v2Store.RecordTrackingSync(ctx, cand.TrackingID, cand.Carrier, attemptISO, "", false, fErr.Error())
		return 0, false
	}

	rows := make([]v2.TrackingEventRow, 0, len(fetched))
	delivered := false
	latestStatus := ""
	for _, ev := range fetched {
		if latestStatus == "" && ev.Description != "" {
			latestStatus = ev.Description
		}
		if v2.IsDeliveredStatus(ev.StatusCode, ev.Description) {
			delivered = true
		}
		rows = append(rows, v2.TrackingEventRow{
			TrackingID:  ev.TrackingID,
			Carrier:     ev.Carrier,
			EventTime:   ev.EventTime,
			StatusCode:  ev.StatusCode,
			Description: ev.Description,
			Location:    ev.Location,
			Source:      ev.Source,
			FetchedAt:   attemptISO,
		})
	}

	inserted, uErr := v2Store.UpsertTrackingEvents(ctx, rows)
	if uErr != nil {
		_ = v2Store.RecordTrackingSync(ctx, cand.TrackingID, cand.Carrier, attemptISO, latestStatus, delivered, uErr.Error())
		return 0, false
	}
	_ = v2Store.RecordTrackingSync(ctx, cand.TrackingID, cand.Carrier, attemptISO, latestStatus, delivered, "")
	return inserted, true
}
