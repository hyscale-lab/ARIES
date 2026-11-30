// Package cube places tool sandboxes as CubeSandbox microVMs. The Cube API
// creates and removes sandboxes from templates; commands and archives go
// through each sandbox's envd, reached through CubeProxy.
package cube

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/deployment"
	"github.com/hyscale-lab/aries/pkg/runner"
	"github.com/sirupsen/logrus"
)

const (
	// nameKey carries the runtime name ARIES chose, which Cube does not take.
	nameKey = "aries.name"
	// envdPort is the port CubeProxy routes to each sandbox's envd.
	envdPort = 49983
	// removalWait bounds how long Stop waits for Cube to report a deleted
	// sandbox absent.
	removalWait = 30 * time.Second
)

type Options struct {
	// APIURL is the Cube API, such as http://cube-host:3000.
	APIURL string
	// ProxyAddress is CubeProxy's host:port.
	ProxyAddress string
	// CA is the PEM root CA CubeProxy's certificate chains to.
	CA []byte
	// Templates maps a task image to the Cube template built from it. Only
	// Create needs it; the bridge executes in sandboxes it does not create.
	Templates map[string]string
	// TimeoutSeconds is Cube's own lifetime for a sandbox.
	TimeoutSeconds int
	Logger         *logrus.Logger
}

// Manager implements deployment.Deployment and the bridge's execution
// backend for Cube sandboxes.
type Manager struct {
	options Options
	api     *http.Client
	envd    *http.Client

	mu       sync.Mutex
	sandbox  map[string]*sandboxAccess
	apiBase  *url.URL
	envdHost func(id, domain string) string
}

// sandboxAccess is what commands need about a sandbox: its envd domain and
// the image environment its main process runs with.
type sandboxAccess struct {
	domain string
	env    map[string]string
}

func New(options Options) (*Manager, error) {
	base, err := url.Parse(options.APIURL)
	if err != nil || base.Host == "" || base.Scheme != "http" && base.Scheme != "https" {
		return nil, errors.New("Cube API URL must be an http or https URL")
	}
	if _, _, err := net.SplitHostPort(options.ProxyAddress); err != nil {
		return nil, fmt.Errorf("CubeProxy address: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(options.CA) {
		return nil, errors.New("Cube CA holds no PEM certificate")
	}
	if options.TimeoutSeconds <= 0 {
		options.TimeoutSeconds = 86400
	}
	if options.Logger == nil {
		options.Logger = logrus.New()
	}
	options.Templates = maps.Clone(options.Templates)
	dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
	// Every sandbox's envd is behind one CubeProxy, which routes by the TLS
	// server name and Host, so every connection dials the proxy.
	envd := &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, options.ProxyAddress)
		},
		TLSClientConfig:     &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
		ForceAttemptHTTP2:   true,
		TLSHandshakeTimeout: 15 * time.Second,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     90 * time.Second,
	}
	return &Manager{
		options: options,
		api:     &http.Client{Timeout: 60 * time.Second},
		envd:    &http.Client{Transport: envd},
		sandbox: map[string]*sandboxAccess{},
		apiBase: base,
		envdHost: func(id, domain string) string {
			return strconv.Itoa(envdPort) + "-" + id + "." + domain
		},
	}, nil
}

// BridgeBackend names the bridge execution backend for Cube sandboxes.
func (manager *Manager) BridgeBackend() string { return "cube" }

// sandboxDetail is the Cube API's view of one sandbox.
type sandboxDetail struct {
	SandboxID  string            `json:"sandboxID"`
	TemplateID string            `json:"templateID"`
	Alias      string            `json:"alias"`
	Domain     string            `json:"domain"`
	CPUMilli   int               `json:"cpuMilli"`
	MemoryMB   int               `json:"memoryMB"`
	Metadata   map[string]string `json:"metadata"`
	State      string            `json:"state"`
}

// apiError is a Cube API response with a status ARIES did not expect.
type apiError struct {
	status int
	body   string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("Cube API status %d: %s", e.status, e.body)
}

func (manager *Manager) call(ctx context.Context, method, path string, body, result any) (int, error) {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		reader = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, manager.apiBase.JoinPath(path).String(), reader)
	if err != nil {
		return 0, err
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := manager.api.Do(request)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	content, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if err != nil {
		return response.StatusCode, err
	}
	if response.StatusCode/100 != 2 {
		return response.StatusCode, &apiError{status: response.StatusCode, body: strings.TrimSpace(string(content))}
	}
	if result != nil && len(content) != 0 {
		if err := json.Unmarshal(content, result); err != nil {
			return response.StatusCode, fmt.Errorf("decode Cube API response: %w", err)
		}
	}
	return response.StatusCode, nil
}

// detail returns the sandbox, or found false when Cube reports it absent.
func (manager *Manager) detail(ctx context.Context, id string) (sandboxDetail, bool, error) {
	if !validID(id) {
		return sandboxDetail{}, false, fmt.Errorf("invalid Cube sandbox ID %q", id)
	}
	var detail sandboxDetail
	status, err := manager.call(ctx, http.MethodGet, "sandboxes/"+id, nil, &detail)
	if status == http.StatusNotFound {
		return sandboxDetail{}, false, nil
	}
	if err != nil {
		return sandboxDetail{}, false, fmt.Errorf("inspect Cube sandbox %s: %w", id, err)
	}
	return detail, true, nil
}

func validID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// validateRequest rejects what a Cube sandbox cannot honor, before anything
// is created, and returns the request's template.
func (manager *Manager) validateRequest(request deployment.Request) (string, error) {
	if request.Name == "" || strings.ContainsAny(request.Name, "\x00\r\n") {
		return "", errors.New("Cube deployment requires a runtime name")
	}
	template := manager.options.Templates[request.Image]
	if template == "" {
		return "", fmt.Errorf("no Cube template is configured for image %q (sandbox.deployment.cube.templates)", request.Image)
	}
	// The template's own command keeps the sandbox running; ARIES's sandbox
	// asks for the same thing.
	if request.Entrypoint != nil && !slices.Equal(append(slices.Clone(request.Entrypoint), request.Args...), []string{"/bin/sleep", "infinity"}) {
		return "", errors.New("Cube sandboxes run their template's command; only /bin/sleep infinity is supported")
	}
	switch {
	case request.ServicePort != 0 || request.InternalPort != 0 || len(request.NetworkAliases) != 0:
		return "", errors.New("Cube sandboxes do not support task services")
	case len(request.Mounts) != 0 || len(request.ImageVolumes) != 0:
		return "", errors.New("Cube sandboxes do not support mounts or image volumes")
	case request.GPUs != 0:
		return "", errors.New("Cube sandboxes do not support GPUs")
	case request.StorageMB != 0:
		return "", errors.New("Cube sandboxes do not support storage limits; the template fixes the disk")
	}
	for _, entry := range request.Env {
		if key, _, ok := strings.Cut(entry, "="); !ok || !validEnvName(key) || strings.ContainsRune(entry, 0) {
			return "", fmt.Errorf("invalid Cube sandbox environment entry %q", key)
		}
	}
	return template, nil
}

// Create starts a sandbox from the image's template. A Cube sandbox runs from
// creation; Start only confirms it. When the response is lost, the sandbox is
// found again by the runtime name in its metadata.
func (manager *Manager) Create(ctx context.Context, request deployment.Request) (string, error) {
	template, err := manager.validateRequest(request)
	if err != nil {
		return "", err
	}
	metadata := maps.Clone(request.Labels)
	if metadata == nil {
		metadata = map[string]string{}
	}
	metadata[nameKey] = request.Name
	env := map[string]string{}
	for _, entry := range request.Env {
		key, value, _ := strings.Cut(entry, "=")
		env[key] = value
	}
	var created struct {
		SandboxID string `json:"sandboxID"`
		Domain    string `json:"domain"`
	}
	status, err := manager.call(ctx, http.MethodPost, "sandboxes", map[string]any{
		"templateID": template, "timeout": manager.options.TimeoutSeconds,
		"metadata": metadata, "envVars": env,
	}, &created)
	if err != nil {
		var refused *apiError
		if errors.As(err, &refused) && refused.status/100 == 4 {
			// The API refused the request, so nothing was created.
			return "", fmt.Errorf("create Cube sandbox: %w", err)
		}
		return manager.recoverCreate(request.Name, fmt.Errorf("create Cube sandbox (status %d): %w", status, err))
	}
	if !validID(created.SandboxID) {
		return manager.recoverCreate(request.Name, fmt.Errorf("Cube API returned sandbox ID %q", created.SandboxID))
	}
	manager.remember(created.SandboxID, created.Domain)
	return created.SandboxID, nil
}

// recoverCreate looks for a sandbox a failed create may still have made.
func (manager *Manager) recoverCreate(name string, cause error) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var sandboxes []sandboxDetail
	if _, err := manager.call(ctx, http.MethodGet, "sandboxes", nil, &sandboxes); err != nil {
		return "", errors.Join(cause, deployment.ErrAllocationUnconfirmed, fmt.Errorf("list Cube sandboxes: %w", err))
	}
	for _, sandbox := range sandboxes {
		if sandbox.Metadata[nameKey] == name && validID(sandbox.SandboxID) {
			return sandbox.SandboxID, cause
		}
	}
	// A create still in flight could appear later, so absence is unconfirmed.
	return "", errors.Join(cause, deployment.ErrAllocationUnconfirmed)
}

func (manager *Manager) remember(id, domain string) {
	if domain == "" {
		return
	}
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if access := manager.sandbox[id]; access != nil {
		access.domain = domain
		return
	}
	manager.sandbox[id] = &sandboxAccess{domain: domain}
}

// Validate confirms the sandbox runs from the request's template with its
// CPU and memory, and carries the request's identity, before ARIES uses it.
func (manager *Manager) Validate(ctx context.Context, id string, request deployment.Request, secrets [][]byte) error {
	template, err := manager.validateRequest(request)
	if err != nil {
		return err
	}
	detail, found, err := manager.detail(ctx, id)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("Cube sandbox %s is absent", id)
	}
	if detail.State != "running" {
		return fmt.Errorf("Cube sandbox %s is %s, not running", id, detail.State)
	}
	if detail.Alias != template && detail.TemplateID != template {
		return fmt.Errorf("Cube sandbox %s runs template %s (%s), not %s", id, detail.Alias, detail.TemplateID, template)
	}
	if detail.Metadata[nameKey] != request.Name {
		return fmt.Errorf("Cube sandbox %s is named %q, not %q", id, detail.Metadata[nameKey], request.Name)
	}
	for key, value := range request.Labels {
		if detail.Metadata[key] != value {
			return fmt.Errorf("Cube sandbox %s metadata %s is %q, not %q", id, key, detail.Metadata[key], value)
		}
	}
	// A template fixes CPU and memory, so a request that names them must match.
	if request.CPU != nil && detail.CPUMilli != int(*request.CPU*1000+0.5) {
		return fmt.Errorf("Cube sandbox %s has %d CPU millicores, but %g CPUs were requested; build a template with them", id, detail.CPUMilli, *request.CPU)
	}
	if request.MemoryMB != nil && detail.MemoryMB != *request.MemoryMB {
		return fmt.Errorf("Cube sandbox %s has %d MB of memory, but %d MB were requested; build a template with it", id, detail.MemoryMB, *request.MemoryMB)
	}
	for _, secret := range secrets {
		if len(secret) == 0 {
			continue
		}
		for key, value := range detail.Metadata {
			if bytes.Contains([]byte(key+"="+value), secret) {
				return fmt.Errorf("Cube sandbox %s metadata exposes a secret", id)
			}
		}
		for _, entry := range request.Env {
			if bytes.Contains([]byte(entry), secret) {
				return fmt.Errorf("Cube sandbox %s environment exposes a secret", id)
			}
		}
	}
	manager.remember(id, detail.Domain)
	return nil
}

// ValidateBridgeTarget confirms the bridge's target is the running sandbox
// ARIES created for that run, task and runtime name.
func (manager *Manager) ValidateBridgeTarget(ctx context.Context, target core.BridgeTarget) error {
	if target.Backend != manager.BridgeBackend() {
		return fmt.Errorf("bridge target backend %q is not cube", target.Backend)
	}
	detail, found, err := manager.detail(ctx, target.RuntimeID)
	if err != nil {
		return err
	}
	if !found || detail.State != "running" {
		return fmt.Errorf("bridge target Cube sandbox %s is not running", target.RuntimeID)
	}
	for key, want := range map[string]string{"aries.managed": "true", "aries.run": target.RunID, "aries.task": target.TaskID, nameKey: target.SandboxID} {
		if detail.Metadata[key] != want {
			return fmt.Errorf("bridge target Cube sandbox %s metadata %s is %q, not %q", target.RuntimeID, key, detail.Metadata[key], want)
		}
	}
	manager.remember(target.RuntimeID, detail.Domain)
	return nil
}

// Start confirms the sandbox runs; a Cube sandbox runs from creation.
func (manager *Manager) Start(ctx context.Context, id string) error {
	running, err := manager.Running(ctx, id)
	if err != nil {
		return err
	}
	if !running {
		return fmt.Errorf("Cube sandbox %s is not running", id)
	}
	return nil
}

func (manager *Manager) Running(ctx context.Context, id string) (bool, error) {
	detail, found, err := manager.detail(ctx, id)
	if err != nil {
		return false, err
	}
	return found && detail.State == "running", nil
}

// LogsStream writes nothing: a Cube sandbox's main process is its template's
// sleep, whose output envd does not keep.
func (manager *Manager) LogsStream(ctx context.Context, id string, _, _ io.Writer) error {
	_, found, err := manager.detail(ctx, id)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("Cube sandbox %s: %w", id, runner.ErrNotFound)
	}
	return nil
}

func (manager *Manager) Logs(ctx context.Context, id string, _ int) ([]byte, error) {
	return nil, manager.LogsStream(ctx, id, io.Discard, io.Discard)
}

// Address is unsupported: Cube sandboxes serve no task services to ARIES.
func (manager *Manager) Address(context.Context, string, int) (string, error) {
	return "", errors.New("Cube sandboxes do not publish service addresses")
}

// Stop deletes the sandbox and confirms Cube reports it absent; deleting an
// absent sandbox succeeds.
func (manager *Manager) Stop(ctx context.Context, id string) error {
	if !validID(id) {
		return fmt.Errorf("invalid Cube sandbox ID %q", id)
	}
	status, err := manager.call(ctx, http.MethodDelete, "sandboxes/"+id, nil, nil)
	if err != nil && status != http.StatusNotFound {
		return fmt.Errorf("delete Cube sandbox %s: %w", id, err)
	}
	deadline := time.Now().Add(removalWait)
	for {
		_, found, err := manager.detail(ctx, id)
		if err != nil {
			return fmt.Errorf("confirm Cube sandbox %s removal: %w", id, err)
		}
		if !found {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("Cube sandbox %s remains after removal", id)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	manager.mu.Lock()
	delete(manager.sandbox, id)
	manager.mu.Unlock()
	return nil
}

// Close releases idle connections; it removes no sandbox.
func (manager *Manager) Close() error {
	manager.api.CloseIdleConnections()
	manager.envd.CloseIdleConnections()
	return nil
}
