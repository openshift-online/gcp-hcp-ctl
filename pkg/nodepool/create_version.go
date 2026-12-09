package nodepool

import (
	"context"
	"fmt"

	"github.com/openshift-online/gcp-hcp-ctl/pkg/platformapi"
	gcpv1 "github.com/openshift-online/gecko/platform-api/api/public/v1"
	utilversion "k8s.io/apimachinery/pkg/util/version"
)

// resolveCreateVersion turns a release line into a concrete NodePool target.
// Nodes must not start ahead of the control plane: use its observed version,
// or its resolved installation target before initial version feedback exists.
// The API continues to receive the exact release its NodePool schema requires.
func resolveCreateVersion(ctx context.Context, client *platformapi.Client, clusterName, requested, channelGroup string) (string, error) {
	cluster, err := client.ResolveCluster(ctx, clusterName)
	if err != nil {
		return "", fmt.Errorf("resolving nodepool version: %w", err)
	}
	controlPlane := cluster.Spec.Release.Version
	if observed := cluster.Status.HostedClusterResult; observed != nil && observed.Version != "" {
		controlPlane = observed.Version
	}
	limit, err := utilversion.ParseSemantic(controlPlane)
	if err != nil {
		return "", fmt.Errorf("cluster %q does not yet have a resolved exact version; retry nodepool creation after the control-plane version is resolved", clusterName)
	}
	catalog, err := client.Versions().List(ctx)
	if err != nil {
		return "", fmt.Errorf("resolving nodepool version %q: %w", requested, err)
	}
	eligible := make([]gcpv1.Version, 0, len(catalog.Items))
	for _, release := range catalog.Items {
		version, err := utilversion.ParseSemantic(release.Name)
		if err == nil && !limit.LessThan(version) {
			eligible = append(eligible, release)
		}
	}
	selected, err := platformapi.SelectVersion(eligible, requested, channelGroup)
	if err != nil {
		return "", fmt.Errorf("resolving nodepool version %q at or below control-plane version %q: %w", requested, controlPlane, err)
	}
	return selected, nil
}
