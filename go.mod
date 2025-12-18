module github.com/rohit-mhatre/blob-storage

go 1.25.0
require go.etcd.io/bbolt v1.3.7
require github.com/hashicorp/memberlist v0.5.0
require go.opentelemetry.io/otel v1.21.0
require go.opentelemetry.io/otel/metric v1.21.0
require go.opentelemetry.io/otel/trace v1.21.0
require go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp v0.46.1
require go.opentelemetry.io/otel/exporters/prometheus v0.44.0
require go.opentelemetry.io/otel/exporters/stdout/stdouttrace v1.21.0
require github.com/cockroachdb/pebble v1.1.0
require github.com/stretchr/testify v1.8.4
