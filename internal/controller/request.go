// Package controller holds the hub's reconcilers.
package controller

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/VedantGuptaX/gpulease/api/v1alpha1"
)

// RequestReconciler gives every new request its environment and first state.
type RequestReconciler struct{ client.Client }

func (r *RequestReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var request v1alpha1.GPURequest
	if err := r.Get(ctx, req.NamespacedName, &request); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if request.Status.Phase != "" {
		return ctrl.Result{}, nil // already admitted; later stages own it from here
	}
	var ns corev1.Namespace
	if err := r.Get(ctx, client.ObjectKey{Name: request.Namespace}, &ns); err != nil {
		return ctrl.Result{}, err
	}
	if env := ns.Labels[v1alpha1.EnvironmentLabel]; env != "" {
		request.Status = v1alpha1.GPURequestStatus{Phase: v1alpha1.RequestPending, Environment: env, Message: "waiting for approval"}
	} else {
		request.Status = v1alpha1.GPURequestStatus{Phase: v1alpha1.RequestRejected,
			Message: "namespace has no " + v1alpha1.EnvironmentLabel + " label"}
	}
	return ctrl.Result{}, r.Status().Update(ctx, &request)
}

// SetupWithManager registers the reconciler.
func (r *RequestReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).For(&v1alpha1.GPURequest{}).Complete(r)
}
