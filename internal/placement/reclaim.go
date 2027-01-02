package placement

import (
	"slices"
	"strings"
	"time"

	"github.com/VedantGuptaX/gpulease/api/v1alpha1"
)

// Held is a live lease that a reclaim could take.
type Held struct {
	v1alpha1.ReclaimTarget
	Cluster, Resource string
	Granted           time.Time
	Protected         bool
}

func rank(h Held) int {
	switch {
	case h.Protected:
		return 3
	case h.Environment == "dev":
		return 0
	case h.Environment == "test":
		return 1
	}
	return 2
}

// Pick chooses the leases to take so that the request fits one cluster: dev first,
// then test, protected environments last, newest first. A forced reclaim never
// picks a protected one. It returns nothing if no cluster can be made to fit.
func Pick(clusters []v1alpha1.GPUCluster, leases []v1alpha1.GPULeaseSpec, held []Held, request v1alpha1.GPURequestSpec, force bool, now time.Time) (string, []Held) {
	candidates := slices.Clone(held)
	slices.SortFunc(candidates, func(a, b Held) int {
		if d := rank(a) - rank(b); d != 0 {
			return d
		}
		if c := b.Granted.Compare(a.Granted); c != 0 {
			return c
		}
		return strings.Compare(a.Namespace+"/"+a.Lease, b.Namespace+"/"+b.Lease)
	})
	var best string
	var chosen []Held
	for _, c := range clusters {
		if (request.Cluster != "" && c.Name != request.Cluster) || now.Sub(c.Status.LastHeartbeat.Time) > StaleAfter {
			continue
		}
		need := int64(request.Count) - Available(c, request.Resource, leases)
		var take []Held
		for _, h := range candidates {
			if need > 0 && h.Cluster == c.Name && h.Resource == request.Resource && !(force && h.Protected) {
				take, need = append(take, h), need-int64(h.Count)
			}
		}
		if need > 0 || len(take) == 0 {
			continue
		}
		// prefer to disturb less important work, then fewer leases
		worst, bestWorst := rank(take[len(take)-1]), 0
		if len(chosen) > 0 {
			bestWorst = rank(chosen[len(chosen)-1])
		}
		if chosen == nil || worst < bestWorst || (worst == bestWorst && (len(take) < len(chosen) || (len(take) == len(chosen) && c.Name < best))) {
			best, chosen = c.Name, take
		}
	}
	return best, chosen
}
