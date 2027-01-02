// Package placement decides which cluster a lease goes to.
package placement

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/VedantGuptaX/gpulease/api/v1alpha1"
)

// StaleAfter is how long a cluster may be silent before nothing new is placed on it.
const StaleAfter = 90 * time.Second

// Available is how many GPUs of a resource can still be leased in one cluster.
// A GPU is taken if it is leased or in use: usage by unmanaged namespaces comes on
// top of the leases, and managed namespaces count the larger of leased and used.
func Available(c v1alpha1.GPUCluster, resource string, leases []v1alpha1.GPULeaseSpec) int64 {
	var leased int64
	for _, l := range leases {
		if l.Cluster == c.Name && l.Resource == resource {
			leased += int64(l.Count)
		}
	}
	for _, p := range c.Status.Pools {
		if p.Resource == resource {
			return max(0, p.Total-p.External-max(leased, p.Used-p.External))
		}
	}
	return 0
}

// Choose returns the cluster for a request: among those with room, the one with
// the least left over, so larger requests keep somewhere to go.
func Choose(clusters []v1alpha1.GPUCluster, leases []v1alpha1.GPULeaseSpec, request v1alpha1.GPURequestSpec, now time.Time) (string, error) {
	sorted := slices.Clone(clusters)
	slices.SortFunc(sorted, func(a, b v1alpha1.GPUCluster) int { return strings.Compare(a.Name, b.Name) })
	var best string
	var bestFree int64
	var offline []string
	for _, c := range sorted {
		if request.Cluster != "" && c.Name != request.Cluster {
			continue
		}
		if now.Sub(c.Status.LastHeartbeat.Time) > StaleAfter {
			offline = append(offline, c.Name)
			continue
		}
		free := Available(c, request.Resource, leases)
		if free >= int64(request.Count) && (best == "" || free < bestFree) {
			best, bestFree = c.Name, free
		}
	}
	if best != "" {
		return best, nil
	}
	why := fmt.Sprintf("waiting for %d free %s", request.Count, request.Resource)
	if request.Cluster != "" {
		why += " on cluster " + request.Cluster
	} else {
		why += " in one cluster"
	}
	if len(offline) > 0 {
		why += " (not reporting: " + strings.Join(offline, ", ") + ")"
	}
	return "", fmt.Errorf("%s", why)
}
