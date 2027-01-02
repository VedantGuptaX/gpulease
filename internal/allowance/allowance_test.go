package allowance

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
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
