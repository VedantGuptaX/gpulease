package allowance

import (
	"context"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/VedantGuptaX/gpulease/api/v1alpha1"
)

func TestApply(t *testing.T) {
	ctx := context.Background()
	theirs := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "theirs"}}
	cl := fake.NewClientBuilder().WithScheme(clientgoscheme.Scheme).WithObjects(theirs).Build()
	lease := func(ns string, n int32) v1alpha1.GPULease {
		return v1alpha1.GPULease{ObjectMeta: metav1.ObjectMeta{Namespace: ns}, Spec: v1alpha1.GPULeaseSpec{Resource: "nvidia.com/gpu", Count: n}}
	}
	gpus := []string{"nvidia.com/gpu", "nvidia.com/mig-1g.18gb"}
	limit := func(ns, r string) string {
		var q corev1.ResourceQuota
		if err := cl.Get(ctx, types.NamespacedName{Namespace: ns, Name: "gpulease"}, &q); err != nil {
			return "none"
		}
		v := q.Spec.Hard[corev1.ResourceName("requests."+r)]
		return v.String()
	}

	failed, err := Apply(ctx, cl, Totals([]v1alpha1.GPULease{lease("team", 1), lease("team", 2), lease("theirs", 1)}), gpus)
	if err != nil {
		t.Fatal(err)
	}
	if limit("team", "nvidia.com/gpu") != "3" || limit("team", "nvidia.com/mig-1g.18gb") != "0" {
		t.Fatalf("got %s and %s", limit("team", "nvidia.com/gpu"), limit("team", "nvidia.com/mig-1g.18gb"))
	}
	if failed["theirs"] == nil || limit("theirs", "nvidia.com/gpu") != "none" {
		t.Fatal("an existing unlabelled namespace must be left alone")
	}
	if _, err := Apply(ctx, cl, nil, gpus); err != nil {
		t.Fatal(err)
	}
	if limit("team", "nvidia.com/gpu") != "0" {
		t.Fatal("limit must drop to zero when the leases are gone")
	}
}

func TestVictims(t *testing.T) {
	start := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	pod := func(name string, age int) corev1.Pod {
		return corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name, CreationTimestamp: metav1.NewTime(start.Add(time.Duration(age) * time.Minute))},
			Spec: corev1.PodSpec{Containers: []corev1.Container{{Resources: corev1.ResourceRequirements{
				Limits: corev1.ResourceList{"nvidia.com/gpu": resource.MustParse("1")}}}}}}
	}
	names := func(limit int64, pods ...corev1.Pod) (out string) {
		for _, p := range Victims(pods, map[string]int64{"nvidia.com/gpu": limit}, start) {
			out += p.Name + " "
		}
		return out
	}
	for _, c := range []struct{ got, want string }{
		{names(2, pod("a", 1), pod("b", 2)), ""},
		{names(1, pod("a", 1), pod("b", 2)), "b "},
		{names(0, pod("a", 1), pod("b", 2)), "b a "},
		{names(0, pod("before-handover", -5), pod("b", 2)), "b "},
	} {
		if c.got != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}
}
