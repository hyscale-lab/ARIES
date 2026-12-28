package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

const maxHealthBytes = 1 << 20

// HealthStatus is the subset of GET /api/health a session client needs.
// ProtocolVersion is the health-contract version, not the GCP wire version.
type HealthStatus struct {
	OK              bool     `json:"ok"`
	Status          string   `json:"status"`
	ProtocolVersion string   `json:"protocolVersion"`
	Capabilities    []string `json:"capabilities"`
	VoiceConfigured bool     `json:"voiceConfigured"`
	// RealtimeProvider and RealtimeInputSampleRate describe the Gateway's
	// default frontend; voice.ready remains authoritative for a session.
	RealtimeProvider        string          `json:"realtimeProvider"`
	RealtimeInputSampleRate int             `json:"realtimeInputSampleRate"`
	Raw                     json.RawMessage `json:"-"`
}

// Health reads GET <baseURL>/api/health. baseURL is the Gateway's http(s)
// origin. A non-empty token is sent as a Bearer header, which remote access
// requires; redirects and host proxies are refused.
func Health(ctx context.Context, baseURL string, token []byte) (HealthStatus, error) {
	parsed, err := url.Parse(baseURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil ||
		parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") {
		return HealthStatus{}, errors.New("invalid qwen-audio gateway endpoint")
	}
	if len(token) > 0 && !validToken(token) {
		return HealthStatus{}, errors.New("invalid qwen-audio gateway credential")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/api/health", nil)
	if err != nil {
		return HealthStatus{}, errors.New("construct qwen-audio gateway health request")
	}
	request.Header.Set("Accept", "application/json")
	if len(token) > 0 {
		request.Header.Set("Authorization", "Bearer "+string(token))
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	response, err := client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return HealthStatus{}, ctx.Err()
		}
		return HealthStatus{}, errors.New("qwen-audio gateway health request failed")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return HealthStatus{}, fmt.Errorf("qwen-audio gateway health returned HTTP %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxHealthBytes+1))
	if err != nil {
		if ctx.Err() != nil {
			return HealthStatus{}, ctx.Err()
		}
		return HealthStatus{}, errors.New("read qwen-audio gateway health response")
	}
	if len(data) > maxHealthBytes {
		return HealthStatus{}, errors.New("qwen-audio gateway health response exceeds size limit")
	}
	var status HealthStatus
	if err := json.Unmarshal(data, &status); err != nil {
		return HealthStatus{}, errors.New("invalid qwen-audio gateway health response")
	}
	status.Raw = data
	return status, nil
}
