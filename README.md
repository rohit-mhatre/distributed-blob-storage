# Distributed Blob Storage System

A production-grade distributed object storage system built in Go, inspired by MinIO and Amazon S3. Features content-addressable storage, automatic replication with quorum consensus, gossip-based cluster membership, and multi-tenant isolation.

## Features

**Storage Engine**
- Content-addressable storage using SHA-256 hashing
- Two-level directory sharding for efficient file distribution
- Atomic writes with automatic deduplication

**Distributed Architecture**
- Consistent hashing with 150 virtual nodes per physical node
- Configurable replication factor (default RF=3)
- Quorum-based reads and writes (W=2, R=2)
- Gossip protocol for node discovery (Hashicorp Memberlist)

**Multi-Tenancy**
- API key authentication with bearer tokens
- Per-tenant data isolation at API and storage layers
- Tenant-scoped blob operations

**Observability**
- 23 Prometheus metrics (HTTP, storage, replication, cluster)
- Structured JSON audit logging
- OpenTelemetry tracing support
- Security headers and rate limiting

## Quick Start

### Prerequisites

- Go 1.21 or later
- Docker (optional, for containerized deployment)

### Build

```bash
git clone https://github.com/yourusername/blob-storage.git
cd blob-storage

go mod tidy
go build -o blob-store ./cmd/blob-store
go build -o blobctl ./cmd/blobctl
```

### Run

```bash
./blob-store -data ./data -port 8080
```

### Docker

```bash
docker build -t blob-storage .
docker run -p 8080:8080 -v $(pwd)/data:/data blob-storage
```

## API Reference

All blob operations require authentication via the `Authorization: Bearer <api-key>` header.

### Blob Operations

| Method | Endpoint | Description |
|--------|----------|-------------|
| POST | `/blobs` | Upload a blob |
| GET | `/blobs/{hash}` | Download a blob |
| DELETE | `/blobs/{hash}` | Delete a blob |
| HEAD | `/blobs/{hash}/exists` | Check blob existence |
| GET | `/blobs/{hash}/info` | Get blob metadata |
| GET | `/tenant/blobs` | List tenant blobs |

### Example: Upload

```bash
curl -X POST \
  -H "Authorization: Bearer <api-key>" \
  -H "Content-Type: application/octet-stream" \
  --data-binary @file.txt \
  http://localhost:8080/blobs
```

### Example: Download

```bash
curl -H "Authorization: Bearer <api-key>" \
  http://localhost:8080/blobs/{hash} -o file.txt
```

## Cluster Deployment

### Single Node

```bash
./blob-store -node-id node1 -data ./data -port 8080
```

### Multi-Node Cluster

Node 1 (seed):
```bash
./blob-store -node-id node1 -data ./data1 -port 8080
```

Node 2 (join):
```bash
./blob-store -node-id node2 -data ./data2 -port 8081 \
  -config <(echo 'membership:
  bindPort: 7947
  peers: ["node1:7946"]')
```

Node 3 (join):
```bash
./blob-store -node-id node3 -data ./data3 -port 8082 \
  -config <(echo 'membership:
  bindPort: 7948
  peers: ["node1:7946", "node2:7947"]')
```

## CLI Tool

The `blobctl` CLI provides cluster management commands:

```bash
./blobctl members          # List cluster members
./blobctl status           # Cluster status
./blobctl ring             # Hash ring status
./blobctl health           # Detailed health check
./blobctl node <node-id>   # Node information
```

## Admin API

| Endpoint | Description |
|----------|-------------|
| GET `/admin/members` | List cluster members |
| GET `/admin/cluster/status` | Cluster health status |
| GET `/admin/ring/status` | Hash ring status |
| GET `/admin/nodes/{nodeID}` | Node information |
| GET `/admin/health/detailed` | Detailed health check |
| POST `/admin/backup` | Create backup |
| GET `/admin/backup` | List backups |

## Observability

### Prometheus Metrics

```bash
curl http://localhost:8080/metrics
```

Key metrics:
- `blob_storage_requests_total` - Request count by method, path, status
- `blob_storage_request_duration_seconds` - Request latency histogram
- `blob_storage_storage_operations_total` - Storage operation counts
- `blob_storage_replication_operations_total` - Replication metrics
- `blob_storage_cluster_size` - Current cluster size

### Audit Logging

All operations are logged to `data/audit.log` in structured JSON format.

## Configuration

Configuration is loaded from `config/config.yaml`. Key sections:

| Section | Description |
|---------|-------------|
| `server` | HTTP port, TLS settings |
| `storage` | Data directory, temp directory |
| `replication` | Replication factor, quorum settings |
| `membership` | Gossip protocol configuration |
| `observability` | Logging, metrics, tracing |
| `security` | Encryption, rate limiting |

## Project Structure

```
blob-storage/
├── cmd/
│   ├── blob-store/     # Main server
│   └── blobctl/        # CLI tool
├── internal/
│   ├── api/            # HTTP handlers, auth
│   ├── storage/        # Content-addressable engine
│   ├── metadata/       # BoltDB metadata store
│   ├── hash/           # Consistent hashing
│   ├── node/           # Cluster membership
│   ├── replication/    # Data replication
│   ├── repair/         # Self-healing
│   └── observability/  # Metrics, logging
├── pkg/
│   ├── types/          # Shared types
│   └── utils/          # Utilities
├── config/             # Configuration files
├── deploy/             # Deployment configs
│   ├── helm/           # Helm charts
│   ├── kubernetes/     # K8s manifests
│   ├── prometheus/     # Prometheus config
│   └── grafana/        # Grafana dashboards
├── Dockerfile
└── docker-compose.yml
```

## Testing

```bash
# Run all tests
go test ./...

# Run with coverage
go test -cover ./...

# Run benchmarks
go test -bench=. ./...
```

## Performance Targets

| Metric | Target |
|--------|--------|
| Write throughput | 1,000+ QPS |
| Read throughput | 1,500+ QPS |
| P95 latency (4MB) | Less than 100ms |
| Durability (RF=3) | 99.999999999% |
| Cluster size | 3-15 nodes |

## Security

- TLS 1.3 support with configurable cipher suites
- Rate limiting (1000 requests/minute per IP)
- Security headers (HSTS, X-Frame-Options, CSP)
- Multi-tenant isolation
- Audit logging for all operations

## License

MIT License
