// Package controller holds the hub's reconcilers.
package controller

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/VedantGuptaX/gpulease/api/v1alpha1"
	"github.com/VedantGuptaX/gpulease/internal/approval"
)

// RequestReconciler gives each request its environment, decides who must approve it,
// and expires it if nobody answers in time.
type RequestReconciler struct {
	client.Client
	// Reader bypasses the cache when adding up other requests. Defaults to Client.
	Reader client.Reader
	// Now is replaceable in tests. Defaults to time.Now.
	Now func() time.Time
}

func (r *RequestReconciler) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *RequestReconciler) reader() client.Reader {
	if r.Reader != nil {
		return r.Reader
	}
	return r.Client
}

func (r *RequestReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var request v1alpha1.GPURequest
	if err := r.Get(ctx, req.NamespacedName, &request); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	switch request.Status.Phase {
	case "":
		return r.admit(ctx, &request)
	case v1alpha1.RequestPending:
		if len(request.Status.Approvals) == 0 {
			return r.decide(ctx, &request)
		}
		return r.collect(ctx, &request)
	}
	return ctrl.Result{}, nil // later stages own it from here
}

// admit sets the environment from the namespace label.
func (r *RequestReconciler) admit(ctx context.Context, request *v1alpha1.GPURequest) (ctrl.Result, error) {
	var ns corev1.Namespace
	if err := r.Get(ctx, client.ObjectKey{Name: request.Namespace}, &ns); err != nil {
		return ctrl.Result{}, err
	}
	if env := ns.Labels[v1alpha1.EnvironmentLabel]; env != "" {
		request.Status = v1alpha1.GPURequestStatus{Phase: v1alpha1.RequestPending, Environment: env, Message: "working out who must approve"}
	} else {
		request.Status = v1alpha1.GPURequestStatus{Phase: v1alpha1.RequestRejected,
			Message: "namespace has no " + v1alpha1.EnvironmentLabel + " label"}
	}
	return ctrl.Result{}, r.Status().Update(ctx, request)
}

// decide records the approvers, once. Anything unknown leaves the request waiting.
func (r *RequestReconciler) decide(ctx context.Context, request *v1alpha1.GPURequest) (ctrl.Result, error) {
	var policy v1alpha1.ApprovalPolicy
	err := r.Get(ctx, client.ObjectKey{Name: v1alpha1.DefaultPolicyName}, &policy)
	if apierrors.IsNotFound(err) {
		return r.wait(ctx, request, "no approval policy exists")
	}
	if err != nil {
		return ctrl.Result{}, err
	}

	for _, limit := range policy.Spec.MaxDurations {
		if limit.Environment == request.Status.Environment && request.Spec.Duration.Duration > limit.Duration.Duration {
			return r.reject(ctx, request, fmt.Sprintf("%s requests can ask for at most %s at a time", limit.Environment, limit.Duration.Duration))
		}
	}

	whole := request.Spec.Resource == approval.WholeResource
	if request.Spec.Extends != "" { // an extension needs what the original needed
		var original v1alpha1.GPURequest
		err := r.reader().Get(ctx, client.ObjectKey{Namespace: request.Namespace, Name: request.Spec.Extends}, &original)
		if client.IgnoreNotFound(err) != nil {
			return ctrl.Result{}, err
		}
		if err != nil || original.Status.Phase != v1alpha1.RequestActive || original.Spec.Extends != "" ||
			original.Spec.Resource != request.Spec.Resource || original.Spec.Count != request.Spec.Count {
			return r.reject(ctx, request, "extends must name an active request with the same resource and count")
		}
		whole = original.Status.CountedAsWholeGPU
	} else if !whole {
		var clusters v1alpha1.GPUClusterList
		if err := r.List(ctx, &clusters); err != nil {
			return ctrl.Result{}, err
		}
		slice, card := memory(clusters.Items, request.Spec.Cluster, request.Spec.Resource)
		earlier, err := r.earlierSliceMiB(ctx, request, clusters.Items)
		if err != nil {
			return ctrl.Result{}, err
		}
		whole, err = approval.IsWholeGPU(request.Spec.Resource, request.Spec.Count, slice, earlier, card, policy.Spec.WholeGPUThresholdPercent)
		if err != nil {
			return r.wait(ctx, request, err.Error())
		}
	}

	required, err := approval.Required(request.Status.Environment, request.Spec.Resource, whole, policy.Spec.Rules)
	if err != nil {
		return r.wait(ctx, request, err.Error())
	}
	var names []string
	for _, a := range required {
		names = append(names, a.Environment)
	}
	deadline := metav1.NewTime(r.now().Add(policy.Spec.ApprovalTimeout.Duration))
	request.Status.Approvals = required
	request.Status.Approvers = strings.Join(names, ",")
	request.Status.CountedAsWholeGPU = whole
	request.Status.PolicyGeneration = policy.Generation
	request.Status.ApproveBy = &deadline
	request.Status.Message = "waiting for approval from: " + strings.Join(names, ", ")
	if err := r.Status().Update(ctx, request); err != nil {
		return ctrl.Result{}, err
	}
	return r.collect(ctx, request)
}

func (r *RequestReconciler) reject(ctx context.Context, request *v1alpha1.GPURequest, why string) (ctrl.Result, error) {
	request.Status.Phase, request.Status.Message = v1alpha1.RequestRejected, why
	return ctrl.Result{}, r.Status().Update(ctx, request)
}

func (r *RequestReconciler) wait(ctx context.Context, request *v1alpha1.GPURequest, why string) (ctrl.Result, error) {
	if request.Status.Message == why {
		return ctrl.Result{}, nil
	}
	request.Status.Message = why
	return ctrl.Result{}, r.Status().Update(ctx, request)
}

// collect counts the signatures filed so far, then applies the deadline.
func (r *RequestReconciler) collect(ctx context.Context, request *v1alpha1.GPURequest) (ctrl.Result, error) {
	var all v1alpha1.GPUApprovalList
	if err := r.List(ctx, &all, client.InNamespace(request.Namespace)); err != nil {
		return ctrl.Result{}, err
	}
	slices.SortFunc(all.Items, func(a, b v1alpha1.GPUApproval) int {
		if c := a.CreationTimestamp.Compare(b.CreationTimestamp.Time); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
	deadline := request.Status.ApproveBy
	var decisions []v1alpha1.GPUApprovalSpec
	for i := range all.Items {
		a := &all.Items[i]
		if a.Spec.Request != request.Name || !belongsTo(a, request) {
			continue
		}
		if deadline != nil && a.CreationTimestamp.After(deadline.Time) {
			continue // signed too late
		}
		if len(a.OwnerReferences) == 0 { // ties the signature to this request, not a later one of the same name
			if err := controllerutil.SetOwnerReference(request, a, r.Scheme()); err != nil {
				return ctrl.Result{}, err
			}
			if err := r.Update(ctx, a); err != nil {
				return ctrl.Result{}, err
			}
		}
		decisions = append(decisions, a.Spec)
	}

	result := approval.Evaluate(request.Status.Approvals, request.Status.Environment, request.Spec.RequestedBy, decisions)
	var left time.Duration
	if deadline != nil && result.Phase == v1alpha1.RequestPending {
		if left = deadline.Sub(r.now()); left <= 0 {
			result.Phase, result.Message = v1alpha1.RequestExpired, "not approved in time"
		}
	}
	before := request.Status.DeepCopy()
	if result.Phase == v1alpha1.RequestQueued {
		queued := metav1.NewTime(r.now())
		request.Status.QueuedAt = &queued
	}
	request.Status.Approvals, request.Status.Phase, request.Status.Message = result.Approvals, result.Phase, result.Message
	if !equality.Semantic.DeepEqual(before, &request.Status) {
		if err := r.Status().Update(ctx, request); err != nil {
			return ctrl.Result{}, err
		}
	}
	return ctrl.Result{RequeueAfter: left}, nil
}

// belongsTo rejects signatures left over from an earlier request with the same name.
func belongsTo(a *v1alpha1.GPUApproval, request *v1alpha1.GPURequest) bool {
	if a.CreationTimestamp.Before(&request.CreationTimestamp) {
		return false
	}
	for _, owner := range a.OwnerReferences {
		if owner.UID != request.UID {
			return false
		}
	}
	return true
}

// memory returns the size of one slice and of one whole card of the same model.
// With several candidate cards the smallest is used, which errs towards more approval.
func memory(clusters []v1alpha1.GPUCluster, only, resource string) (slice, card int64) {
	var model string
	for _, c := range clusters {
		if only != "" && c.Name != only {
			continue
		}
		for _, p := range c.Status.Pools {
			if p.Resource == resource && p.MemoryMiB > slice {
				slice, model = p.MemoryMiB, p.Model
			}
		}
	}
	for _, c := range clusters { // a fully sliced cluster has no whole card, so look everywhere
		for _, p := range c.Status.Pools {
			if p.Resource == approval.WholeResource && p.Model == model && p.MemoryMiB > 0 && (card == 0 || p.MemoryMiB < card) {
				card = p.MemoryMiB
			}
		}
	}
	return slice, card
}

// earlierSliceMiB adds up the slice memory the namespace already has open and not yet counted as a whole GPU.
func (r *RequestReconciler) earlierSliceMiB(ctx context.Context, request *v1alpha1.GPURequest, clusters []v1alpha1.GPUCluster) (int64, error) {
	var others v1alpha1.GPURequestList
	if err := r.reader().List(ctx, &others, client.InNamespace(request.Namespace)); err != nil {
		return 0, err
	}
	open := []v1alpha1.RequestPhase{"", v1alpha1.RequestPending, v1alpha1.RequestQueued, v1alpha1.RequestActive}
	var total int64
	for _, o := range others.Items {
		if o.Name == request.Name || o.Spec.Resource == approval.WholeResource || o.Status.CountedAsWholeGPU || o.Spec.Extends != "" || !slices.Contains(open, o.Status.Phase) {
			continue
		}
		// count requests already decided, and undecided ones filed before this one
		if len(o.Status.Approvals) == 0 && !filedBefore(o, *request) {
			continue
		}
		slice, _ := memory(clusters, o.Spec.Cluster, o.Spec.Resource)
		total += int64(o.Spec.Count) * slice
	}
	return total, nil
}

func filedBefore(a, b v1alpha1.GPURequest) bool {
	if !a.CreationTimestamp.Equal(&b.CreationTimestamp) {
		return a.CreationTimestamp.Before(&b.CreationTimestamp)
	}
	return a.Name < b.Name
}

// SetupWithManager registers the reconciler. A new policy or cluster report re-checks undecided requests.
func (r *RequestReconciler) SetupWithManager(mgr ctrl.Manager) error {
	undecided := handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, _ client.Object) []reconcile.Request {
		var all v1alpha1.GPURequestList
		if err := r.List(ctx, &all); err != nil {
			return nil
		}
		var out []reconcile.Request
		for _, q := range all.Items {
			if q.Status.Phase == v1alpha1.RequestPending && len(q.Status.Approvals) == 0 {
				out = append(out, reconcile.Request{NamespacedName: types.NamespacedName{Namespace: q.Namespace, Name: q.Name}})
			}
		}
		return out
	})
	return ctrl.NewControllerManagedBy(mgr).
		For(&v1alpha1.GPURequest{}).
		Watches(&v1alpha1.ApprovalPolicy{}, undecided).
		Watches(&v1alpha1.GPUCluster{}, undecided).
		Watches(&v1alpha1.GPUApproval{}, handler.EnqueueRequestsFromMapFunc(func(_ context.Context, o client.Object) []reconcile.Request {
			a, ok := o.(*v1alpha1.GPUApproval)
			if !ok {
				return nil
			}
			if a.Spec.Request == "" {
				return nil
			}
			return []reconcile.Request{{NamespacedName: types.NamespacedName{Namespace: a.Namespace, Name: a.Spec.Request}}}
		})).
		Complete(r)
}
