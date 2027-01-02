// Package allowance keeps each team namespace on a GPU cluster limited to what it has leased.
// A ResourceQuota is the hard limit; Kueue queues jobs within it.
package allowance

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"github.com/VedantGuptaX/gpulease/api/v1alpha1"
)

const (
	name         = "gpulease"
	queueName    = "default" // jobs without a queue name are given this one by Kueue
	kueueVersion = "kueue.x-k8s.io/v1beta2"
)

// Totals adds up leased GPUs by namespace and resource.
func Totals(leases []v1alpha1.GPULease) map[string]map[string]int64 {
	out := map[string]map[string]int64{}
	for _, l := range leases {
		if out[l.Namespace] == nil {
			out[l.Namespace] = map[string]int64{}
		}
		out[l.Namespace][l.Spec.Resource] += int64(l.Spec.Count)
	}
	return out
}

// Managed lists the namespaces GPULease limits on this cluster.
func Managed(ctx context.Context, local client.Client) (map[string]bool, error) {
	var list corev1.NamespaceList
	if err := local.List(ctx, &list, client.MatchingLabels{v1alpha1.ManagedLabel: "true"}); err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, n := range list.Items {
		out[n.Name] = true
	}
	return out, nil
}

// Apply makes every managed or leased namespace match totals. A namespace with
// no lease keeps a limit of zero. gpus are all GPU resources the cluster has.
// The returned map holds an error for each namespace that could not be set up.
func Apply(ctx context.Context, local client.Client, totals map[string]map[string]int64, gpus []string) (map[string]error, error) {
	managed, err := Managed(ctx, local)
	if err != nil {
		return nil, err
	}
	for ns := range totals {
		managed[ns] = managed[ns] // add leased namespaces not seen yet
	}
	if len(managed) == 0 {
		return nil, nil
	}
	if err := apply(ctx, local, "ResourceFlavor", "", name, map[string]any{}); err != nil {
		return nil, fmt.Errorf("resource flavor: %w", err)
	}
	failed := map[string]error{}
	for ns := range managed {
		if err := applyNamespace(ctx, local, ns, totals[ns], gpus); err != nil {
			failed[ns] = err
		}
	}
	return failed, nil
}

func applyNamespace(ctx context.Context, local client.Client, ns string, leased map[string]int64, gpus []string) error {
	var existing corev1.Namespace
	err := local.Get(ctx, client.ObjectKey{Name: ns}, &existing)
	switch {
	case apierrors.IsNotFound(err):
		existing = corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns, Labels: map[string]string{v1alpha1.ManagedLabel: "true"}}}
		if err := local.Create(ctx, &existing); err != nil {
			return err
		}
	case err != nil:
		return err
	case existing.Labels[v1alpha1.ManagedLabel] != "true":
		// never take over a namespace somebody else is using
		return errors.New("namespace " + ns + " already exists on this cluster; label it " + v1alpha1.ManagedLabel + "=true to let GPULease limit it")
	}

	since, err := time.Parse(time.RFC3339, existing.Annotations[sinceAnnotation])
	if err != nil {
		since = time.Now().UTC().Truncate(time.Second)
		if existing.Annotations == nil {
			existing.Annotations = map[string]string{}
		}
		existing.Annotations[sinceAnnotation] = since.Format(time.RFC3339)
		if err := local.Update(ctx, &existing); err != nil {
			return err
		}
	}

	resources := slices.Clone(gpus)
	for r := range leased {
		resources = append(resources, r)
	}
	slices.Sort(resources)
	resources = slices.Compact(resources)

	quota := &corev1.ResourceQuota{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}}
	if _, err := controllerutil.CreateOrUpdate(ctx, local, quota, func() error {
		quota.Spec.Hard = corev1.ResourceList{}
		for _, r := range resources {
			quota.Spec.Hard[corev1.ResourceName("requests."+r)] = *resource.NewQuantity(leased[r], resource.DecimalSI)
		}
		return nil
	}); err != nil {
		return err
	}

	// Kueue admits a job only if every resource it asks for is covered, so CPU and memory are left open.
	covered := []any{"cpu", "memory", "ephemeral-storage"}
	quotas := []any{
		map[string]any{"name": "cpu", "nominalQuota": "100000"},
		map[string]any{"name": "memory", "nominalQuota": "1000Ti"},
		map[string]any{"name": "ephemeral-storage", "nominalQuota": "1000Ti"},
	}
	for _, r := range resources {
		covered = append(covered, r)
		quotas = append(quotas, map[string]any{"name": r, "nominalQuota": fmt.Sprint(leased[r])})
	}
	queue := name + "-" + ns
	if err := apply(ctx, local, "ClusterQueue", "", queue, map[string]any{
		"namespaceSelector": map[string]any{"matchLabels": map[string]any{"kubernetes.io/metadata.name": ns}},
		"resourceGroups": []any{map[string]any{"coveredResources": covered,
			"flavors": []any{map[string]any{"name": name, "resources": quotas}}}},
	}); err != nil {
		return err
	}
	if err := apply(ctx, local, "LocalQueue", ns, queueName, map[string]any{"clusterQueue": queue}); err != nil {
		return err
	}
	return enforce(ctx, local, ns, leased, since)
}

// apply creates a Kueue object, or updates it when a field we set differs.
func apply(ctx context.Context, local client.Client, kind, ns, objName string, spec map[string]any) error {
	o := &unstructured.Unstructured{}
	o.SetAPIVersion(kueueVersion)
	o.SetKind(kind)
	o.SetNamespace(ns)
	o.SetName(objName)
	_, err := controllerutil.CreateOrUpdate(ctx, local, o, func() error {
		for k, v := range spec {
			if err := unstructured.SetNestedField(o.Object, v, "spec", k); err != nil {
				return err
			}
		}
		return nil
	})
	return err
}
