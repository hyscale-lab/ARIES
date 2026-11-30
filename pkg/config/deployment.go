package config

import (
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// DeploymentConfig selects placement independently of the component identity.
type DeploymentConfig struct {
	Backend    string                      `json:"backend"`
	Docker     *DockerDeploymentConfig     `json:"docker,omitempty"`
	Kubernetes *KubernetesDeploymentConfig `json:"kubernetes,omitempty"`
	Cube       *CubeDeploymentConfig       `json:"cube,omitempty"`
}

// CubeDeploymentConfig places sandboxes as CubeSandbox microVMs, reached
// through the Cube API and, for commands, each sandbox's envd behind
// CubeProxy. It applies to sandbox.deployment only; the harness and bridge
// stay on Docker or Kubernetes.
type CubeDeploymentConfig struct {
	// APIURL is the Cube API, such as http://cube-host:3000.
	APIURL string `json:"api_url"`
	// ProxyAddress is CubeProxy's host:port; it defaults to the API's host on
	// port 443.
	ProxyAddress string `json:"proxy_address,omitempty"`
	// CAFile is the PEM root CA CubeProxy's certificate chains to.
	CAFile string `json:"ca_file"`
	// Templates maps each task image to the Cube template, an alias or ID,
	// built from it. A template fixes the sandbox's CPU and memory.
	Templates map[string]string `json:"templates"`
	// TimeoutSeconds is Cube's own lifetime for a sandbox, after which Cube
	// removes it: a backstop for sandboxes ARIES failed to remove. It
	// defaults to 86400.
	TimeoutSeconds int `json:"timeout_seconds,omitempty"`
	// MetricsURL is scripts/testbed/cube-exporter.py's /metrics on the Cube
	// node, which reads each sandbox's cgroup there. Without it the sandboxes
	// are not measured.
	MetricsURL string `json:"metrics_url,omitempty"`
}

type DockerDeploymentConfig struct {
	Socket string `json:"socket,omitempty"`
	// PrometheusURL, set on sandbox.deployment only, reads every runtime's
	// measurements from Prometheus, which scrapes the ARIES chart's standalone
	// cAdvisor on the Docker host, instead of from the Docker stats API. That is
	// how the Kubernetes backend is measured, so the two can be compared.
	PrometheusURL string `json:"prometheus_url,omitempty"`
}

// KubernetesDeploymentConfig places a component's runtimes as pods. ARIES
// reaches the cluster through kubectl and whatever context that resolves.
type KubernetesDeploymentConfig struct {
	// Namespace holds every pod and policy ARIES creates. It defaults to "aries"
	// and must be the same for harness, sandbox and bridge.
	Namespace string `json:"namespace,omitempty"`
	// NodeSelector pins pods to nodes carrying every listed label, such as
	// aries/role=worker, which k8s/create-cluster.sh sets on the workers.
	// Empty leaves pods unpinned.
	NodeSelector map[string]string `json:"node_selector,omitempty"`
	// PodCIDR and ServiceCIDR name the cluster's own networks, which a
	// network-allowed sandbox is kept off. They apply to sandbox.deployment.
	PodCIDR     string `json:"pod_cidr,omitempty"`
	ServiceCIDR string `json:"service_cidr,omitempty"`
	// PrometheusURL is the Prometheus server pod resource measurements are read
	// from, reachable from where ARIES runs. It applies to sandbox.deployment;
	// without it, measurements are reported as unsupported.
	PrometheusURL string `json:"prometheus_url,omitempty"`
	// ServiceAccount lets the bridge pod exec into sandbox pods. It applies to
	// bridge.deployment and defaults to "aries-bridge", which the chart creates.
	ServiceAccount string `json:"service_account,omitempty"`
	// ImagePullSecret names a registry credential in Namespace.
	ImagePullSecret string `json:"image_pull_secret,omitempty"`
	// Images maps an image ARIES builds locally, such as versions.bridge.image,
	// to the reference the cluster pulls it by.
	Images map[string]string `json:"images,omitempty"`
	// RuntimeClass names the RuntimeClass sandbox pods run under, such as
	// gvisor or kata, which k8s/install-sandbox-runtimes.sh installs. Empty
	// keeps the node's default runtime. It applies to sandbox.deployment.
	RuntimeClass string `json:"runtime_class,omitempty"`
	// AgentSandbox creates each sandbox as an agent-sandbox Sandbox object,
	// whose controller creates the pod, instead of creating the pod directly.
	// It applies to sandbox.deployment.
	AgentSandbox bool `json:"agent_sandbox,omitempty"`
	// WarmPool, with AgentSandbox, claims each sandbox from a warm pool the
	// run creates, holding this many ready pods per distinct pod spec. Pooled
	// pods exist before their task and are named by the pool; see
	// docs/implementation/kubernetes.md. Zero creates each sandbox. It applies
	// to sandbox.deployment.
	WarmPool int `json:"warm_pool,omitempty"`
}

// runtimeClassName is the DNS-subdomain grammar RuntimeClass names follow.
var runtimeClassName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]{0,251}[a-z0-9])?$`)

// NormalizeDeployment applies compatibility defaults and validates placement.
// It does no I/O and also supports configurations constructed by command callers.
// Calling it repeatedly preserves the normalized configuration.
func (c *Config) NormalizeDeployment() error {
	if c.Sandbox.Type != "" && c.Sandbox.Type != "docker" {
		return fmt.Errorf("sandbox.type: unsupported legacy value %q", c.Sandbox.Type)
	}
	if c.Sandbox.Type == "docker" && c.Sandbox.Deployment.Backend != "" && c.Sandbox.Deployment.Backend != "docker" {
		return fmt.Errorf("sandbox.type conflicts with sandbox.deployment.backend %q", c.Sandbox.Deployment.Backend)
	}
	if err := c.Harness.Deployment.normalize("harness.deployment"); err != nil {
		return err
	}
	if err := c.Sandbox.Deployment.normalize("sandbox.deployment"); err != nil {
		return err
	}
	if c.Harness.Deployment.Backend == "cube" {
		return fmt.Errorf("harness.deployment: backend cube applies only to sandbox.deployment")
	}
	if c.Harness.Deployment.Backend == "docker" && c.Sandbox.Deployment.Backend == "docker" && c.Harness.Deployment.Docker.Socket != c.Sandbox.Deployment.Docker.Socket {
		return fmt.Errorf("harness.deployment.docker.socket and sandbox.deployment.docker.socket must select the same local Docker daemon")
	}
	if c.Bridge.Mode == "" {
		c.Bridge.Mode = "managed"
	}
	if c.Bridge.Mode == "embedded" {
		return fmt.Errorf("bridge.mode embedded is no longer supported; migrate to mode managed with bridge.deployment.backend docker")
	}
	if c.Bridge.Mode != "managed" {
		return fmt.Errorf("bridge.mode %q is unsupported; use managed", c.Bridge.Mode)
	}
	if err := c.Bridge.Deployment.normalize("bridge.deployment"); err != nil {
		return err
	}
	if c.Bridge.Deployment.Backend == "cube" {
		return fmt.Errorf("bridge.deployment: backend cube applies only to sandbox.deployment")
	}
	// A Cube sandbox runs outside the harness's backend; the harness and the
	// bridge it dials still share one.
	if c.Sandbox.Deployment.Backend == "cube" && c.Harness.Deployment.Backend != c.Bridge.Deployment.Backend {
		return fmt.Errorf("with a cube sandbox, harness.deployment and bridge.deployment must use the same backend")
	}
	if c.Bridge.Deployment.Backend == "docker" && c.Sandbox.Deployment.Backend == "docker" && c.Bridge.Deployment.Docker.Socket != c.Sandbox.Deployment.Docker.Socket {
		return fmt.Errorf("bridge.deployment.docker.socket and sandbox.deployment.docker.socket must select the same local Docker daemon")
	}
	for _, placement := range []struct {
		path string
		cfg  *DeploymentConfig
	}{{"harness.deployment", &c.Harness.Deployment}, {"bridge.deployment", &c.Bridge.Deployment}} {
		if placement.cfg.Docker != nil && placement.cfg.Docker.PrometheusURL != "" && placement.cfg != c.RunDeployment() {
			return fmt.Errorf("%s.docker: prometheus_url applies only to %s", placement.path, c.runDeploymentPath())
		}
	}
	if err := c.normalizeKubernetes(); err != nil {
		return err
	}
	c.Sandbox.Type = ""
	return nil
}

// normalizeKubernetes checks the one composition the Kubernetes provider
// supports: all three components in a single namespace. The bridge pod execs
// into sandbox pods and harness pods dial the bridge pod, so a component left
// on Docker or in another namespace could not be reached.
func (c *Config) normalizeKubernetes() error {
	placements := []struct {
		path string
		cfg  *DeploymentConfig
	}{{"harness.deployment", &c.Harness.Deployment}, {"sandbox.deployment", &c.Sandbox.Deployment}, {"bridge.deployment", &c.Bridge.Deployment}}
	if c.Sandbox.Deployment.Backend == "cube" {
		placements = slices.Delete(placements, 1, 2)
	}
	selected := 0
	for _, placement := range placements {
		if placement.cfg.Backend == "kubernetes" {
			selected++
		}
	}
	if selected == 0 {
		return nil
	}
	if selected != len(placements) {
		return fmt.Errorf("harness, sandbox and bridge must all use the kubernetes deployment backend together")
	}
	run := c.RunDeployment()
	namespace := run.Kubernetes.Namespace
	for _, placement := range placements {
		k := placement.cfg.Kubernetes
		if k.Namespace != namespace {
			return fmt.Errorf("%s.kubernetes.namespace must match %s.kubernetes.namespace %q", placement.path, c.runDeploymentPath(), namespace)
		}
		if placement.cfg != &c.Sandbox.Deployment && (k.PodCIDR != "" || k.ServiceCIDR != "") {
			return fmt.Errorf("%s.kubernetes: pod_cidr and service_cidr apply only to sandbox.deployment", placement.path)
		}
		if placement.cfg != run && k.PrometheusURL != "" {
			return fmt.Errorf("%s.kubernetes: prometheus_url applies only to %s", placement.path, c.runDeploymentPath())
		}
		if placement.cfg != &c.Bridge.Deployment && k.ServiceAccount != "" {
			return fmt.Errorf("%s.kubernetes: service_account applies only to bridge.deployment", placement.path)
		}
		if placement.cfg != &c.Sandbox.Deployment && (k.RuntimeClass != "" || k.AgentSandbox || k.WarmPool != 0) {
			return fmt.Errorf("%s.kubernetes: runtime_class, agent_sandbox and warm_pool apply only to sandbox.deployment", placement.path)
		}
	}
	if c.Sandbox.Deployment.Backend != "kubernetes" {
		if c.Bridge.Deployment.Kubernetes.ServiceAccount == "" {
			c.Bridge.Deployment.Kubernetes.ServiceAccount = "aries-bridge"
		}
		return nil
	}
	if k := c.Sandbox.Deployment.Kubernetes; k.WarmPool < 0 || k.WarmPool > 0 && !k.AgentSandbox {
		return fmt.Errorf("sandbox.deployment.kubernetes.warm_pool must be nonnegative and needs agent_sandbox")
	}
	if class := c.Sandbox.Deployment.Kubernetes.RuntimeClass; class != "" && !runtimeClassName.MatchString(class) {
		return fmt.Errorf("sandbox.deployment.kubernetes.runtime_class %q is not a Kubernetes object name", class)
	}
	if c.Bridge.Deployment.Kubernetes.ServiceAccount == "" {
		c.Bridge.Deployment.Kubernetes.ServiceAccount = "aries-bridge"
	}
	return nil
}

// RunDeployment is the deployment configuration that owns the run's shared
// placement and measurement: the sandbox's, or, with a Cube sandbox, the
// harness's, which the bridge shares.
func (c *Config) RunDeployment() *DeploymentConfig {
	if c.Sandbox.Deployment.Backend == "cube" {
		return &c.Harness.Deployment
	}
	return &c.Sandbox.Deployment
}

func (c *Config) runDeploymentPath() string {
	if c.Sandbox.Deployment.Backend == "cube" {
		return "harness.deployment"
	}
	return "sandbox.deployment"
}

func (d *DeploymentConfig) normalize(path string) error {
	if d.Backend == "" {
		if d.Docker != nil || d.Kubernetes != nil || d.Cube != nil {
			return fmt.Errorf("%s.backend is required with backend options", path)
		}
		d.Backend = "docker"
	}
	if d.Backend != "cube" && d.Cube != nil {
		return fmt.Errorf("%s.cube does not apply to backend %s", path, d.Backend)
	}
	switch d.Backend {
	case "cube":
		if d.Docker != nil || d.Kubernetes != nil {
			return fmt.Errorf("%s: only cube options apply to backend cube", path)
		}
		return d.Cube.normalize(path + ".cube")
	case "kubernetes":
		if d.Docker != nil {
			return fmt.Errorf("%s.docker does not apply to backend kubernetes", path)
		}
		if d.Kubernetes == nil {
			d.Kubernetes = &KubernetesDeploymentConfig{}
		}
		if d.Kubernetes.Namespace == "" {
			d.Kubernetes.Namespace = "aries"
		}
		for _, cidr := range []string{d.Kubernetes.PodCIDR, d.Kubernetes.ServiceCIDR} {
			if cidr == "" {
				continue
			}
			if _, err := netip.ParsePrefix(cidr); err != nil {
				return fmt.Errorf("%s.kubernetes: %q is not a CIDR", path, cidr)
			}
		}
		if address := d.Kubernetes.PrometheusURL; address != "" {
			u, err := url.Parse(address)
			if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
				return fmt.Errorf("%s.kubernetes.prometheus_url must be an http or https URL", path)
			}
		}
		for local, remote := range d.Kubernetes.Images {
			if strings.TrimSpace(local) == "" || strings.TrimSpace(remote) == "" || strings.ContainsAny(local+remote, " \t\r\n\x00") {
				return fmt.Errorf("%s.kubernetes.images entries must map one image reference to another", path)
			}
		}
	case "docker":
		if d.Kubernetes != nil {
			return fmt.Errorf("%s.kubernetes does not apply to backend docker", path)
		}
		socket := ""
		if d.Docker != nil {
			socket = d.Docker.Socket
		}
		if socket == "" {
			socket = "/var/run/docker.sock"
		}
		if strings.HasPrefix(socket, "unix://") {
			u, err := url.Parse(socket)
			if err != nil || u.Host != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
				return fmt.Errorf("%s.docker.socket must be a local absolute Unix socket path", path)
			}
			socket = u.Path
		}
		if !filepath.IsAbs(socket) || strings.ContainsAny(socket, "\x00\r\n") || strings.TrimSpace(socket) != socket || filepath.Clean(socket) == "/" {
			return fmt.Errorf("%s.docker.socket must be a local absolute Unix socket path", path)
		}
		prometheus := ""
		if d.Docker != nil {
			prometheus = d.Docker.PrometheusURL
		}
		if prometheus != "" {
			u, err := url.Parse(prometheus)
			if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
				return fmt.Errorf("%s.docker.prometheus_url must be an http or https URL", path)
			}
		}
		d.Docker = &DockerDeploymentConfig{Socket: filepath.Clean(socket), PrometheusURL: prometheus}
	default:
		return fmt.Errorf("%s.backend %q is unsupported", path, d.Backend)
	}
	return nil
}

func (c *CubeDeploymentConfig) normalize(path string) error {
	if c == nil {
		return fmt.Errorf("%s is required with backend cube", path)
	}
	api, err := url.Parse(c.APIURL)
	if err != nil || api.Host == "" || api.Scheme != "http" && api.Scheme != "https" || api.User != nil || api.RawQuery != "" || api.Fragment != "" {
		return fmt.Errorf("%s.api_url must be an http or https URL", path)
	}
	c.APIURL = strings.TrimRight(c.APIURL, "/")
	if c.ProxyAddress == "" {
		c.ProxyAddress = net.JoinHostPort(api.Hostname(), "443")
	}
	if host, port, err := net.SplitHostPort(c.ProxyAddress); err != nil || host == "" || port == "" {
		return fmt.Errorf("%s.proxy_address must be host:port", path)
	}
	if c.CAFile == "" || strings.ContainsAny(c.CAFile, "\x00\r\n") {
		return fmt.Errorf("%s.ca_file must name CubeProxy's root CA", path)
	}
	if len(c.Templates) == 0 {
		return fmt.Errorf("%s.templates must map each task image to a Cube template", path)
	}
	for image, template := range c.Templates {
		if strings.TrimSpace(image) == "" || strings.TrimSpace(template) == "" || strings.ContainsAny(image+template, " \t\r\n\x00") {
			return fmt.Errorf("%s.templates entries must map one image reference to one template", path)
		}
	}
	if c.TimeoutSeconds < 0 {
		return fmt.Errorf("%s.timeout_seconds must be positive", path)
	}
	if c.TimeoutSeconds == 0 {
		c.TimeoutSeconds = 86400
	}
	if c.MetricsURL != "" {
		metrics, err := url.Parse(c.MetricsURL)
		if err != nil || metrics.Host == "" || metrics.Scheme != "http" && metrics.Scheme != "https" || metrics.User != nil || metrics.Fragment != "" {
			return fmt.Errorf("%s.metrics_url must be an http or https URL", path)
		}
	}
	return nil
}
