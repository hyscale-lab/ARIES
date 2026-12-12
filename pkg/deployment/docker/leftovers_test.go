package docker

import (
	"context"
	"reflect"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
)

type leftoverClient struct {
	dockerClient
	containers       []container.Summary
	networks         []network.Summary
	containerOptions client.ContainerListOptions
	networkOptions   client.NetworkListOptions
}

func (f *leftoverClient) ContainerList(_ context.Context, options client.ContainerListOptions) (client.ContainerListResult, error) {
	f.containerOptions = options
	return client.ContainerListResult{Items: f.containers}, nil
}

func (f *leftoverClient) NetworkList(_ context.Context, options client.NetworkListOptions) (client.NetworkListResult, error) {
	f.networkOptions = options
	return client.NetworkListResult{Items: f.networks}, nil
}

// leftoverDaemon holds two runs' containers and networks, one container that
// ARIES did not label, and the default bridge. It ignores the list filters, as
// a daemon that ignored them would; cleanup checks the labels again.
func leftoverDaemon() *leftoverClient {
	run1 := map[string]string{"aries.managed": "true", "aries.run": "run-1"}
	run2 := map[string]string{"aries.managed": "true", "aries.run": "run-2"}
	return &leftoverClient{
		containers: []container.Summary{
			{ID: "c2", Names: []string{"/aries-sandbox-b"}, Labels: run1, State: container.StateExited},
			{ID: "c1", Names: []string{"/aries-hermes-a"}, Labels: run1, State: container.StateRunning},
			{ID: "c3", Names: []string{"/other"}, Labels: run2},
			{ID: "c4", Names: []string{"/not-aries"}, Labels: map[string]string{"aries.run": "run-1"}},
		},
		networks: []network.Summary{
			{Network: network.Network{ID: "n1", Name: "aries-net-1", Labels: run1}},
			{Network: network.Network{ID: "n3", Name: "aries-net-3", Labels: run2}},
			{Network: network.Network{ID: "n2", Name: "bridge"}},
		},
	}
}

func TestRunLeftoversListOnlyTheRunsContainersAndNetworks(t *testing.T) {
	fake := leftoverDaemon()
	manager := &Manager{client: fake}
	containers, networks, err := manager.RunLeftovers(context.Background(), "run-1")
	if err != nil {
		t.Fatal(err)
	}
	if want := []Leftover{{ID: "c1", Name: "aries-hermes-a", Run: "run-1"}, {ID: "c2", Name: "aries-sandbox-b", Run: "run-1"}}; !reflect.DeepEqual(containers, want) {
		t.Fatalf("containers=%v", containers)
	}
	if want := []Leftover{{ID: "n1", Name: "aries-net-1", Run: "run-1"}}; !reflect.DeepEqual(networks, want) {
		t.Fatalf("networks=%v", networks)
	}
	filters := make(client.Filters).Add("label", "aries.managed=true", "aries.run=run-1")
	if !fake.containerOptions.All || !reflect.DeepEqual(fake.containerOptions.Filters, filters) || !reflect.DeepEqual(fake.networkOptions.Filters, filters) {
		t.Fatalf("container options=%+v network options=%+v", fake.containerOptions, fake.networkOptions)
	}
}

func TestRunLeftoversOfEveryRunListOnlyWhatARIESLabelled(t *testing.T) {
	fake := leftoverDaemon()
	manager := &Manager{client: fake}
	containers, networks, err := manager.RunLeftovers(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if want := []Leftover{{ID: "c1", Name: "aries-hermes-a", Run: "run-1"}, {ID: "c2", Name: "aries-sandbox-b", Run: "run-1"}, {ID: "c3", Name: "other", Run: "run-2"}}; !reflect.DeepEqual(containers, want) {
		t.Fatalf("containers=%v", containers)
	}
	if want := []Leftover{{ID: "n1", Name: "aries-net-1", Run: "run-1"}, {ID: "n3", Name: "aries-net-3", Run: "run-2"}}; !reflect.DeepEqual(networks, want) {
		t.Fatalf("networks=%v", networks)
	}
	filters := make(client.Filters).Add("label", "aries.managed=true")
	if !fake.containerOptions.All || !reflect.DeepEqual(fake.containerOptions.Filters, filters) || !reflect.DeepEqual(fake.networkOptions.Filters, filters) {
		t.Fatalf("container options=%+v network options=%+v", fake.containerOptions, fake.networkOptions)
	}
}

func TestRunLeftoversRejectAnInvalidRunID(t *testing.T) {
	manager := &Manager{client: &leftoverClient{}}
	if _, _, err := manager.RunLeftovers(context.Background(), "../run"); err == nil {
		t.Fatal("an invalid run ID was accepted")
	}
}
