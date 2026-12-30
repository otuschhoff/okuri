package db

import (
	"context"
	"time"
)

const defaultPingTimeout = 5 * time.Second

// HealthStatus captures the outcome of a database readiness probe.
type HealthStatus struct {
	Dialect Dialect       `json:"dialect"`
	Healthy bool          `json:"healthy"`
	Latency time.Duration `json:"latency"`
	Error   string        `json:"error,omitempty"`
}

// Ping verifies database connectivity on h within timeout (defaulting to 5s if <= 0).
func Ping(ctx context.Context, h *Handle, timeout time.Duration) HealthStatus {
	if h == nil || h.reader == nil {
		return HealthStatus{Healthy: false, Error: ErrNilDB.Error()}
	}
	if ctx == nil {
		return HealthStatus{Dialect: h.dialect, Healthy: false, Error: ErrNilContext.Error()}
	}
	if timeout <= 0 {
		timeout = defaultPingTimeout
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	start := time.Now()
	err := h.reader.PingContext(probeCtx)
	latency := time.Since(start)
	if err != nil {
		return HealthStatus{
			Dialect: h.dialect,
			Healthy: false,
			Latency: latency,
			Error:   err.Error(),
		}
	}
	return HealthStatus{
		Dialect: h.dialect,
		Healthy: true,
		Latency: latency,
	}
}
