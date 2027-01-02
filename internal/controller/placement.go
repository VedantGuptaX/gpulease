package controller

import (
	"context"
	"errors"
	"slices"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/VedantGuptaX/gpulease/api/v1alpha1"
	"github.com/VedantGuptaX/gpulease/internal/placement"
)

// PlacementReconciler is the only thing that grants leases. Everything funnels into
// one queue key, so grants happen one pass at a time and cannot double book.
type PlacementReconciler struct {
	client.Client
	// Reader bypasses the cache so a lease granted a moment ago is always seen.
	Reader client.Reader
	Now    func() time.Time
}

func (r *PlacementReconciler) Reconcile(ctx context.Context, _ ctrl.Request) (ctrl.Result, error) {
	reader, now := client.Reader(r.Client), time.Now()
	if r.Reader != nil {
		reader = r.Reader
	}
	if r.Now != nil {
		now = r.Now()
	}
	var requests v1alpha1.GPURequestList
	var leases v1alpha1.GPULeaseList
	var clusters v1alpha1.GPUClusterList
	var reclaims v1alpha1.GPUReclaimList
	for _, l := range []client.ObjectList{&requests, &leases, &clusters, &reclaims} {
		if err := reader.List(ctx, l); err != nil {
			return ctrl.Result{}, err
		}
	}
	var policy v1alpha1.ApprovalPolicy
	if err := r.Get(ctx, client.ObjectKey{Name: v1alpha1.DefaultPolicyName}, &policy); client.IgnoreNotFound(err) != nil {
		return ctrl.Result{}, err
	}
	reclaimAt := map[types.NamespacedName]time.Time{}
	for _, rc := range reclaims.Items {
		if rc.Status.Phase != v1alpha1.ReclaimNoticed || rc.Status.ExecuteAt == nil {
			continue
		}
		for _, t := range rc.Status.Targets {
			reclaimAt[types.NamespacedName{Namespace: t.Namespace, Name: t.Lease}] = rc.Status.ExecuteAt.Time
		}
	}
	next, err := r.age(ctx, requests.Items, leases.Items, reclaimAt, policy.Spec, now)
	if err != nil {
		return ctrl.Result{}, err
	}
	held := map[types.NamespacedName]v1alpha1.GPULease{}
	var taken []v1alpha1.GPULeaseSpec
	for _, l := range leases.Items {
		held[types.NamespacedName{Namespace: l.Namespace, Name: l.Name}] = l
		if !ended(l) {
			taken = append(taken, l.Spec)
		}
	}
	slices.SortFunc(requests.Items, func(a, b v1alpha1.GPURequest) int { // oldest first
		if filedBefore(a, b) {
			return -1
		}
		return 1
	})
	wake, err := r.reclaim(ctx, reclaims.Items, requests.Items, leases.Items, clusters.Items, taken, policy.Spec, now)
	if err != nil {
		return ctrl.Result{}, err
	}
	if wake > 0 && (next == 0 || wake < next) {
		next = wake
	}
	// Capacity being taken back is kept for the request that asked for it.
	reserved := map[types.NamespacedName]v1alpha1.GPULeaseSpec{}
	for _, rc := range reclaims.Items {
		key := types.NamespacedName{Namespace: rc.Namespace, Name: rc.Spec.Request}
		for _, q := range requests.Items {
			if rc.Status.Phase == v1alpha1.ReclaimNoticed && q.Namespace == key.Namespace && q.Name == key.Name && q.Status.Phase == v1alpha1.RequestQueued {
				reserved[key] = v1alpha1.GPULeaseSpec{Cluster: rc.Status.Cluster, Resource: q.Spec.Resource, Count: q.Spec.Count}
			}
		}
	}
	slices.SortStableFunc(requests.Items, func(a, b v1alpha1.GPURequest) int { // reclaimers first
		_, first := reserved[types.NamespacedName{Namespace: a.Namespace, Name: a.Name}]
		_, second := reserved[types.NamespacedName{Namespace: b.Namespace, Name: b.Name}]
		switch {
		case first == second:
			return 0
		case first:
			return -1
		}
		return 1
	})
	var held1h []v1alpha1.GPURequest // waited too long to be passed

	for i := range requests.Items {
		request := &requests.Items[i]
		lease, exists := held[types.NamespacedName{Namespace: request.Namespace, Name: request.Name}]
		if exists && !metav1.IsControlledBy(&lease, request) {
			continue // left over from a deleted request; wait until it is cleaned up
		}
		switch {
		case request.Status.Phase == v1alpha1.RequestActive && !exists:
			request.Status.Phase, request.Status.Message = v1alpha1.RequestReleased, "the lease was removed"
		case request.Status.Phase != v1alpha1.RequestQueued || request.Spec.Extends != "":
			continue
		case !exists:
			key := types.NamespacedName{Namespace: request.Namespace, Name: request.Name}
			others := slices.Clone(taken)
			for other, spec := range reserved {
				if other != key {
					others = append(others, spec)
				}
			}
			open, ahead := notHeld(clusters.Items, held1h, request.Spec)
			cluster, err := placement.Choose(open, others, request.Spec, now)
			if err != nil && ahead != "" {
				err = errors.New("waiting behind " + ahead + ", which has waited longer than " + policy.Spec.HoldAfter.Duration.String())
			}
			if err != nil {
				queued := request.CreationTimestamp.Time
				if request.Status.QueuedAt != nil {
					queued = request.Status.QueuedAt.Time
				}
				if hold := policy.Spec.HoldAfter.Duration; hold > 0 {
					if left := queued.Add(hold).Sub(now); left <= 0 {
						held1h = append(held1h, *request)
					} else if next == 0 || left < next {
						next = left
					}
				}
				if request.Status.Message == err.Error() {
					continue
				}
				request.Status.Message = err.Error()
				break
			}
			lease = v1alpha1.GPULease{
				ObjectMeta: metav1.ObjectMeta{Name: request.Name, Namespace: request.Namespace},
				Spec: v1alpha1.GPULeaseSpec{Request: request.Name, Cluster: cluster, Resource: request.Spec.Resource,
					Count: request.Spec.Count, ExpiresAt: metav1.NewTime(now.Add(request.Spec.Duration.Duration))},
			}
			if err := controllerutil.SetControllerReference(request, &lease, r.Scheme()); err != nil {
				return ctrl.Result{}, err
			}
			if err := r.Create(ctx, &lease); err != nil {
				return ctrl.Result{}, err
			}
			taken = append(taken, lease.Spec)
			fallthrough
		default:
			if lease.Status.Phase == "" {
				lease.Status.Phase = v1alpha1.LeaseActive
				if err := r.Status().Update(ctx, &lease); err != nil {
					return ctrl.Result{}, err
				}
			}
			request.Status.Phase, request.Status.Lease = v1alpha1.RequestActive, lease.Name
			request.Status.Message = "granted on cluster " + lease.Spec.Cluster
		}
		if err := r.Status().Update(ctx, request); client.IgnoreNotFound(err) != nil {
			return ctrl.Result{}, err // a request deleted meanwhile is skipped
		}
	}
	// after placement, so that only requests still waiting count against an extension
	if err := r.extend(ctx, requests.Items, held, now); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: next}, nil
}

// notHeld drops the clusters that a long-waiting request is holding for itself,
// and names that request. Only clusters big enough to ever serve it are held.
func notHeld(clusters []v1alpha1.GPUCluster, waiting []v1alpha1.GPURequest, want v1alpha1.GPURequestSpec) ([]v1alpha1.GPUCluster, string) {
	var open []v1alpha1.GPUCluster
	var ahead string
	for _, c := range clusters {
		i := slices.IndexFunc(waiting, func(w v1alpha1.GPURequest) bool {
			return w.Spec.Resource == want.Resource && (w.Spec.Cluster == "" || w.Spec.Cluster == c.Name) &&
				slices.ContainsFunc(c.Status.Pools, func(p v1alpha1.GPUPool) bool { return p.Resource == w.Spec.Resource && p.Total >= int64(w.Spec.Count) })
		})
		if i < 0 {
			open = append(open, c)
		} else {
			ahead = waiting[i].Namespace + "/" + waiting[i].Name
		}
	}
	return open, ahead
}

// SetupWithManager re-runs placement whenever a request, lease or cluster report changes.
func (r *PlacementReconciler) SetupWithManager(mgr ctrl.Manager) error {
	one := handler.EnqueueRequestsFromMapFunc(func(context.Context, client.Object) []reconcile.Request {
		return []reconcile.Request{{NamespacedName: types.NamespacedName{Name: "all"}}}
	})
	return ctrl.NewControllerManagedBy(mgr).
		Named("placement").
		Watches(&v1alpha1.GPURequest{}, one).
		Watches(&v1alpha1.GPULease{}, one).
		Watches(&v1alpha1.GPUCluster{}, one).
		Watches(&v1alpha1.GPUReclaim{}, one).
		Watches(&v1alpha1.GPUApproval{}, one).
		Complete(r)
}
