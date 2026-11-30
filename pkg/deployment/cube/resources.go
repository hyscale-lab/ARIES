package cube

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hyscale-lab/aries/pkg/core"
)

// Cube reports nothing per sandbox, so a sandbox's CPU and memory come from
// scripts/testbed/cube-exporter.py on the Cube node, which reads the cgroup
// Cube runs the sandbox's VMM in. The exporter knows sandboxes by ID only;
// which run, task and component one belongs to is in its Cube metadata, so
// the source lists sandboxes from the Cube API, but only when the exporter
// reports an ID it has not classified.

const (
	cpuMetric    = "aries_cube_sandbox_cpu_usage_seconds_total"
	memoryMetric = "aries_cube_sandbox_memory_working_set_bytes"
	// resourceFailureBudget is how many consecutive failed samples are reported
	// as missing readings before one is returned: a Sample error ends the
	// monitor's loop for the rest of the run.
	resourceFailureBudget = 3
	// unknownSandboxRetry is how long an unclassified ID waits before the
	// sandboxes are listed again for it.
	unknownSandboxRetry = 15 * time.Second
	maxMetricsBytes     = 8 << 20
)

// ResourceOptions scope one source to the sandboxes of a run's tasks.
type ResourceOptions struct {
	APIURL     string
	MetricsURL string
	RunID      string
	TaskIDs    []string
}

// ResourceSource reads the run's sandboxes from the Cube node's exporter.
type ResourceSource struct {
	api     *http.Client
	apiBase *url.URL
	metrics string
	runID   string
	tasks   map[string]struct{}
	now     func() time.Time

	mu           sync.Mutex
	failures     int
	known        map[string]resourceTarget
	unknownUntil map[string]time.Time
}

type resourceTarget struct {
	name, taskID, component string
	limit                   uint64
}

func NewResourceSource(options ResourceOptions) (*ResourceSource, error) {
	base, err := url.Parse(options.APIURL)
	if err != nil || base.Host == "" || base.Scheme != "http" && base.Scheme != "https" {
		return nil, errors.New("Cube API URL must be an http or https URL")
	}
	metrics, err := url.Parse(options.MetricsURL)
	if err != nil || metrics.Host == "" || metrics.Scheme != "http" && metrics.Scheme != "https" {
		return nil, errors.New("Cube metrics URL must be an http or https URL")
	}
	if options.RunID == "" || len(options.TaskIDs) == 0 {
		return nil, errors.New("Cube resource source requires a run ID and task IDs")
	}
	tasks := make(map[string]struct{}, len(options.TaskIDs))
	for _, id := range options.TaskIDs {
		if id == "" {
			return nil, errors.New("Cube resource task ID is empty")
		}
		tasks[id] = struct{}{}
	}
	return &ResourceSource{
		api: &http.Client{Timeout: 20 * time.Second}, apiBase: base, metrics: metrics.String(),
		runID: options.RunID, tasks: tasks, now: time.Now,
		known: map[string]resourceTarget{}, unknownUntil: map[string]time.Time{},
	}, nil
}

func (source *ResourceSource) Close() error {
	source.api.CloseIdleConnections()
	return nil
}

// BaselineGracePeriod implements monitor.BaselineTolerantSource: a sample
// whose request failed reports no sandbox, which must not reset its baseline.
func (source *ResourceSource) BaselineGracePeriod() int { return resourceFailureBudget + 1 }

// Sample reads every sandbox on the Cube node and keeps this run's.
func (source *ResourceSource) Sample(ctx context.Context) ([]core.ResourceReading, error) {
	readings, err := source.sample(ctx)
	source.mu.Lock()
	defer source.mu.Unlock()
	if err != nil {
		source.failures++
		if source.failures <= resourceFailureBudget && ctx.Err() == nil {
			return nil, nil
		}
		return nil, err
	}
	source.failures = 0
	return readings, nil
}

func (source *ResourceSource) sample(ctx context.Context) ([]core.ResourceReading, error) {
	cpu, memory, observed, err := source.read(ctx)
	if err != nil {
		return nil, err
	}
	if err := source.identify(ctx, cpu); err != nil {
		return nil, err
	}
	source.mu.Lock()
	defer source.mu.Unlock()
	readings := make([]core.ResourceReading, 0, len(cpu))
	for id, seconds := range cpu {
		target, owned := source.known[id]
		usage, hasMemory := memory[id]
		if !owned || !hasMemory || seconds < 0 || usage < 0 {
			continue
		}
		readings = append(readings, core.ResourceReading{
			Scope: "task", RunID: source.runID, TaskID: target.taskID, Component: target.component,
			RuntimeID: id, RuntimeName: target.name, ObservedAt: observed,
			CPUUsageNanoseconds: uint64(math.Round(seconds * 1e9)), MemoryUsageBytes: uint64(usage), MemoryLimitBytes: target.limit,
		})
	}
	sort.Slice(readings, func(i, j int) bool {
		if readings[i].TaskID != readings[j].TaskID {
			return readings[i].TaskID < readings[j].TaskID
		}
		if readings[i].Component != readings[j].Component {
			return readings[i].Component < readings[j].Component
		}
		return readings[i].RuntimeID < readings[j].RuntimeID
	})
	return readings, nil
}

// read fetches the exporter's metrics. The exporter reads the cgroups when
// asked, so the response time is the observation time.
func (source *ResourceSource) read(ctx context.Context) (cpu, memory map[string]float64, observed time.Time, err error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, source.metrics, nil)
	if err != nil {
		return nil, nil, time.Time{}, err
	}
	response, err := source.api.Do(request)
	if err != nil {
		return nil, nil, time.Time{}, fmt.Errorf("read Cube sandbox metrics: %w", err)
	}
	defer response.Body.Close()
	observed = source.now().UTC()
	if response.StatusCode != http.StatusOK {
		return nil, nil, time.Time{}, fmt.Errorf("read Cube sandbox metrics: status %d", response.StatusCode)
	}
	cpu, memory, err = parseMetrics(io.LimitReader(response.Body, maxMetricsBytes))
	if err != nil {
		return nil, nil, time.Time{}, fmt.Errorf("read Cube sandbox metrics: %w", err)
	}
	return cpu, memory, observed, nil
}

// parseMetrics reads the exporter's two series, keyed by sandbox ID.
func parseMetrics(body io.Reader) (cpu, memory map[string]float64, err error) {
	cpu, memory = map[string]float64{}, map[string]float64{}
	scanner := bufio.NewScanner(body)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, rest, found := strings.Cut(line, `{sandbox_id="`)
		if !found {
			continue
		}
		id, value, found := strings.Cut(rest, `"} `)
		if !found || !validID(id) {
			return nil, nil, fmt.Errorf("malformed sample %q", line)
		}
		number, err := strconv.ParseFloat(strings.Fields(value)[0], 64)
		if err != nil || math.IsNaN(number) || math.IsInf(number, 0) {
			return nil, nil, fmt.Errorf("malformed value in %q", line)
		}
		switch name {
		case cpuMetric:
			cpu[id] = number
		case memoryMetric:
			memory[id] = number
		}
	}
	return cpu, memory, scanner.Err()
}

// identify lists the Cube sandboxes once when the exporter reports an ID that
// is neither known nor waiting out a retry.
func (source *ResourceSource) identify(ctx context.Context, reported map[string]float64) error {
	now := source.now()
	source.mu.Lock()
	pending := false
	for id := range reported {
		if _, owned := source.known[id]; !owned && now.After(source.unknownUntil[id]) {
			pending = true
			break
		}
	}
	source.mu.Unlock()
	if !pending {
		return nil
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, source.apiBase.JoinPath("sandboxes").String(), nil)
	if err != nil {
		return err
	}
	response, err := source.api.Do(request)
	if err != nil {
		return fmt.Errorf("list Cube sandboxes: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("list Cube sandboxes: status %d", response.StatusCode)
	}
	var sandboxes []sandboxDetail
	if err := json.NewDecoder(io.LimitReader(response.Body, maxMetricsBytes)).Decode(&sandboxes); err != nil {
		return fmt.Errorf("decode Cube sandbox list: %w", err)
	}
	source.mu.Lock()
	defer source.mu.Unlock()
	for _, sandbox := range sandboxes {
		metadata := sandbox.Metadata
		component := metadata["aries.component"]
		_, task := source.tasks[metadata["aries.task"]]
		if metadata["aries.managed"] != "true" || metadata["aries.run"] != source.runID || !task ||
			component != "sandbox" && component != "evaluation-sandbox" || !validID(sandbox.SandboxID) {
			continue
		}
		var limit uint64
		if sandbox.MemoryMB > 0 {
			limit = uint64(sandbox.MemoryMB) << 20
		}
		source.known[sandbox.SandboxID] = resourceTarget{name: metadata[nameKey], taskID: metadata["aries.task"], component: component, limit: limit}
		delete(source.unknownUntil, sandbox.SandboxID)
	}
	for id := range reported {
		if _, owned := source.known[id]; !owned {
			source.unknownUntil[id] = now.Add(unknownSandboxRetry)
		}
	}
	return nil
}
