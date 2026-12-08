package docker

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/moby/moby/client"
)

// Leftover is a container or network that ARIES labelled with a run.
type Leftover struct {
	ID   string
	Name string
	Run  string
}

// RunLeftovers lists what carries runID on the daemon, or what any run left if
// runID is empty: containers, running or stopped, and networks that ARIES
// labelled. A run removes them as it ends; these are what a Runner that
// stopped without cleaning up left, for Stop and StopNetwork. Labels are
// checked again on what the daemon returns.
func (manager *Manager) RunLeftovers(ctx context.Context, runID string) ([]Leftover, []Leftover, error) {
	labels := []string{"aries.managed=true"}
	if runID != "" {
		if err := validateIdentity("run", runID); err != nil {
			return nil, nil, err
		}
		labels = append(labels, "aries.run="+runID)
	}
	ours := func(values map[string]string) bool {
		return values["aries.managed"] == "true" && (runID == "" || values["aries.run"] == runID)
	}
	filters := make(client.Filters).Add("label", labels...)
	containers, err := manager.client.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: filters})
	if err != nil {
		return nil, nil, fmt.Errorf("list the run's containers: %w", err)
	}
	var runtimes []Leftover
	for _, summary := range containers.Items {
		if !ours(summary.Labels) || summary.ID == "" {
			continue
		}
		name := summary.ID
		if len(summary.Names) > 0 {
			name = strings.TrimPrefix(summary.Names[0], "/")
		}
		runtimes = append(runtimes, Leftover{ID: summary.ID, Name: name, Run: summary.Labels["aries.run"]})
	}
	listed, err := manager.client.NetworkList(ctx, client.NetworkListOptions{Filters: filters})
	if err != nil {
		return nil, nil, fmt.Errorf("list the run's networks: %w", err)
	}
	var networks []Leftover
	for _, summary := range listed.Items {
		if !ours(summary.Labels) || summary.ID == "" {
			continue
		}
		networks = append(networks, Leftover{ID: summary.ID, Name: summary.Name, Run: summary.Labels["aries.run"]})
	}
	byName := func(items []Leftover) func(int, int) bool {
		return func(i, j int) bool { return items[i].Name < items[j].Name }
	}
	sort.Slice(runtimes, byName(runtimes))
	sort.Slice(networks, byName(networks))
	return runtimes, networks, nil
}
