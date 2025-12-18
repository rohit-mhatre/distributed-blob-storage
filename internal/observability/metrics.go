package observability

import (
	"context"
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

var (
	// Metrics
	requestCounter metric.Int64Counter
	requestDuration metric.Float64Histogram
	activeConnections metric.Int64Gauge
	storageOperations metric.Int64Counter
	replicationOperations metric.Int64Counter
	clusterSize metric.Int64Gauge
	hashRingSize metric.Int64Gauge

	// Tracer
	tracer trace.Tracer
)

// MetricsCollector provides observability metrics and tracing
type MetricsCollector struct {
	meter    metric.Meter
	registry *prometheus.Registry
}

// NewMetricsCollector creates a new metrics collector
func NewMetricsCollector() (*MetricsCollector, error) {
	registry := prometheus.NewRegistry()

	meter := otel.Meter("blob-storage")
	tracer = otel.Tracer("blob-storage")

	// Initialize metrics
	var err error

	requestCounter, err = meter.Int64Counter(
		"blob_storage_requests_total",
		metric.WithDescription("Total number of HTTP requests"),
		metric.WithUnit("1"),
	)
	if err != nil {
		return nil, err
	}

	requestDuration, err = meter.Float64Histogram(
		"blob_storage_request_duration_seconds",
		metric.WithDescription("HTTP request duration in seconds"),
		metric.WithUnit("s"),
	)
	if err != nil {
		return nil, err
	}

	activeConnections, err = meter.Int64Gauge(
		"blob_storage_active_connections",
		metric.WithDescription("Number of active connections"),
		metric.WithUnit("1"),
	)
	if err != nil {
		return nil, err
	}

	storageOperations, err = meter.Int64Counter(
		"blob_storage_storage_operations_total",
		metric.WithDescription("Total number of storage operations"),
		metric.WithUnit("1"),
	)
	if err != nil {
		return nil, err
	}

	replicationOperations, err = meter.Int64Counter(
		"blob_storage_replication_operations_total",
		metric.WithDescription("Total number of replication operations"),
		metric.WithUnit("1"),
	)
	if err != nil {
		return nil, err
	}

	clusterSize, err = meter.Int64Gauge(
		"blob_storage_cluster_size",
		metric.WithDescription("Current cluster size"),
		metric.WithUnit("1"),
	)
	if err != nil {
		return nil, err
	}

	hashRingSize, err = meter.Int64Gauge(
		"blob_storage_hash_ring_size",
		metric.WithDescription("Current hash ring size (virtual nodes)"),
		metric.WithUnit("1"),
	)
	if err != nil {
		return nil, err
	}

	return &MetricsCollector{
		meter:    meter,
		registry: registry,
	}, nil
}

// RecordRequest records an HTTP request
func (m *MetricsCollector) RecordRequest(method, path string, statusCode int, duration float64) {
	attrs := []attribute.KeyValue{
		attribute.String("method", method),
		attribute.String("path", path),
		attribute.Int("status_code", statusCode),
	}

	requestCounter.Add(context.Background(), 1, metric.WithAttributes(attrs...))
	requestDuration.Record(context.Background(), duration, metric.WithAttributes(attrs...))
}

// UpdateActiveConnections updates the active connections gauge
func (m *MetricsCollector) UpdateActiveConnections(count int64) {
	activeConnections.Record(context.Background(), count)
}

// RecordStorageOperation records a storage operation
func (m *MetricsCollector) RecordStorageOperation(operation, status string) {
	storageOperations.Add(context.Background(), 1, metric.WithAttributes(
		attribute.String("operation", operation),
		attribute.String("status", status),
	))
}

// RecordReplicationOperation records a replication operation
func (m *MetricsCollector) RecordReplicationOperation(operation, status string, nodeID string) {
	replicationOperations.Add(context.Background(), 1, metric.WithAttributes(
		attribute.String("operation", operation),
		attribute.String("status", status),
		attribute.String("node_id", nodeID),
	))
}

// UpdateClusterSize updates the cluster size gauge
func (m *MetricsCollector) UpdateClusterSize(size int64) {
	clusterSize.Record(context.Background(), size)
}

// UpdateHashRingSize updates the hash ring size gauge
func (m *MetricsCollector) UpdateHashRingSize(size int64) {
	hashRingSize.Record(context.Background(), size)
}

// StartSpan starts a new trace span
func (m *MetricsCollector) StartSpan(ctx context.Context, name string, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	return tracer.Start(ctx, name, opts...)
}

// PrometheusHandler returns the Prometheus metrics HTTP handler
func (m *MetricsCollector) PrometheusHandler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}

// Middleware returns HTTP middleware for automatic metrics collection
func (m *MetricsCollector) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, span := m.StartSpan(r.Context(), "http_request",
			trace.WithAttributes(
				attribute.String("method", r.Method),
				attribute.String("path", r.URL.Path),
				attribute.String("user_agent", r.Header.Get("User-Agent")),
			))
		defer span.End()

		// Update active connections
		m.UpdateActiveConnections(1)
		defer m.UpdateActiveConnections(-1)

		// Create response writer wrapper to capture status code
		rw := &responseWriter{ResponseWriter: w, statusCode: 200}

		// Call next handler
		next.ServeHTTP(rw, r.WithContext(ctx))

		// Record metrics
		m.RecordRequest(r.Method, r.URL.Path, rw.statusCode, 0) // Duration would need timing
	})
}

// responseWriter wraps http.ResponseWriter to capture status code
type responseWriter struct {
	http.ResponseWriter
	statusCode int
}

func (rw *responseWriter) WriteHeader(code int) {
	rw.statusCode = code
	rw.ResponseWriter.WriteHeader(code)
}
