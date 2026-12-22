package service

import (
	"context"
	"fmt"
	"os"

	"github.com/containerd/errdefs"
	"github.com/docker/docker/api/types/network"
	dockerclient "github.com/docker/docker/client"
)

// serviceConfig holds the console services' settings from the environment.
type serviceConfig struct {
	network string
}

// loadConfig reads DBTEST_DOCKER_NETWORK, the Docker network the services
// and local databases share, dbtest-net by default.
func loadConfig() serviceConfig {
	name := os.Getenv("DBTEST_DOCKER_NETWORK")
	if name == "" {
		name = "dbtest-net"
	}
	return serviceConfig{network: name}
}

// ensureNetwork creates the named network if it does not exist.
func ensureNetwork(ctx context.Context, docker *dockerclient.Client, name string) error {
	_, err := docker.NetworkInspect(ctx, name, network.InspectOptions{})
	if err == nil {
		return nil
	}
	if !errdefs.IsNotFound(err) {
		return fmt.Errorf("inspect network %s: %w", name, err)
	}
	if _, err := docker.NetworkCreate(ctx, name, network.CreateOptions{}); err != nil && !errdefs.IsConflict(err) {
		return fmt.Errorf("create network %s: %w", name, err)
	}
	return nil
}

// joinNetwork connects the container to the named network unless joined
// already lists it, and creates the network if it is missing.
func joinNetwork(ctx context.Context, docker *dockerclient.Client, name, containerName string, joined map[string]*network.EndpointSettings) error {
	if _, found := joined[name]; found {
		return nil
	}
	if err := ensureNetwork(ctx, docker, name); err != nil {
		return err
	}
	if err := docker.NetworkConnect(ctx, name, containerName, nil); err != nil {
		return fmt.Errorf("connect %s to %s: %w", containerName, name, err)
	}
	return nil
}
