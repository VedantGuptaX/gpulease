package controller

import (
	"context"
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
	for _, l := range []client.ObjectList{&requests, &leases, &clusters} {
		if err := reader.List(ctx, l); err != nil {
			return ctrl.Result{}, err
		}
	}
	var policy v1alpha1.ApprovalPolicy
	if err := r.Get(ctx, client.ObjectKey{Name: v1alpha1.DefaultPolicyName}, &policy); client.IgnoreNotFound(err) != nil {
		return ctrl.Result{}, err
	}
	next, err := r.age(ctx, requests.Items, leases.Items, policy.Spec, now)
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
			cluster, err := placement.Choose(clusters.Items, taken, request.Spec, now)
			if err != nil {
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
		Complete(r)
}
