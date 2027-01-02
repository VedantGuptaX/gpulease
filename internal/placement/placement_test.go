package placement

import (
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/VedantGuptaX/gpulease/api/v1alpha1"
)

func TestChoose(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	cluster := func(name string, age time.Duration, total, used, external int64) v1alpha1.GPUCluster {
		return v1alpha1.GPUCluster{ObjectMeta: metav1.ObjectMeta{Name: name}, Status: v1alpha1.GPUClusterStatus{
			LastHeartbeat: metav1.NewTime(now.Add(-age)),
			Pools:         []v1alpha1.GPUPool{{Resource: "nvidia.com/gpu", Total: total, Used: used, External: external}}}}
	}
	lease := func(c string, n int32) v1alpha1.GPULeaseSpec {
		return v1alpha1.GPULeaseSpec{Cluster: c, Resource: "nvidia.com/gpu", Count: n}
	}
	two := []v1alpha1.GPUCluster{cluster("a", 0, 3, 0, 0), cluster("b", 0, 1, 0, 0)}
	cases := []struct {
		name     string
		clusters []v1alpha1.GPUCluster
		leases   []v1alpha1.GPULeaseSpec
		count    int32
		pinned   string
		want     string
	}{
		{"tightest fit", two, nil, 1, "", "b"},
		{"needs the bigger one", two, nil, 2, "", "a"},
		{"pinned", two, nil, 1, "a", "a"},
		{"leases are taken", two, []v1alpha1.GPULeaseSpec{lease("b", 1), lease("a", 3)}, 1, "", ""},
		{"not split across clusters", two, nil, 4, "", ""},
		{"silent cluster skipped", []v1alpha1.GPUCluster{cluster("a", 2*time.Minute, 3, 0, 0)}, nil, 1, "", ""},
		{"leased and running is not counted twice", []v1alpha1.GPUCluster{cluster("a", 0, 2, 1, 0)}, []v1alpha1.GPULeaseSpec{lease("a", 1)}, 1, "", "a"},
		{"outside usage adds to leases", []v1alpha1.GPUCluster{cluster("a", 0, 2, 1, 1)}, []v1alpha1.GPULeaseSpec{lease("a", 1)}, 1, "", ""},
		{"usage left after a lease is gone", []v1alpha1.GPUCluster{cluster("a", 0, 1, 1, 0)}, nil, 1, "", ""},
	}
	for _, c := range cases {
		got, _ := Choose(c.clusters, c.leases, v1alpha1.GPURequestSpec{Resource: "nvidia.com/gpu", Count: c.count, Cluster: c.pinned}, now)
		if got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestPick(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	clusters := []v1alpha1.GPUCluster{{ObjectMeta: metav1.ObjectMeta{Name: "a"}, Status: v1alpha1.GPUClusterStatus{
		LastHeartbeat: metav1.NewTime(now), Pools: []v1alpha1.GPUPool{{Resource: "g", Total: 3}}}}}
	held := func(name, env string, age int) Held {
		return Held{ReclaimTarget: v1alpha1.ReclaimTarget{Namespace: env, Lease: name, Environment: env, Count: 1},
			Cluster: "a", Resource: "g", Granted: now.Add(-time.Duration(age) * time.Hour), Protected: env == "prod"}
	}
	all := []Held{held("p", "prod", 1), held("t", "test", 1), held("d", "dev", 5)}
	leases := []v1alpha1.GPULeaseSpec{{Cluster: "a", Resource: "g", Count: 3}}
	names := func(count int32, force bool) (out string) {
		_, got := Pick(clusters, leases, all, v1alpha1.GPURequestSpec{Resource: "g", Count: count}, force, now)
		for _, h := range got {
			out += h.Lease
		}
		return out
	}
	for _, c := range []struct{ got, want string }{
		{names(1, false), "d"},
		{names(2, false), "dt"},
		{names(3, false), "dtp"},
		{names(3, true), ""}, // force never reaches prod
		{names(2, true), "dt"},
	} {
		if c.got != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}
}
