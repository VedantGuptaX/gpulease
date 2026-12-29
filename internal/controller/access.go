package controller

import (
	"context"
	"slices"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/VedantGuptaX/gpulease/api/v1alpha1"
)

// ClusterRoles shipped by the chart, which the hub binds according to the RoleMapping.
const (
	roleSuperAdmin = "gpulease-super-admin"
	roleApprover   = "gpulease-approver"  // cluster-wide: see requests and sign
	roleEnvAdmin   = "gpulease-env-admin" // in the environment's namespaces: file requests
	roleViewer     = "gpulease-viewer"
)

// AccessReconciler turns the RoleMapping into RoleBindings, so roles are managed in one place.
type AccessReconciler struct{ client.Client }

func subjects(list ...v1alpha1.Subjects) []rbacv1.Subject {
	var out []rbacv1.Subject
	add := func(kind string, names []string) {
		for _, n := range names {
			s := rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: kind, Name: n}
			if !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	for _, s := range list {
		add(rbacv1.UserKind, s.Users)
		add(rbacv1.GroupKind, s.Groups)
	}
	return out
}

func (r *AccessReconciler) Reconcile(ctx context.Context, _ ctrl.Request) (ctrl.Result, error) {
	var mapping v1alpha1.RoleMapping
	if err := r.Get(ctx, client.ObjectKey{Name: v1alpha1.DefaultMappingName}, &mapping); err != nil && !apierrors.IsNotFound(err) {
		return ctrl.Result{}, err
	} // a missing mapping is an empty one: every binding loses its subjects

	var admins []v1alpha1.Subjects
	byName := map[string]v1alpha1.EnvironmentRoles{}
	for _, e := range mapping.Spec.Environments {
		admins = append(admins, e.Admins)
		byName[e.Name] = e
	}
	if err := r.bindCluster(ctx, roleSuperAdmin, subjects(mapping.Spec.SuperAdmins)); err != nil {
		return ctrl.Result{}, err
	}
	if err := r.bindCluster(ctx, roleApprover, subjects(admins...)); err != nil {
		return ctrl.Result{}, err
	}

	var namespaces corev1.NamespaceList
	if err := r.List(ctx, &namespaces); err != nil {
		return ctrl.Result{}, err
	}
	for _, ns := range namespaces.Items {
		env, labelled := byName[ns.Labels[v1alpha1.EnvironmentLabel]]
		for role, who := range map[string][]rbacv1.Subject{roleEnvAdmin: subjects(env.Admins), roleViewer: subjects(env.Members)} {
			if err := r.bindNamespace(ctx, ns.Name, role, who, labelled && ns.DeletionTimestamp == nil); err != nil {
				return ctrl.Result{}, err
			}
		}
	}
	return ctrl.Result{}, nil
}

func (r *AccessReconciler) bindCluster(ctx context.Context, role string, who []rbacv1.Subject) error {
	b := &rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: role}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, b, func() error {
		b.RoleRef = rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: role}
		b.Subjects = who
		return nil
	})
	return err
}

func (r *AccessReconciler) bindNamespace(ctx context.Context, ns, role string, who []rbacv1.Subject, wanted bool) error {
	b := &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: role, Namespace: ns}}
	if !wanted {
		var existing rbacv1.RoleBinding
		if err := r.Get(ctx, types.NamespacedName{Namespace: ns, Name: role}, &existing); err != nil {
			return client.IgnoreNotFound(err)
		}
		return client.IgnoreNotFound(r.Delete(ctx, &existing))
	}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, b, func() error {
		b.RoleRef = rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: role}
		b.Subjects = who
		return nil
	})
	return err
}

// SetupWithManager re-applies everything when the mapping, a namespace or one of our bindings changes.
func (r *AccessReconciler) SetupWithManager(mgr ctrl.Manager) error {
	one := handler.EnqueueRequestsFromMapFunc(func(context.Context, client.Object) []reconcile.Request {
		return []reconcile.Request{{NamespacedName: types.NamespacedName{Name: v1alpha1.DefaultMappingName}}}
	})
	return ctrl.NewControllerManagedBy(mgr).
		Named("access").
		Watches(&v1alpha1.RoleMapping{}, one).
		Watches(&corev1.Namespace{}, one).
		Watches(&rbacv1.ClusterRoleBinding{}, one).
		Watches(&rbacv1.RoleBinding{}, one).
		Complete(r)
}
