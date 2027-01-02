package controller

import (
	"context"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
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
			if _, err := (&RequestReconciler{Client: cl}).Reconcile(context.Background(), ctrl.Request{NamespacedName: key}); err != nil {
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

func TestDecideAndExpire(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
	yes := true
	policy := &v1alpha1.ApprovalPolicy{ObjectMeta: metav1.ObjectMeta{Name: v1alpha1.DefaultPolicyName}, Spec: v1alpha1.ApprovalPolicySpec{
		ApprovalTimeout: metav1.Duration{Duration: time.Hour}, WholeGPUThresholdPercent: 85,
		Rules: []v1alpha1.ApprovalRule{
			{Name: "own", Approvers: []string{"own"}},
			{Name: "dev-whole", Match: v1alpha1.RuleMatch{Environments: []string{"dev"}, WholeGPU: &yes}, Approvers: []string{"prod"}},
		}}}
	cluster := &v1alpha1.GPUCluster{ObjectMeta: metav1.ObjectMeta{Name: "a"}, Status: v1alpha1.GPUClusterStatus{Pools: []v1alpha1.GPUPool{
		{Resource: "nvidia.com/gpu", Model: "H200", MemoryMiB: 144384},
		{Resource: "nvidia.com/mig-1g.18gb", Model: "H200", MemoryMiB: 18432},
	}}}
	start := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	request := func(name string, count int32, at time.Time) *v1alpha1.GPURequest {
		return &v1alpha1.GPURequest{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "team", CreationTimestamp: metav1.NewTime(at)},
			Spec:       v1alpha1.GPURequestSpec{Resource: "nvidia.com/mig-1g.18gb", Count: count},
			Status:     v1alpha1.GPURequestStatus{Phase: v1alpha1.RequestPending, Environment: "dev"},
		}
	}
	first, second := request("first", 4, start), request("second", 3, start.Add(time.Minute))
	cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(policy, cluster, first, second).
		WithStatusSubresource(first, second).Build()
	now := start
	r := &RequestReconciler{Client: cl, Now: func() time.Time { return now }}
	run := func(name string) v1alpha1.GPURequest {
		key := types.NamespacedName{Namespace: "team", Name: name}
		if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: key}); err != nil {
			t.Fatal(err)
		}
		var got v1alpha1.GPURequest
		if err := cl.Get(context.Background(), key, &got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := run("first"); got.Status.Approvers != "dev" {
		t.Errorf("4 slices: approvers %q, want dev", got.Status.Approvers)
	}
	if got := run("second"); got.Status.Approvers != "dev,prod" {
		t.Errorf("3 more slices: approvers %q, want dev,prod", got.Status.Approvers)
	}
	now = start.Add(30 * time.Minute)
	if got := run("first"); got.Status.Phase != v1alpha1.RequestPending {
		t.Errorf("before the deadline: %s", got.Status.Phase)
	}
	now = start.Add(2 * time.Hour)
	if got := run("first"); got.Status.Phase != v1alpha1.RequestExpired {
		t.Errorf("after the deadline: %s", got.Status.Phase)
	}
}

func TestSigning(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
	start := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	deadline := metav1.NewTime(start.Add(time.Hour))
	request := &v1alpha1.GPURequest{
		ObjectMeta: metav1.ObjectMeta{Name: "r", Namespace: "team", UID: "new", CreationTimestamp: metav1.NewTime(start)},
		Spec:       v1alpha1.GPURequestSpec{Resource: "nvidia.com/gpu", Count: 1, RequestedBy: "dana"},
		Status: v1alpha1.GPURequestStatus{Phase: v1alpha1.RequestPending, Environment: "dev", ApproveBy: &deadline,
			Approvals: []v1alpha1.RequiredApproval{{Environment: "dev"}, {Environment: "prod"}}},
	}
	sign := func(name string, at time.Time, owner types.UID) *v1alpha1.GPUApproval {
		a := &v1alpha1.GPUApproval{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "team", CreationTimestamp: metav1.NewTime(at)},
			Spec:       v1alpha1.GPUApprovalSpec{Request: "r", Environment: "prod", Approver: "pat", Decision: v1alpha1.Approve},
		}
		if owner != "" {
			a.OwnerReferences = []metav1.OwnerReference{{APIVersion: "gpulease.dev/v1alpha1", Kind: "GPURequest", Name: "r", UID: owner}}
		}
		return a
	}
	run := func(objects ...*v1alpha1.GPUApproval) v1alpha1.GPURequest {
		q := request.DeepCopy()
		b := fake.NewClientBuilder().WithScheme(scheme).WithObjects(q).WithStatusSubresource(q)
		for _, a := range objects {
			b = b.WithObjects(a.DeepCopy())
		}
		cl := b.Build()
		key := types.NamespacedName{Namespace: "team", Name: "r"}
		r := &RequestReconciler{Client: cl, Now: func() time.Time { return start.Add(time.Minute) }}
		if _, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: key}); err != nil {
			t.Fatal(err)
		}
		var got v1alpha1.GPURequest
		if err := cl.Get(context.Background(), key, &got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	for _, c := range []struct {
		name string
		sigs []*v1alpha1.GPUApproval
		want v1alpha1.RequestPhase
	}{
		{"no signature yet", nil, v1alpha1.RequestPending},
		{"signed", []*v1alpha1.GPUApproval{sign("a", start.Add(time.Second), "")}, v1alpha1.RequestQueued},
		{"left from an older request", []*v1alpha1.GPUApproval{sign("a", start.Add(time.Second), "old")}, v1alpha1.RequestPending},
		{"filed before the request", []*v1alpha1.GPUApproval{sign("a", start.Add(-time.Hour), "")}, v1alpha1.RequestPending},
		{"signed after the deadline", []*v1alpha1.GPUApproval{sign("a", start.Add(2*time.Hour), "")}, v1alpha1.RequestPending},
	} {
		if got := run(c.sigs...); got.Status.Phase != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got.Status.Phase, c.want)
		}
	}
}

func TestPlacement(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	cluster := &v1alpha1.GPUCluster{ObjectMeta: metav1.ObjectMeta{Name: "a"}, Status: v1alpha1.GPUClusterStatus{
		LastHeartbeat: metav1.NewTime(now), Pools: []v1alpha1.GPUPool{{Resource: "nvidia.com/gpu", Total: 1, Free: 1}}}}
	queued := func(name string, at int) *v1alpha1.GPURequest {
		return &v1alpha1.GPURequest{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "team", UID: types.UID(name), CreationTimestamp: metav1.NewTime(now.Add(time.Duration(at) * time.Second))},
			Spec:       v1alpha1.GPURequestSpec{Resource: "nvidia.com/gpu", Count: 1, Duration: metav1.Duration{Duration: time.Hour}},
			Status:     v1alpha1.GPURequestStatus{Phase: v1alpha1.RequestQueued},
		}
	}
	first, second := queued("z-first", 0), queued("a-second", 1)
	cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(cluster, first, second).
		WithStatusSubresource(first, second, &v1alpha1.GPULease{}).Build()
	r := &PlacementReconciler{Client: cl, Now: func() time.Time { return now }}
	run := func() {
		for range 2 {
			if _, err := r.Reconcile(context.Background(), ctrl.Request{}); err != nil {
				t.Fatal(err)
			}
		}
	}
	phase := func(name string) v1alpha1.RequestPhase {
		var got v1alpha1.GPURequest
		if err := cl.Get(context.Background(), types.NamespacedName{Namespace: "team", Name: name}, &got); err != nil {
			t.Fatal(err)
		}
		return got.Status.Phase
	}
	run()
	if phase("z-first") != v1alpha1.RequestActive || phase("a-second") != v1alpha1.RequestQueued {
		t.Fatalf("oldest must win the last GPU: %s %s", phase("z-first"), phase("a-second"))
	}
	var leases v1alpha1.GPULeaseList
	if err := cl.List(context.Background(), &leases); err != nil || len(leases.Items) != 1 {
		t.Fatalf("want one lease, got %d %v", len(leases.Items), err)
	}
	if lease := leases.Items[0]; lease.Spec.Cluster != "a" || !lease.Spec.ExpiresAt.Time.Equal(now.Add(time.Hour)) {
		t.Fatalf("bad lease %+v", lease.Spec)
	}
	if err := cl.Delete(context.Background(), &leases.Items[0]); err != nil {
		t.Fatal(err)
	}
	run()
	if phase("z-first") != v1alpha1.RequestReleased || phase("a-second") != v1alpha1.RequestActive {
		t.Fatalf("freed GPU must go to the next: %s %s", phase("z-first"), phase("a-second"))
	}
}

func TestLifetime(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
	start := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	now := start
	cluster := &v1alpha1.GPUCluster{ObjectMeta: metav1.ObjectMeta{Name: "a"}, Status: v1alpha1.GPUClusterStatus{
		Pools: []v1alpha1.GPUPool{{Resource: "nvidia.com/gpu", Total: 2}}}}
	policy := &v1alpha1.ApprovalPolicy{ObjectMeta: metav1.ObjectMeta{Name: "default"},
		Spec: v1alpha1.ApprovalPolicySpec{ExpiryWarning: metav1.Duration{Duration: 10 * time.Minute}}}
	queued := func(name, env, extends string) *v1alpha1.GPURequest {
		return &v1alpha1.GPURequest{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "team", UID: types.UID(name), CreationTimestamp: metav1.NewTime(start)},
			Spec: v1alpha1.GPURequestSpec{Resource: "nvidia.com/gpu", Count: 1, Extends: extends,
				Duration: metav1.Duration{Duration: time.Hour}},
			Status: v1alpha1.GPURequestStatus{Phase: v1alpha1.RequestQueued, Environment: env},
		}
	}
	cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(cluster, policy, queued("dev", "dev", ""), queued("prod", "prod", "")).
		WithStatusSubresource(&v1alpha1.GPURequest{}, &v1alpha1.GPULease{}).Build()
	r := &PlacementReconciler{Client: cl, Now: func() time.Time { return now }}
	run := func(at time.Duration) {
		now = start.Add(at)
		var c v1alpha1.GPUCluster
		_ = cl.Get(context.Background(), types.NamespacedName{Name: "a"}, &c)
		c.Status.LastHeartbeat = metav1.NewTime(now)
		if err := cl.Update(context.Background(), &c); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if _, err := r.Reconcile(context.Background(), ctrl.Request{}); err != nil {
				t.Fatal(err)
			}
		}
	}
	want := func(name string, phase v1alpha1.RequestPhase) {
		t.Helper()
		var got v1alpha1.GPURequest
		if err := cl.Get(context.Background(), types.NamespacedName{Namespace: "team", Name: name}, &got); err != nil {
			t.Fatal(err)
		}
		if got.Status.Phase != phase {
			t.Fatalf("%s: got %s (%s), want %s", name, got.Status.Phase, got.Status.Message, phase)
		}
	}
	lease := func(name string) v1alpha1.GPULease {
		var got v1alpha1.GPULease
		if err := cl.Get(context.Background(), types.NamespacedName{Namespace: "team", Name: name}, &got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	file := func(q *v1alpha1.GPURequest) {
		status := q.Status
		if err := cl.Create(context.Background(), q); err != nil {
			t.Fatal(err)
		}
		q.Status = status
		if err := cl.Status().Update(context.Background(), q); err != nil {
			t.Fatal(err)
		}
	}

	run(0)
	want("dev", v1alpha1.RequestActive)
	run(55 * time.Minute)
	if lease("dev").Status.Phase != v1alpha1.LeaseExpiring {
		t.Fatalf("want a warning, got %s", lease("dev").Status.Phase)
	}
	file(queued("more", "dev", "dev"))
	run(56 * time.Minute)
	want("more", v1alpha1.RequestExtended)
	if got := lease("dev"); got.Status.Phase != v1alpha1.LeaseActive || !got.Spec.ExpiresAt.Time.Equal(start.Add(2*time.Hour)) {
		t.Fatalf("extended once by an hour: %s %s", got.Status.Phase, got.Spec.ExpiresAt)
	}

	waiting := queued("waiting", "test", "")
	waiting.Spec.Count = 2
	file(waiting)
	file(queued("late", "dev", "dev"))
	run(57 * time.Minute)
	want("late", v1alpha1.RequestRejected)

	run(3 * time.Hour)
	want("dev", v1alpha1.RequestExpired)
	want("prod", v1alpha1.RequestActive)
	if lease("dev").Status.Phase != v1alpha1.LeaseExpired || lease("prod").Status.Phase != v1alpha1.LeaseExpiring {
		t.Fatalf("got %s and %s: prod must be left overdue", lease("dev").Status.Phase, lease("prod").Status.Phase)
	}
	want("waiting", v1alpha1.RequestQueued) // prod still holds one of the two GPUs
}

func TestReclaim(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = v1alpha1.AddToScheme(scheme)
	start := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	now := start
	cluster := &v1alpha1.GPUCluster{ObjectMeta: metav1.ObjectMeta{Name: "a"}, Status: v1alpha1.GPUClusterStatus{
		LastHeartbeat: metav1.NewTime(start), Pools: []v1alpha1.GPUPool{{Resource: "nvidia.com/gpu", Total: 1}}}}
	policy := &v1alpha1.ApprovalPolicy{ObjectMeta: metav1.ObjectMeta{Name: "default"}, Spec: v1alpha1.ApprovalPolicySpec{
		ApprovalTimeout: metav1.Duration{Duration: time.Hour}, HoldAfter: metav1.Duration{Duration: time.Hour},
		EmergencyReclaim: v1alpha1.EmergencyReclaim{Notice: metav1.Duration{Duration: time.Minute}}}}
	queued := func(ns, env string, at int) *v1alpha1.GPURequest {
		return &v1alpha1.GPURequest{
			ObjectMeta: metav1.ObjectMeta{Name: "r", Namespace: ns, UID: types.UID(ns), CreationTimestamp: metav1.NewTime(start.Add(time.Duration(at) * time.Second))},
			Spec:       v1alpha1.GPURequestSpec{Resource: "nvidia.com/gpu", Count: 1, Duration: metav1.Duration{Duration: 10 * time.Hour}},
			Status:     v1alpha1.GPURequestStatus{Phase: v1alpha1.RequestQueued, Environment: env},
		}
	}
	setup := func() (client.Client, *PlacementReconciler) {
		now = start
		cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(cluster.DeepCopy(), policy.DeepCopy(), queued("dev", "dev", 0)).
			WithStatusSubresource(&v1alpha1.GPURequest{}, &v1alpha1.GPULease{}, &v1alpha1.GPUReclaim{}).Build()
		return cl, &PlacementReconciler{Client: cl, Now: func() time.Time { return now }}
	}
	run := func(r *PlacementReconciler, at time.Duration) {
		now = start.Add(at)
		var c v1alpha1.GPUCluster
		_ = r.Get(context.Background(), types.NamespacedName{Name: "a"}, &c)
		c.Status.LastHeartbeat = metav1.NewTime(now)
		_ = r.Update(context.Background(), &c)
		for range 3 {
			if _, err := r.Reconcile(context.Background(), ctrl.Request{}); err != nil {
				t.Fatal(err)
			}
		}
	}
	add := func(cl client.Client, o *v1alpha1.GPURequest) {
		status := o.Status
		_ = cl.Create(context.Background(), o)
		o.Status = status
		_ = cl.Status().Update(context.Background(), o)
	}
	phase := func(cl client.Client, ns string) v1alpha1.RequestPhase {
		var got v1alpha1.GPURequest
		_ = cl.Get(context.Background(), types.NamespacedName{Namespace: ns, Name: "r"}, &got)
		return got.Status.Phase
	}
	reclaimPhase := func(cl client.Client) v1alpha1.ReclaimPhase {
		var got v1alpha1.GPUReclaim
		_ = cl.Get(context.Background(), types.NamespacedName{Namespace: "test", Name: "x"}, &got)
		return got.Status.Phase
	}
	for _, c := range []struct {
		name     string
		decision v1alpha1.Decision
		reclaim  v1alpha1.ReclaimPhase
		dev      v1alpha1.RequestPhase
		test     v1alpha1.RequestPhase
	}{
		{"agreed", v1alpha1.Approve, v1alpha1.ReclaimCompleted, v1alpha1.RequestReclaimed, v1alpha1.RequestActive},
		{"refused", v1alpha1.Reject, v1alpha1.ReclaimRefused, v1alpha1.RequestActive, v1alpha1.RequestQueued},
	} {
		cl, r := setup()
		run(r, 0)
		add(cl, queued("test", "test", 1))
		_ = cl.Create(context.Background(), &v1alpha1.GPUReclaim{ObjectMeta: metav1.ObjectMeta{Name: "x", Namespace: "test", UID: "x"},
			Spec: v1alpha1.GPUReclaimSpec{Request: "r", Reason: "urgent", RequestedBy: "tom"}})
		run(r, time.Second)
		if got := reclaimPhase(cl); got != v1alpha1.ReclaimPending || phase(cl, "dev") != v1alpha1.RequestActive {
			t.Fatalf("%s: nothing may happen before the holder answers, got %s", c.name, got)
		}
		_ = cl.Create(context.Background(), &v1alpha1.GPUApproval{ObjectMeta: metav1.ObjectMeta{Name: "s", Namespace: "test"},
			Spec: v1alpha1.GPUApprovalSpec{Reclaim: "x", Environment: "dev", Approver: "dana", Decision: c.decision}})
		run(r, 2*time.Second)
		if phase(cl, "dev") != v1alpha1.RequestActive {
			t.Fatalf("%s: the notice period must be respected", c.name)
		}
		run(r, 2*time.Minute)
		if reclaimPhase(cl) != c.reclaim || phase(cl, "dev") != c.dev || phase(cl, "test") != c.test {
			t.Fatalf("%s: got %s, dev %s, test %s", c.name, reclaimPhase(cl), phase(cl, "dev"), phase(cl, "test"))
		}
	}
}
