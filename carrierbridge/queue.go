package carrierbridge

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"
)

const (
	defaultWorkerCount    = 4
	defaultQueueSize      = 64
	defaultMaxRetries     = 2
	defaultRetryBaseDelay = 200 * time.Millisecond
	defaultJobTimeout     = 30 * time.Second
)

// Job represents an asynchronous unit of carrier work submitted to [WorkerQueue].
type Job struct {
	ID            string
	Command       string
	Carrier       string
	ConsignmentID int
	Run           func(ctx context.Context) (trackingNumber string, err error)
}

// QueueOptions configures [NewWorkerQueue].
type QueueOptions struct {
	Workers        int
	QueueSize      int
	MaxRetries     int
	RetryBaseDelay time.Duration
	JobTimeout     time.Duration
	Sink           EventSink
	Logger         *slog.Logger
	Now            func() time.Time
}

// WorkerQueue executes carrier jobs with bounded concurrency, non-blocking backpressure,
// exponential retry backoff, panic recovery, and graceful shutdown draining.
type WorkerQueue struct {
	workers        int
	maxRetries     int
	retryBaseDelay time.Duration
	jobTimeout     time.Duration
	sink           EventSink
	logger         *slog.Logger
	now            func() time.Time

	mu      sync.Mutex
	closed  bool
	jobs    chan Job
	wg      sync.WaitGroup
	baseCtx context.Context //nolint:containedctx // worker lifecycle root canceled on Shutdown timeout.
	cancel  context.CancelFunc
}

// NewWorkerQueue constructs and starts a bounded [WorkerQueue].
func NewWorkerQueue(opts QueueOptions) *WorkerQueue {
	workers := opts.Workers
	if workers <= 0 {
		workers = defaultWorkerCount
	}
	qSize := opts.QueueSize
	if qSize <= 0 {
		qSize = defaultQueueSize
	}
	retries := opts.MaxRetries
	if retries < 0 {
		retries = defaultMaxRetries
	}
	retryDelay := opts.RetryBaseDelay
	if retryDelay <= 0 {
		retryDelay = defaultRetryBaseDelay
	}
	jobTimeout := opts.JobTimeout
	if jobTimeout <= 0 {
		jobTimeout = defaultJobTimeout
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	baseCtx, cancel := context.WithCancel(context.Background())
	q := &WorkerQueue{
		workers:        workers,
		maxRetries:     retries,
		retryBaseDelay: retryDelay,
		jobTimeout:     jobTimeout,
		sink:           opts.Sink,
		logger:         logger,
		now:            nowFn,
		jobs:           make(chan Job, qSize),
		baseCtx:        baseCtx,
		cancel:         cancel,
	}
	for range workers {
		q.wg.Go(q.workerLoop)
	}
	return q
}

// Submit enqueues job without blocking indefinitely. Returns [ErrQueueFull] when the queue
// is saturated or [ErrShuttingDown] once [Shutdown] has been initiated.
func (q *WorkerQueue) Submit(job Job) error {
	if q == nil {
		return ErrShuttingDown
	}
	q.mu.Lock()
	defer q.mu.Unlock()

	if q.closed {
		return ErrShuttingDown
	}
	select {
	case q.jobs <- job:
		q.publish(CarrierEvent{
			JobID:         job.ID,
			Command:       job.Command,
			Carrier:       job.Carrier,
			ConsignmentID: job.ConsignmentID,
			Status:        EventStatusQueued,
			Timestamp:     q.now().UTC(),
		})
		return nil
	default:
		return ErrQueueFull
	}
}

// Shutdown stops accepting new jobs and waits for all in-flight jobs to drain until ctx expires.
func (q *WorkerQueue) Shutdown(ctx context.Context) error {
	if q == nil {
		return nil
	}
	q.mu.Lock()
	if !q.closed {
		q.closed = true
		close(q.jobs)
	}
	q.mu.Unlock()

	done := make(chan struct{})
	go func() {
		q.wg.Wait()
		close(done)
	}()

	var ctxDone <-chan struct{}
	if ctx != nil {
		ctxDone = ctx.Done()
	}

	select {
	case <-done:
		q.cancel()
		return nil
	case <-ctxDone:
		q.cancel()
		<-done
		return fmt.Errorf("carrier queue shutdown timed out: %w", ctx.Err())
	}
}

func (q *WorkerQueue) workerLoop() {
	for job := range q.jobs {
		q.executeWithRetries(job)
	}
}

func (q *WorkerQueue) executeWithRetries(job Job) {
	q.publish(CarrierEvent{
		JobID:         job.ID,
		Command:       job.Command,
		Carrier:       job.Carrier,
		ConsignmentID: job.ConsignmentID,
		Status:        EventStatusRunning,
		Timestamp:     q.now().UTC(),
	})

	var lastErr error
	var tracking string
retryLoop:
	for attempt := range q.maxRetries + 1 {
		if attempt > 0 {
			backoff := q.retryBaseDelay << (attempt - 1)
			timer := time.NewTimer(backoff)
			select {
			case <-timer.C:
			case <-q.baseCtx.Done():
				timer.Stop()
				lastErr = q.baseCtx.Err()
				break retryLoop
			}
		}
		tracking, lastErr = q.runSafe(job)
		if lastErr == nil {
			q.publish(CarrierEvent{
				JobID:          job.ID,
				Command:        job.Command,
				Carrier:        job.Carrier,
				ConsignmentID:  job.ConsignmentID,
				Status:         EventStatusSucceeded,
				TrackingNumber: tracking,
				Timestamp:      q.now().UTC(),
			})
			return
		}
		if q.baseCtx.Err() != nil {
			break
		}
	}

	q.publish(CarrierEvent{
		JobID:         job.ID,
		Command:       job.Command,
		Carrier:       job.Carrier,
		ConsignmentID: job.ConsignmentID,
		Status:        EventStatusFailed,
		Error:         lastErr.Error(),
		Timestamp:     q.now().UTC(),
	})
}

func (q *WorkerQueue) runSafe(job Job) (string, error) {
	ctx, cancel := context.WithTimeout(q.baseCtx, q.jobTimeout)
	defer cancel()

	var tracking string
	var runErr error
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				q.logger.ErrorContext(
					ctx,
					"carrier worker panic recovered",
					"job_id", job.ID,
					"command", job.Command,
					"panic", rec,
					"stack", string(debug.Stack()),
				)
				runErr = fmt.Errorf("carrier worker panic: %v", rec)
			}
		}()
		tracking, runErr = job.Run(ctx)
	}()
	return tracking, runErr
}

func (q *WorkerQueue) publish(ev CarrierEvent) {
	if q.sink != nil {
		q.sink.Publish(ev)
	}
}
