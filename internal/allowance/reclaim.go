package allowance

import (
	"context"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	// sinceAnnotation is when GPULease began limiting a namespace. Pods older than this are never stopped.
	sinceAnnotation = "gpulease.dev/managed-since"
	// pausedAnnotation marks a Kueue workload this agent paused, so it can be resumed.
	pausedAnnotation = "gpulease.dev/paused"
)

// Victims picks pods to stop, newest first, until GPU usage fits the limit.
// Only pods created at or after since can be picked.
func Victims(pods []corev1.Pod, limit map[string]int64, since time.Time) []corev1.Pod {
	used := map[string]int64{}
	var live []corev1.Pod
	for _, p := range pods {
		if p.Status.Phase == corev1.PodSucceeded || p.Status.Phase == corev1.PodFailed || p.DeletionTimestamp != nil {
			continue
		}
		for r, n := range gpusOf(p) {
			used[r] += n
		}
		live = append(live, p)
	}
	slices.SortFunc(live, func(a, b corev1.Pod) int {
		if c := b.CreationTimestamp.Compare(a.CreationTimestamp.Time); c != 0 {
			return c
		}
		return strings.Compare(b.Name, a.Name)
	})
	var out []corev1.Pod
	for _, p := range live {
		if p.CreationTimestamp.Time.Before(since) {
			continue
		}
		over := false
		for r := range gpusOf(p) {
			over = over || used[r] > limit[r]
		}
		if !over {
			continue
		}
		for r, n := range gpusOf(p) {
			used[r] -= n
		}
		out = append(out, p)
	}
	return out
}

func gpusOf(p corev1.Pod) map[string]int64 {
	out := map[string]int64{}
	for _, c := range p.Spec.Containers {
		for name, q := range c.Resources.Limits {
			if s := string(name); s == "nvidia.com/gpu" || strings.HasPrefix(s, "nvidia.com/mig-") {
				out[s] += q.Value()
			}
		}
	}
	return out
}

// enforce stops work that no longer fits the namespace's leases, and resumes
// paused work once it fits again. A Job's Kueue workload is paused, which keeps
// the Job; any other pod is deleted.
func enforce(ctx context.Context, local client.Client, ns string, limit map[string]int64, since time.Time) error {
	var pods corev1.PodList
	if err := local.List(ctx, &pods, client.InNamespace(ns)); err != nil {
		return err
	}
	workloads := &unstructured.UnstructuredList{}
	workloads.SetAPIVersion(kueueVersion)
	workloads.SetKind("WorkloadList")
	if err := local.List(ctx, workloads, client.InNamespace(ns)); err != nil {
		return err
	}
	victims := Victims(pods.Items, limit, since)
	if len(victims) == 0 {
		if len(limit) == 0 {
			return nil
		}
		for _, w := range workloads.Items { // Kueue still admits only within the quota
			if w.GetAnnotations()[pausedAnnotation] != "" {
				if err := setActive(ctx, local, w, true); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for _, p := range victims {
		paused := false
		for _, owner := range p.OwnerReferences {
			for _, w := range workloads.Items {
				if owner.Kind == "Job" && slices.ContainsFunc(w.GetOwnerReferences(), func(o metav1.OwnerReference) bool { return o.UID == owner.UID }) {
					if err := setActive(ctx, local, w, false); err != nil {
						return err
					}
					paused = true
				}
			}
		}
		if !paused {
			if err := client.IgnoreNotFound(local.Delete(ctx, &p)); err != nil {
				return err
			}
		}
	}
	return nil
}

func setActive(ctx context.Context, local client.Client, w unstructured.Unstructured, active bool) error {
	o := w.DeepCopy()
	annotations := o.GetAnnotations()
	if annotations == nil {
		annotations = map[string]string{}
	}
	if active {
		delete(annotations, pausedAnnotation)
	} else {
		annotations[pausedAnnotation] = "lease ended"
	}
	o.SetAnnotations(annotations)
	if err := unstructured.SetNestedField(o.Object, active, "spec", "active"); err != nil {
		return err
	}
	return local.Update(ctx, o)
}
