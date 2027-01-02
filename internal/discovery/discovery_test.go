package discovery

import (
	"reflect"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/VedantGuptaX/gpulease/api/v1alpha1"
)

func node(gpus, slices string) corev1.Node {
	alloc := corev1.ResourceList{"cpu": resource.MustParse("8")}
	if gpus != "" {
		alloc["nvidia.com/gpu"] = resource.MustParse(gpus)
	}
	if slices != "" {
		alloc["nvidia.com/mig-1g.18gb"] = resource.MustParse(slices)
	}
	return corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"nvidia.com/gpu.product": "NVIDIA-H200", "nvidia.com/gpu.memory": "144384"}},
		Status:     corev1.NodeStatus{Allocatable: alloc},
	}
}

func pod(res, qty, nodeName string, phase corev1.PodPhase) corev1.Pod {
	return corev1.Pod{
		Spec: corev1.PodSpec{NodeName: nodeName, Containers: []corev1.Container{{
			Resources: corev1.ResourceRequirements{Limits: corev1.ResourceList{corev1.ResourceName(res): resource.MustParse(qty)}},
		}}},
		Status: corev1.PodStatus{Phase: phase},
	}
}

func TestDiscover(t *testing.T) {
	whole := func(total, used int64) v1alpha1.GPUPool {
		return v1alpha1.GPUPool{Resource: "nvidia.com/gpu", Model: "NVIDIA-H200", MemoryMiB: 144384, Total: total, Used: used, Free: total - used}
	}
	slice := func(total, used int64) v1alpha1.GPUPool {
		return v1alpha1.GPUPool{Resource: "nvidia.com/mig-1g.18gb", Model: "NVIDIA-H200", MemoryMiB: 18432, Total: total, Used: used, Free: total - used}
	}
	cases := []struct {
		name  string
		nodes []corev1.Node
		pods  []corev1.Pod
		want  []v1alpha1.GPUPool
	}{
		{"no GPUs", []corev1.Node{node("", "")}, nil, nil},
		{"adds up nodes", []corev1.Node{node("2", ""), node("1", "")}, nil, []v1alpha1.GPUPool{whole(3, 0)}},
		{"whole and slices", []corev1.Node{node("2", "7")}, []corev1.Pod{
			pod("nvidia.com/gpu", "1", "n1", corev1.PodRunning),
			pod("nvidia.com/mig-1g.18gb", "2", "n1", corev1.PodPending),
		}, []v1alpha1.GPUPool{whole(2, 1), slice(7, 2)}},
		{"ignores unscheduled and finished pods", []corev1.Node{node("2", "")}, []corev1.Pod{
			pod("nvidia.com/gpu", "1", "", corev1.PodPending),
			pod("nvidia.com/gpu", "1", "n1", corev1.PodSucceeded),
			pod("nvidia.com/gpu", "1", "n1", corev1.PodFailed),
		}, []v1alpha1.GPUPool{whole(2, 0)}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Discover(c.nodes, c.pods, map[string]bool{"": true})
			if len(got) == 0 && len(c.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("got  %+v\nwant %+v", got, c.want)
			}
		})
	}
}

func TestDiscoverExternalUsage(t *testing.T) {
	node := corev1.Node{Status: corev1.NodeStatus{Allocatable: corev1.ResourceList{"nvidia.com/gpu": resource.MustParse("4")}}}
	pod := func(ns, n string) corev1.Pod {
		return corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: ns}, Spec: corev1.PodSpec{NodeName: "n", Containers: []corev1.Container{{
			Resources: corev1.ResourceRequirements{Limits: corev1.ResourceList{"nvidia.com/gpu": resource.MustParse(n)}}}}}}
	}
	got := Discover([]corev1.Node{node}, []corev1.Pod{pod("leased", "1"), pod("other", "2")}, map[string]bool{"leased": true})
	if len(got) != 1 || got[0].Used != 3 || got[0].External != 2 {
		t.Fatalf("got %+v", got)
	}
}
