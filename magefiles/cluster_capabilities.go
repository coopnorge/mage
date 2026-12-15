package main

import (
	"context"

	"github.com/coopnorge/mage/internal/kubernetes"
)

// UpdateClusterCapabilities refreshes internal/kubernetes/cluster-capabilities.yaml
// by querying each configured GKE cluster via kubectl for its control-plane
// Kubernetes version and served CRD API versions.
func UpdateClusterCapabilities(ctx context.Context) error {
	return kubernetes.UpdateClusterCapabilitiesFile(ctx, "internal/kubernetes/cluster-capabilities.yaml")
}
