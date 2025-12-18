# Blob Storage Helm Chart

This Helm chart deploys a distributed blob storage system on Kubernetes.

## Prerequisites

- Kubernetes 1.19+
- Helm 3.0+
- PersistentVolume provisioner for dynamic volume provisioning

## Installation

```bash
# Add the repository (if applicable)
helm repo add blob-storage https://charts.example.com/blob-storage

# Install with default values
helm install my-blob-storage ./deploy/helm/blob-storage

# Install with custom values
helm install my-blob-storage ./deploy/helm/blob-storage -f my-values.yaml
```

## Configuration

### Replication

```yaml
replication:
  factor: 3          # Replication factor
  quorumWrites: 2    # Write quorum
  quorumReads: 2     # Read quorum
```

### Storage

```yaml
storage:
  size: 100Gi                    # Storage size per pod
  storageClassName: fast-ssd     # Storage class name
  dataDir: /data
```

### Security

```yaml
security:
  encryption:
    enabled: true
    kmsProvider: mock            # mock, vault, aws
    algorithm: AES256-GCM
  tls:
    enabled: false
```

### Resources

```yaml
resources:
  requests:
    cpu: 500m
    memory: 1Gi
  limits:
    cpu: 2000m
    memory: 4Gi
```

## Values

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| replicas | int | 3 | Number of replicas |
| image.repository | string | blob-storage | Image repository |
| image.tag | string | "" | Image tag |
| service.type | string | ClusterIP | Service type |
| storage.size | string | 100Gi | Storage size per pod |
| replication.factor | int | 3 | Replication factor |
| security.encryption.enabled | bool | true | Enable encryption |

## Upgrading

```bash
helm upgrade my-blob-storage ./deploy/helm/blob-storage
```

## Uninstallation

```bash
helm uninstall my-blob-storage
```

## Troubleshooting

Check pod logs:
```bash
kubectl logs -f statefulset/blob-storage-0
```

Check cluster status:
```bash
kubectl exec -it blob-storage-0 -- curl http://localhost:8080/admin/cluster/status
```

