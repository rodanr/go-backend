package postgres

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/go-backend/internal/platform/metrics"
)

// PoolMetrics reports PostgreSQL connection pool statistics as Prometheus metrics.
type PoolMetrics struct{ pool *pgxpool.Pool }

var _ metrics.Collector = (*PoolMetrics)(nil)

// NewPoolMetrics returns a collector for pool.
func NewPoolMetrics(pool *pgxpool.Pool) *PoolMetrics { return &PoolMetrics{pool: pool} }

// Collect implements metrics.Collector.
func (p *PoolMetrics) Collect(_ context.Context, w *metrics.Writer) {
	s := p.pool.Stat()
	w.Gauge("db_pool_connections", "Connections in the pool, by state.", float64(s.AcquiredConns()), "state", "acquired")
	w.Gauge("db_pool_connections", "Connections in the pool, by state.", float64(s.IdleConns()), "state", "idle")
	w.Gauge("db_pool_max_connections", "Configured pool size.", float64(s.MaxConns()))
	w.Counter("db_pool_acquires_total", "Connection acquisitions.", float64(s.AcquireCount()))
	w.Counter("db_pool_empty_acquires_total", "Acquisitions that had to wait because every connection was busy.", float64(s.EmptyAcquireCount()))
	w.Counter("db_pool_acquire_wait_seconds_total", "Total time spent waiting to acquire a connection.", s.AcquireDuration().Seconds())
}
