package controller

import (
	"context"
	"slices"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/VedantGuptaX/gpulease/api/v1alpha1"
)

// appliedAnnotation records on a lease which extensions it has had, so none applies twice.
const appliedAnnotation = "gpulease.dev/extensions"

func ended(l v1alpha1.GPULease) bool {
	return l.Status.Phase == v1alpha1.LeaseExpired || l.Status.Phase == v1alpha1.LeaseReleased || l.Status.Phase == v1alpha1.LeaseReclaimed
}

func protected(environment string, policy v1alpha1.ApprovalPolicySpec) bool {
	list := policy.EmergencyReclaim.Force.ProtectedEnvironments
	if len(list) == 0 {
		list = []string{"prod"}
	}
	return slices.Contains(list, environment)
}

// age moves leases to Expiring and Expired. It updates leases in place and returns
// how long until the next change is due. A protected environment's lease is never
// expired: it stays Expiring, marked overdue, until its request is deleted.
func (r *PlacementReconciler) age(ctx context.Context, requests []v1alpha1.GPURequest, leases []v1alpha1.GPULease, reclaimAt map[types.NamespacedName]time.Time, policy v1alpha1.ApprovalPolicySpec, now time.Time) (time.Duration, error) {
	owner := map[types.NamespacedName]*v1alpha1.GPURequest{}
	for i := range requests {
		owner[types.NamespacedName{Namespace: requests[i].Namespace, Name: requests[i].Name}] = &requests[i]
	}
	var next time.Duration
	due := func(at time.Time) {
		if d := at.Sub(now); d > 0 && (next == 0 || d < next) {
			next = d
		}
	}
	for i := range leases {
		lease := &leases[i]
		request := owner[types.NamespacedName{Namespace: lease.Namespace, Name: lease.Spec.Request}]
		if request == nil || !metav1.IsControlledBy(lease, request) {
			continue
		}
		end := lease.Spec.ExpiresAt.Time
		taken, reclaiming := reclaimAt[types.NamespacedName{Namespace: lease.Namespace, Name: lease.Name}]
		phase, message := v1alpha1.LeaseActive, "granted on cluster "+lease.Spec.Cluster
		stamp := func(t time.Time) string { return t.UTC().Format(time.RFC3339) }
		switch {
		case ended(*lease):
			phase, message = lease.Status.Phase, "the lease ended"
			if phase == v1alpha1.LeaseReclaimed {
				message = "the lease was reclaimed"
			}
		case reclaiming && !now.Before(taken):
			phase, message = v1alpha1.LeaseReclaimed, "the lease was reclaimed"
		case !now.Before(end) && protected(request.Status.Environment, policy):
			phase, message = v1alpha1.LeaseExpiring, "overdue since "+stamp(end)+": "+request.Status.Environment+" work is left running; delete the request to release it"
		case !now.Before(end):
			phase, message = v1alpha1.LeaseExpired, "the lease ended"
		case reclaiming:
			phase, message = v1alpha1.LeaseExpiring, "will be reclaimed at "+stamp(taken)
			due(taken)
			due(end)
		case !now.Before(end.Add(-policy.ExpiryWarning.Duration)):
			phase, message = v1alpha1.LeaseExpiring, "ends at "+stamp(end)
			due(end)
		default:
			due(end.Add(-policy.ExpiryWarning.Duration))
		}
		if lease.Status.Phase != phase {
			lease.Status.Phase = phase
			if err := r.Status().Update(ctx, lease); err != nil {
				return 0, client.IgnoreNotFound(err)
			}
		}
		requestPhase := v1alpha1.RequestActive
		switch lease.Status.Phase {
		case v1alpha1.LeaseExpired, v1alpha1.LeaseReleased:
			requestPhase = v1alpha1.RequestExpired
		case v1alpha1.LeaseReclaimed:
			requestPhase = v1alpha1.RequestReclaimed
		}
		// a request not yet marked Active is handled by placement
		if (request.Status.Phase == v1alpha1.RequestActive || ended(*lease)) &&
			(request.Status.Phase != requestPhase || request.Status.Message != message) {
			request.Status.Phase, request.Status.Message = requestPhase, message
			if err := r.Status().Update(ctx, request); client.IgnoreNotFound(err) != nil {
				return 0, err
			}
		}
	}
	return next, nil
}

// extend applies approved extensions. One is refused if anybody is waiting for the
// same GPUs, or if the lease has already ended.
func (r *PlacementReconciler) extend(ctx context.Context, requests []v1alpha1.GPURequest, held map[types.NamespacedName]v1alpha1.GPULease, now time.Time) error {
	for i := range requests {
		extension := &requests[i]
		if extension.Spec.Extends == "" || extension.Status.Phase != v1alpha1.RequestQueued {
			continue
		}
		key := types.NamespacedName{Namespace: extension.Namespace, Name: extension.Spec.Extends}
		lease, ok := held[key]
		var original v1alpha1.GPURequest
		if err := r.Get(ctx, key, &original); client.IgnoreNotFound(err) != nil {
			return err
		}
		applied := strings.Contains(lease.Annotations[appliedAnnotation], string(extension.UID))
		var refusal string
		switch {
		case applied:
		case !ok || ended(lease) || !metav1.IsControlledBy(&lease, &original):
			refusal = "the lease has already ended"
		case slices.ContainsFunc(requests, func(o v1alpha1.GPURequest) bool {
			return o.Status.Phase == v1alpha1.RequestQueued && o.Spec.Extends == "" && o.Spec.Resource == lease.Spec.Resource &&
				(o.Spec.Cluster == "" || o.Spec.Cluster == lease.Spec.Cluster)
		}):
			refusal = "someone is waiting for " + lease.Spec.Resource
		default:
			from := lease.Spec.ExpiresAt.Time
			if from.Before(now) {
				from = now
			}
			lease.Spec.ExpiresAt = metav1.NewTime(from.Add(extension.Spec.Duration.Duration))
			if lease.Annotations == nil {
				lease.Annotations = map[string]string{}
			}
			lease.Annotations[appliedAnnotation] += string(extension.UID) + " "
			if err := r.Update(ctx, &lease); err != nil {
				return err
			}
			held[key] = lease
		}
		extension.Status.Phase = v1alpha1.RequestExtended
		extension.Status.Message = "lease now ends at " + lease.Spec.ExpiresAt.UTC().Format(time.RFC3339)
		if refusal != "" {
			extension.Status.Phase, extension.Status.Message = v1alpha1.RequestRejected, refusal
		}
		if err := r.Status().Update(ctx, extension); client.IgnoreNotFound(err) != nil {
			return err
		}
	}
	return nil
}
