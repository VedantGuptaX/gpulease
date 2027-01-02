// Package discovery turns what a cluster reports into GPU capacity.
package discovery

import (
	"slices"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"

	"github.com/VedantGuptaX/gpulease/api/v1alpha1"
)

const (
	wholeGPU  = "nvidia.com/gpu"
	migPrefix = "nvidia.com/mig-"
)

func isGPU(name corev1.ResourceName) bool {
	return name == wholeGPU || strings.HasPrefix(string(name), migPrefix)
}

// Discover returns one pool per NVIDIA GPU resource found on the nodes, sorted by Resource.
// Capacity comes from node allocatable; usage from the limits of pods bound to a node.
// Usage by namespaces not in managed is also reported as External.
func Discover(nodes []corev1.Node, pods []corev1.Pod, managed map[string]bool) []v1alpha1.GPUPool {
	pools := map[corev1.ResourceName]*v1alpha1.GPUPool{}

	for _, node := range nodes {
		for name, quantity := range node.Status.Allocatable {
			if !isGPU(name) || quantity.IsZero() {
				continue
			}
			pool, ok := pools[name]
			if !ok {
				pool = &v1alpha1.GPUPool{
					Resource:  string(name),
					Model:     node.Labels["nvidia.com/gpu.product"],
					MemoryMiB: memoryMiB(string(name), node.Labels),
				}
				pools[name] = pool
			}
			pool.Total += quantity.Value()
		}
	}

	for _, pod := range pods {
		if !holdsResources(pod) {
			continue
		}
		for _, container := range pod.Spec.Containers {
			for name, quantity := range container.Resources.Limits {
				if pool, ok := pools[name]; ok {
					pool.Used += quantity.Value()
					if !managed[pod.Namespace] {
						pool.External += quantity.Value()
					}
				}
			}
		}
	}

	var result []v1alpha1.GPUPool
	for _, pool := range pools {
		pool.Free = pool.Total - pool.Used
		result = append(result, *pool)
	}
	slices.SortFunc(result, func(a, b v1alpha1.GPUPool) int { return strings.Compare(a.Resource, b.Resource) })
	return result
}

// holdsResources reports whether the scheduler still counts this pod against a node.
func holdsResources(pod corev1.Pod) bool {
	return pod.Spec.NodeName != "" &&
		pod.Status.Phase != corev1.PodSucceeded &&
		pod.Status.Phase != corev1.PodFailed
}

// memoryMiB reads whole-GPU memory from the node label, and slice memory from
// the profile in the resource name ("nvidia.com/mig-1g.18gb" is 18 GB).
func memoryMiB(resource string, labels map[string]string) int64 {
	if profile, isMIG := strings.CutPrefix(resource, migPrefix); isMIG {
		_, size, _ := strings.Cut(profile, ".")
		digits, _, _ := strings.Cut(size, "gb")
		gb, _ := strconv.ParseInt(digits, 10, 64)
		return gb * 1024
	}
	mib, _ := strconv.ParseInt(labels["nvidia.com/gpu.memory"], 10, 64)
	return mib
}
