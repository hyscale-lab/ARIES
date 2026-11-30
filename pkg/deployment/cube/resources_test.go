package cube

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestResourceSourceReadsTheRunsSandboxesFromTheExporter(t *testing.T) {
	var lists, failMetrics atomic.Int32
	sandboxes := []sandboxDetail{
		{SandboxID: "agent", MemoryMB: 4096, Metadata: map[string]string{"aries.managed": "true", "aries.run": "run", "aries.task": "task", "aries.component": "sandbox", nameKey: "aries-agent"}},
		{SandboxID: "verify", MemoryMB: 4096, Metadata: map[string]string{"aries.managed": "true", "aries.run": "run", "aries.task": "task", "aries.component": "evaluation-sandbox", nameKey: "aries-verify"}},
		{SandboxID: "other-task", Metadata: map[string]string{"aries.managed": "true", "aries.run": "run", "aries.task": "other", "aries.component": "sandbox"}},
		{SandboxID: "other-run", Metadata: map[string]string{"aries.managed": "true", "aries.run": "old", "aries.task": "task", "aries.component": "sandbox"}},
	}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/sandboxes" {
			http.NotFound(w, r)
			return
		}
		lists.Add(1)
		_ = json.NewEncoder(w).Encode(sandboxes)
	}))
	defer api.Close()
	metrics := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failMetrics.Load() > 0 {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprintln(w, "# TYPE aries_cube_sandbox_cpu_usage_seconds_total counter")
		for _, id := range []string{"agent", "verify", "other-task", "other-run", "unmanaged"} {
			fmt.Fprintf(w, "%s{sandbox_id=%q} 1.5\n%s{sandbox_id=%q} 1048576\n", cpuMetric, id, memoryMetric, id)
		}
	}))
	defer metrics.Close()

	source, err := NewResourceSource(ResourceOptions{APIURL: api.URL, MetricsURL: metrics.URL + "/metrics", RunID: "run", TaskIDs: []string{"task"}})
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	readings, err := source.Sample(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// Sorted by task, then component.
	if len(readings) != 2 || readings[0].Component != "evaluation-sandbox" || readings[1].RuntimeID != "agent" {
		t.Fatalf("readings = %+v", readings)
	}
	agent := readings[1]
	if agent.TaskID != "task" || agent.RuntimeName != "aries-agent" || agent.CPUUsageNanoseconds != 1_500_000_000 ||
		agent.MemoryUsageBytes != 1<<20 || agent.MemoryLimitBytes != 4096<<20 || agent.ObservedAt.IsZero() {
		t.Fatalf("agent reading = %+v", agent)
	}
	// Known and recently unknown IDs are not listed again.
	if _, err := source.Sample(context.Background()); err != nil || lists.Load() != 1 {
		t.Fatalf("second sample listed %d times: %v", lists.Load(), err)
	}
	source.now = func() time.Time { return time.Now().Add(unknownSandboxRetry + time.Second) }
	if _, err := source.Sample(context.Background()); err != nil || lists.Load() != 2 {
		t.Fatalf("unknown IDs were not retried: %d, %v", lists.Load(), err)
	}

	// A few failed requests read as missing samples, then fail the source.
	failMetrics.Store(1)
	for range resourceFailureBudget {
		if readings, err := source.Sample(context.Background()); err != nil || readings != nil {
			t.Fatalf("absorbed failure = %v, %v", readings, err)
		}
	}
	if _, err := source.Sample(context.Background()); err == nil || !strings.Contains(err.Error(), "status 503") {
		t.Fatalf("failure past the budget = %v", err)
	}
}

func TestParseMetricsRejectsMalformedSamples(t *testing.T) {
	for _, body := range []string{
		cpuMetric + `{sandbox_id="a/b"} 1` + "\n",
		cpuMetric + `{sandbox_id="a"} NaN` + "\n",
		cpuMetric + `{sandbox_id="a"} x` + "\n",
	} {
		if _, _, err := parseMetrics(strings.NewReader(body)); err == nil {
			t.Errorf("parseMetrics(%q) succeeded", body)
		}
	}
	cpu, memory, err := parseMetrics(strings.NewReader("# HELP x\nunrelated_metric 3\n" + memoryMetric + `{sandbox_id="a"} 2 1700000000000` + "\n"))
	if err != nil || len(cpu) != 0 || memory["a"] != 2 {
		t.Fatalf("parseMetrics = %v, %v, %v", cpu, memory, err)
	}
}
