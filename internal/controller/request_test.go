package controller

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/VedantGuptaX/gpulease/api/v1alpha1"
)

func TestRequestAdmission(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)

	cases := []struct {
		name      string
		labels    map[string]string
		already   v1alpha1.RequestPhase
		wantPhase v1alpha1.RequestPhase
		wantEnv   string
	}{
		{"takes environment from namespace", map[string]string{v1alpha1.EnvironmentLabel: "dev"}, "", v1alpha1.RequestPending, "dev"},
		{"rejects unlabelled namespace", nil, "", v1alpha1.RequestRejected, ""},
		{"leaves admitted requests alone", nil, v1alpha1.RequestActive, v1alpha1.RequestActive, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "team", Labels: c.labels}}
			request := &v1alpha1.GPURequest{ObjectMeta: metav1.ObjectMeta{Name: "r", Namespace: "team"},
				Status: v1alpha1.GPURequestStatus{Phase: c.already}}
			cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(ns, request).WithStatusSubresource(request).Build()
			key := types.NamespacedName{Namespace: "team", Name: "r"}
			if _, err := (&RequestReconciler{cl}).Reconcile(context.Background(), ctrl.Request{NamespacedName: key}); err != nil {
				t.Fatal(err)
			}
			var got v1alpha1.GPURequest
			if err := cl.Get(context.Background(), key, &got); err != nil {
				t.Fatal(err)
			}
			if got.Status.Phase != c.wantPhase || got.Status.Environment != c.wantEnv {
				t.Errorf("got %s/%q, want %s/%q", got.Status.Phase, got.Status.Environment, c.wantPhase, c.wantEnv)
			}
		})
	}
}
