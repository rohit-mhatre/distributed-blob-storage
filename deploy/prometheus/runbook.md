# Blob Storage Alert Runbook

This runbook provides remediation steps for all alerts configured in the Prometheus alerting system.

## Cluster Health Alerts

### ClusterNodeDown
**Severity:** Critical  
**Description:** A cluster node has been down for more than 1 minute.

**Remediation Steps:**
1. Check if the node process is running: `systemctl status blob-storage`
2. Check system resources: `top`, `df -h`, `free -m`
3. Review logs: `journalctl -u blob-storage -n 100`
4. Check network connectivity: `ping <node-ip>`, `curl http://<node-ip>:8080/health`
5. If node is unresponsive, restart the service: `systemctl restart blob-storage`
6. If node continues to fail, check for hardware issues or resource exhaustion
7. Monitor cluster health after remediation: `curl http://<node-ip>:8080/admin/cluster/status`

### ClusterQuorumAtRisk
**Severity:** Critical  
**Description:** Only 1-2 nodes are up, quorum requires at least 3 nodes.

**Remediation Steps:**
1. Immediately check all nodes: `for node in $(cat nodes.list); do curl http://$node:8080/health; done`
2. Restart downed nodes if possible
3. If nodes cannot be restored quickly, consider:
   - Temporarily reducing replication factor to maintain quorum
   - Read-only mode to prevent data inconsistency
4. Alert on-call engineer for immediate attention
5. Document incident and recovery actions

### HighNodeCountVariation
**Severity:** Warning  
**Description:** Node count changed by more than 30% in the last 5 minutes.

**Remediation Steps:**
1. Check cluster membership: `curl http://<node-ip>:8080/admin/members`
2. Verify if nodes were intentionally added/removed
3. Check for network partitions or split-brain scenarios
4. Review membership logs: `grep "membership" /var/log/blob-storage/*.log`
5. If unexpected, investigate network issues or configuration changes

## Replication Alerts

### ReplicationQuorumFailure
**Severity:** Critical  
**Description:** Replication quorum failures detected.

**Remediation Steps:**
1. Check replication status: `curl http://<node-ip>:8080/replication/status`
2. Verify network connectivity between nodes
3. Check TLS/mTLS certificates: `openssl x509 -in /data/certs/*.crt -text -noout`
4. Review replication logs: `grep "replication" /var/log/blob-storage/*.log | tail -50`
5. Manually trigger repair worker if needed: `curl -X POST http://<node-ip>:8080/admin/repair/trigger`
6. Monitor replication recovery: `watch -n 5 'curl -s http://<node-ip>:8080/replication/status | jq'`

### HighReplicationLatency
**Severity:** Warning  
**Description:** P99 replication latency exceeds 10 seconds.

**Remediation Steps:**
1. Check network latency: `ping <remote-node-ip>`, `traceroute <remote-node-ip>`
2. Check node resource usage: CPU, memory, disk I/O
3. Verify replication factor configuration: `curl http://<node-ip>:8080/admin/cluster/status | jq .replicationFactor`
4. Consider reducing replication factor temporarily if network is slow
5. Check for large blobs causing slow replication: `curl http://<node-ip>:8080/admin/storage/stats`
6. Review and optimize replication batch size if configurable

### ReplicationFailureRate
**Severity:** Critical  
**Description:** Replication failure rate exceeds 0.1 failures/second.

**Remediation Steps:**
1. Check replication error logs: `grep -i "replication.*error" /var/log/blob-storage/*.log`
2. Verify network connectivity and firewall rules
3. Check TLS certificate validity: `openssl x509 -in /data/certs/*.crt -checkend 2592000`
4. Test manual replication: `curl -X PUT http://<remote-node>:8080/internal/replicate/<hash>`
5. Check for disk space issues on target nodes
6. Verify hash ring consistency: `curl http://<node-ip>:8080/admin/ring/status`

### UnderReplicatedBlobs
**Severity:** Warning  
**Description:** More than 100 blobs are under-replicated.

**Remediation Steps:**
1. Check under-replicated blob count: `curl http://<node-ip>:8080/admin/replication/stats | jq .underReplicated`
2. Manually trigger repair worker: `curl -X POST http://<node-ip>:8080/admin/repair/trigger`
3. Verify repair worker is running: `ps aux | grep repair`
4. Check repair worker logs: `grep "repair" /var/log/blob-storage/*.log | tail -100`
5. If repair worker is not catching up, check for blocked nodes or network issues
6. Consider temporarily increasing repair worker frequency

### ReplicationLag
**Severity:** Warning  
**Description:** Replication lag exceeds 5 minutes.

**Remediation Steps:**
1. Check replication lag metrics: `curl http://<node-ip>:9090/metrics | grep replication_lag`
2. Identify lagging nodes: `curl http://<node-ip>:8080/admin/replication/stats | jq .lagByNode`
3. Check network connectivity to lagging nodes
4. Verify node resources (CPU, memory, disk I/O)
5. Consider throttling writes temporarily if replication cannot keep up
6. Monitor lag recovery: `watch -n 5 'curl -s http://<node-ip>:9090/metrics | grep replication_lag'`

## Storage Alerts

### DiskSpaceLow
**Severity:** Critical  
**Description:** Disk usage exceeds 85%.

**Remediation Steps:**
1. Check disk usage: `df -h /data`
2. Identify large files/directories: `du -sh /data/* | sort -h | tail -20`
3. Check for old backups: `ls -lh /data/backups/`
4. Clean up old backups if retention allows: `find /data/backups -mtime +7 -delete`
5. Consider enabling cold storage tiering if configured
6. Check for orphaned blobs: `curl http://<node-ip>:8080/admin/storage/orphans`
7. Alert on-call if cleanup cannot free sufficient space

### DiskSpaceCritical
**Severity:** Critical  
**Description:** Disk usage exceeds 95%.

**Remediation Steps:**
1. **IMMEDIATE ACTION REQUIRED**
2. Check disk usage: `df -h /data`
3. Emergency cleanup: Remove old backups, logs, temp files
4. If possible, add more storage or migrate data
5. Consider read-only mode to prevent new writes: `curl -X POST http://<node-ip>:8080/admin/readonly/enable`
6. Alert on-call engineer immediately
7. Document incident and recovery actions

### HighStorageOperationLatency
**Severity:** Warning  
**Description:** P99 storage operation latency exceeds 2 seconds.

**Remediation Steps:**
1. Check disk I/O: `iostat -x 1 10`
2. Check for disk fragmentation (if applicable)
3. Verify disk health: `smartctl -a /dev/<disk>`
4. Check for concurrent operations causing contention
5. Consider optimizing storage backend configuration
6. Check for network storage issues if using network-attached storage

### StorageErrorRate
**Severity:** Warning  
**Description:** Storage error rate exceeds 0.05 errors/second.

**Remediation Steps:**
1. Check storage error logs: `grep -i "storage.*error" /var/log/blob-storage/*.log`
2. Verify disk health: `smartctl -a /dev/<disk>`
3. Check filesystem integrity: `fsck -n /dev/<disk>` (on unmounted filesystem)
4. Verify permissions: `ls -la /data`
5. Check for I/O errors: `dmesg | grep -i "i/o error"`
6. Consider replacing disk if hardware issues detected

## API Alerts

### HighAPIErrorRate
**Severity:** Critical  
**Description:** API error rate exceeds 5%.

**Remediation Steps:**
1. Check API error logs: `grep -i "error" /var/log/blob-storage/api.log | tail -50`
2. Identify error types: `curl http://<node-ip>:9090/metrics | grep api_errors_by_type`
3. Check upstream dependencies (storage, metadata, replication)
4. Verify API key authentication is working: `curl -H "Authorization: Bearer <key>" http://<node-ip>:8080/blobs`
5. Check for rate limiting issues
6. Review recent code deployments or configuration changes
7. Scale horizontally if high load is causing errors

### HighAPIRequestLatency
**Severity:** Warning  
**Description:** P99 API request latency exceeds 1 second.

**Remediation Steps:**
1. Check API latency by endpoint: `curl http://<node-ip>:9090/metrics | grep api_request_duration`
2. Identify slow endpoints
3. Check downstream dependencies (storage, metadata, replication)
4. Verify node resources (CPU, memory, disk I/O)
5. Check for database query performance if using SQL backend
6. Consider caching frequently accessed data
7. Optimize slow endpoints based on profiling data

### APIRequestRateSpike
**Severity:** Warning  
**Description:** API request rate increased by 3x compared to 15 minutes ago.

**Remediation Steps:**
1. Verify if spike is expected (scheduled job, user activity)
2. Check for DDoS attack: Review request patterns, IP addresses
3. Enable rate limiting if not already enabled: `curl -X POST http://<node-ip>:8080/admin/ratelimit/enable`
4. Check for misbehaving clients: `curl http://<node-ip>:9090/metrics | grep api_requests_by_client`
5. Scale horizontally if legitimate traffic spike
6. Monitor and document unusual traffic patterns

### LowAPIThroughput
**Severity:** Warning  
**Description:** API request rate below 1 request/second.

**Remediation Steps:**
1. Verify if low throughput is expected
2. Check if API is accessible: `curl http://<node-ip>:8080/health`
3. Check for upstream issues (load balancer, network)
4. Verify API key authentication is not blocking requests
5. Check for client-side issues if applicable
6. Review application logs for errors

## Metadata Alerts

### MetadataStoreErrors
**Severity:** Critical  
**Description:** Metadata store error rate exceeds 0.01 errors/second.

**Remediation Steps:**
1. Check metadata store error logs: `grep -i "metadata.*error" /var/log/blob-storage/*.log`
2. Verify database connectivity if using external database
3. Check disk space for metadata database: `df -h /data`
4. Verify database integrity: `bolt integrity /data/metadata.db` (if using BoltDB)
5. Check for database locks or deadlocks
6. Restart metadata store if errors persist: `systemctl restart blob-storage`

### MetadataStoreLatency
**Severity:** Warning  
**Description:** P99 metadata operation latency exceeds 0.5 seconds.

**Remediation Steps:**
1. Check metadata operation latency: `curl http://<node-ip>:9090/metrics | grep metadata_operation_duration`
2. Identify slow operations (get, put, delete, list)
3. Check database query performance
4. Verify disk I/O performance for database files
5. Consider optimizing database indexes or queries
6. Check for database locks or contention

## Security Alerts

### HighAuthenticationFailures
**Severity:** Warning  
**Description:** Authentication failure rate exceeds 1 failure/second.

**Remediation Steps:**
1. Check authentication failure logs: `grep -i "auth.*fail" /var/log/blob-storage/*.log | tail -50`
2. Identify source IPs of failures: `grep -i "auth.*fail" /var/log/blob-storage/*.log | awk '{print $NF}' | sort | uniq -c | sort -rn`
3. Check for brute-force attacks
4. Review API key rotation schedule
5. Consider temporarily blocking suspicious IPs if attack is detected
6. Verify API key configuration: `curl http://<node-ip>:8080/admin/auth/keys`

### CertificateExpiring
**Severity:** Warning  
**Description:** Certificate expires within 30 days.

**Remediation Steps:**
1. Check certificate expiration: `openssl x509 -in /data/certs/*.crt -noout -dates`
2. Rotate certificate: `curl -X POST http://<node-ip>:8080/admin/certs/rotate`
3. Verify new certificate is in use: `openssl s_client -connect <node-ip>:8080 -showcerts`
4. Update certificate in load balancer if applicable
5. Restart services to pick up new certificate: `systemctl restart blob-storage`
6. Monitor for certificate-related errors after rotation

### CertificateExpired
**Severity:** Critical  
**Description:** Certificate has expired.

**Remediation Steps:**
1. **IMMEDIATE ACTION REQUIRED**
2. Check certificate expiration: `openssl x509 -in /data/certs/*.crt -noout -dates`
3. Generate new certificate immediately: `curl -X POST http://<node-ip>:8080/admin/certs/rotate`
4. Restart services: `systemctl restart blob-storage`
5. Verify service is working: `curl -k https://<node-ip>:8080/health`
6. Update all nodes in cluster with new certificate
7. Alert on-call engineer
8. Document incident and recovery actions

## Hash Ring Alerts

### HashRingImbalance
**Severity:** Warning  
**Description:** Hash ring has >30% imbalance between nodes.

**Remediation Steps:**
1. Check hash ring distribution: `curl http://<node-ip>:8080/admin/ring/distribution`
2. Verify virtual node count per physical node
3. Check for nodes with unusual key distribution
4. Rebalance hash ring if possible: `curl -X POST http://<node-ip>:8080/admin/ring/rebalance`
5. Verify rebalancing improves distribution
6. Monitor key distribution after rebalancing

### HashRingNodeCountMismatch
**Severity:** Warning  
**Description:** Hash ring node count doesn't match actual cluster node count.

**Remediation Steps:**
1. Check hash ring node count: `curl http://<node-ip>:8080/admin/ring/status | jq .nodeCount`
2. Check actual cluster membership: `curl http://<node-ip>:8080/admin/members | jq .members | length`
3. Verify membership gossip is working correctly
4. Check membership logs: `grep "membership" /var/log/blob-storage/*.log | tail -50`
5. Manually refresh hash ring if needed: `curl -X POST http://<node-ip>:8080/admin/ring/refresh`
6. Monitor hash ring consistency after refresh

## General Troubleshooting Commands

```bash
# Check cluster status
curl http://<node-ip>:8080/admin/cluster/status

# Check node health
curl http://<node-ip>:8080/health

# View metrics
curl http://<node-ip>:9090/metrics

# Check logs
tail -f /var/log/blob-storage/*.log

# Check disk usage
df -h /data

# Check process status
systemctl status blob-storage

# Restart service
systemctl restart blob-storage

# Check network connectivity
ping <remote-node-ip>
curl http://<remote-node-ip>:8080/health
```

