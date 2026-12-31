package carrierbridge_test

import (
	"errors"
	"testing"

	"github.com/otuschhoff/okuri/carrierbridge"
)

func TestWorkerQueueProactiveNilGuards(t *testing.T) {
	t.Parallel()

	var nilQ *carrierbridge.WorkerQueue
	if err := nilQ.Submit(carrierbridge.Job{ID: "j1"}); !errors.Is(err, carrierbridge.ErrShuttingDown) {
		t.Fatalf("nil Submit err = %v, want ErrShuttingDown", err)
	}
	if err := nilQ.Shutdown(t.Context()); err != nil {
		t.Fatalf("nil Shutdown err = %v, want nil", err)
	}

	q := carrierbridge.NewWorkerQueue(carrierbridge.QueueOptions{Workers: 1, QueueSize: 2})
	//nolint:staticcheck // intentionally testing defensive nil-context handling
	if err := q.Shutdown(nil); err != nil {
		t.Fatalf("Shutdown(nil) err = %v, want nil", err)
	}
}
