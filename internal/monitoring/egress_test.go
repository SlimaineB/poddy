package monitoring

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestWorkspaceEgress(t *testing.T) {
	var queries []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query().Get("query")
		queries = append(queries, query)
		result := []any{}
		switch {
		case strings.Contains(query, "poddy_workspace_network_bytes_total"):
			result = append(result, map[string]any{
				"metric": map[string]string{
					"remote_service": "s3", "remote_endpoint": "alice.s3.eu-west-3.amazonaws.com", "bucket": "alice",
					"direction": "egress", "protocol": "tcp", "port": "443", "confidence": "high",
				},
				"value": []any{1700000000, "1024"},
			})
		case strings.Contains(query, "poddy_workspace_network_connections_total"):
			result = append(result, map[string]any{
				"metric": map[string]string{
					"remote_service": "s3", "remote_endpoint": "alice.s3.eu-west-3.amazonaws.com", "bucket": "alice",
					"protocol": "tcp", "port": "443", "confidence": "high",
				},
				"value": []any{1700000000, "3"},
			})
		case strings.Contains(query, "poddy_workspace_storage_mount_info"):
			result = append(result, map[string]any{
				"metric": map[string]string{
					"workspace": "alice", "pvc": "poddy-alice", "volume": "pv-alice", "server": "fs-123.efs.eu-west-3.amazonaws.com",
					"path": "/", "fstype": "nfs4", "storage_service": "efs", "access_mode": "ReadWriteMany",
					"provisioner": "efs.csi.aws.com",
				},
				"value": []any{1700000000, "1"},
			})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "success",
			"data": map[string]any{
				"resultType": "vector",
				"result":     result,
			},
		})
	}))
	defer server.Close()

	client, err := NewPrometheusClient(server.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	egress, err := client.WorkspaceEgress(context.Background(), "alice", "1h")
	if err != nil {
		t.Fatal(err)
	}
	if !egress.Available || len(egress.Network) != 1 || len(egress.Mounts) != 1 {
		t.Fatalf("egress = %+v", egress)
	}
	network := egress.Network[0]
	if network.Bucket != "alice" || network.Bytes != 1024 || network.Connections != 3 || network.Direction != "egress" {
		t.Fatalf("network = %+v", network)
	}
	if network.BytesPerSecond != 1024.0/3600.0 {
		t.Fatalf("bytes per second = %v", network.BytesPerSecond)
	}
	if egress.Mounts[0].Service != "efs" || egress.Mounts[0].PVC != "poddy-alice" {
		t.Fatalf("mount = %+v", egress.Mounts[0])
	}
	if len(queries) != 3 {
		t.Fatalf("queries = %d", len(queries))
	}
	for _, query := range queries {
		if !strings.Contains(query, `workspace="alice"`) {
			t.Fatalf("query does not filter workspace: %s", query)
		}
		if strings.Contains(query, "poddy_workspace_network_") && !strings.Contains(query, `remote_service!=""`) {
			t.Fatalf("network query does not filter empty remote service: %s", query)
		}
		if strings.Contains(query, "poddy_workspace_storage_mount_info") && !strings.Contains(query, `storage_service!=""`) {
			t.Fatalf("mount query does not filter empty storage service: %s", query)
		}
	}
}

func TestWorkspaceEgressEmpty(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "success",
			"data":   map[string]any{"resultType": "vector", "result": []any{}},
		})
	}))
	defer server.Close()
	client, err := NewPrometheusClient(server.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	egress, err := client.WorkspaceEgress(context.Background(), "alice", "1h")
	if err != nil {
		t.Fatal(err)
	}
	if egress.Available || !strings.Contains(egress.Reason, "No egress data") {
		t.Fatalf("egress = %+v", egress)
	}
}

func TestWorkspaceEgressInvalidRange(t *testing.T) {
	client, err := NewPrometheusClient("http://prometheus.example", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.WorkspaceEgress(context.Background(), "alice", "0s"); err == nil {
		t.Fatal("expected invalid range error")
	}
}

func TestWorkspaceEgressPrometheusUnavailable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	client, err := NewPrometheusClient(server.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	egress, err := client.WorkspaceEgress(context.Background(), "alice", "1h")
	if err == nil {
		t.Fatal("expected error")
	}
	if egress.Available || egress.Reason != "Prometheus is unavailable" {
		t.Fatalf("egress = %+v", egress)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("query took too long")
	}
}

func TestAggregateEgressGroupsByServiceAndBucket(t *testing.T) {
	network := []EgressNetwork{
		{Service: "s3", Bucket: "data", Endpoint: "data.s3.eu-west-3.amazonaws.com", Direction: "egress", Bytes: 1000, Connections: 2, Confidence: "high"},
		{Service: "s3", Bucket: "data", Endpoint: "data.s3.eu-west-3.amazonaws.com", Direction: "egress", Bytes: 500, Connections: 1, Confidence: "medium"},
		{Service: "s3", Bucket: "data", Endpoint: "data.s3.eu-west-3.amazonaws.com", Direction: "ingress", Bytes: 200, Confidence: "low"},
		{Service: "https", Endpoint: "api.example.com", Direction: "egress", Bytes: 300, Connections: 1, Confidence: "high"},
	}
	mounts := []EgressMount{{Service: "efs", Bucket: "shared"}}

	summary, groups := aggregateEgress(network, mounts, time.Hour)
	if summary.Bytes != 2000 || summary.IngressBytes != 200 || summary.EgressBytes != 1800 {
		t.Fatalf("summary bytes = %+v", summary)
	}
	if summary.Connections != 4 || summary.Endpoints != 2 || summary.Services != 3 || summary.Buckets != 2 || summary.Mounts != 1 {
		t.Fatalf("summary counts = %+v", summary)
	}
	if summary.BytesPerSecond != 2000.0/3600.0 {
		t.Fatalf("summary rate = %v", summary.BytesPerSecond)
	}
	if len(groups) != 2 {
		t.Fatalf("groups = %+v", groups)
	}
	first := groups[0]
	if first.Service != "s3" || first.Bucket != "data" || first.Bytes != 1700 || first.Endpoints != 1 || first.Confidence != "high" {
		t.Fatalf("s3 group = %+v", first)
	}
	if first.IngressBytes != 200 || first.EgressBytes != 1500 || first.Connections != 3 {
		t.Fatalf("s3 direction/connections = %+v", first)
	}
	if groups[1].Service != "https" || groups[1].Bytes != 300 {
		t.Fatalf("https group = %+v", groups[1])
	}
}
