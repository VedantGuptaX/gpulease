// Command agent runs in each GPU cluster and reports its capacity to the hub.
package main

import (
	"context"
	"log"
	"os"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/VedantGuptaX/gpulease/api/v1alpha1"
	"github.com/VedantGuptaX/gpulease/internal/allowance"
	"github.com/VedantGuptaX/gpulease/internal/discovery"
)

const interval = 10 * time.Second

func main() {
	name := os.Getenv("CLUSTER_NAME")
	if name == "" {
		log.Fatal("CLUSTER_NAME is required")
	}
	scheme := runtime.NewScheme()
	must(clientgoscheme.AddToScheme(scheme))
	must(v1alpha1.AddToScheme(scheme))

	localCfg, err := rest.InClusterConfig()
	must(err)
	hubCfg, err := clientcmd.BuildConfigFromFlags("", os.Getenv("HUB_KUBECONFIG"))
	must(err)
	local, err := client.New(localCfg, client.Options{Scheme: scheme})
	must(err)
	hub, err := client.New(hubCfg, client.Options{Scheme: scheme})
	must(err)

	for {
		ctx, cancel := context.WithTimeout(context.Background(), 3*interval)
		if err := sync(ctx, local, hub, name); err != nil {
			log.Printf("sync failed, will retry: %v", err)
		}
		cancel()
		time.Sleep(interval)
	}
}

// sync limits team namespaces to their leases, then reports capacity to the hub.
func sync(ctx context.Context, local, hub client.Client, name string) error {
	var nodes corev1.NodeList
	if err := local.List(ctx, &nodes); err != nil {
		return err
	}
	var gpus []string
	for _, p := range discovery.Discover(nodes.Items, nil, nil) {
		gpus = append(gpus, p.Resource)
	}
	// a failure here must not stop the capacity report
	if err := grant(ctx, local, hub, name, gpus); err != nil {
		log.Printf("applying leases failed, will retry: %v", err)
	}
	return report(ctx, local, hub, name, nodes.Items)
}

// grant applies this cluster's leases and marks them ready. If the hub cannot be
// read, limits are left as they are.
func grant(ctx context.Context, local, hub client.Client, name string, gpus []string) error {
	var all v1alpha1.GPULeaseList
	if err := hub.List(ctx, &all); err != nil {
		return err
	}
	var mine []v1alpha1.GPULease
	for _, l := range all.Items {
		ended := l.Status.Phase == v1alpha1.LeaseExpired || l.Status.Phase == v1alpha1.LeaseReleased || l.Status.Phase == v1alpha1.LeaseReclaimed
		if l.Spec.Cluster == name && l.DeletionTimestamp == nil && !ended {
			mine = append(mine, l)
		}
	}
	failed, err := allowance.Apply(ctx, local, allowance.Totals(mine), gpus)
	if err != nil {
		return err
	}
	for ns, why := range failed {
		log.Printf("namespace %s: %v", ns, why)
	}
	for _, l := range mine {
		ready, message := true, ""
		if why := failed[l.Namespace]; why != nil {
			ready, message = false, why.Error()
		}
		if l.Status.Ready == ready && l.Status.Message == message {
			continue
		}
		l.Status.Ready, l.Status.Message = ready, message
		if err := hub.Status().Update(ctx, &l); err != nil {
			return err
		}
	}
	return nil
}

// report writes this cluster's GPUCluster status on the hub.
func report(ctx context.Context, local, hub client.Client, name string, nodes []corev1.Node) error {
	var pods corev1.PodList
	if err := local.List(ctx, &pods); err != nil {
		return err
	}
	managed, err := allowance.Managed(ctx, local)
	if err != nil {
		return err
	}
	cluster := &v1alpha1.GPUCluster{}
	err = hub.Get(ctx, client.ObjectKey{Name: name}, cluster)
	if apierrors.IsNotFound(err) {
		cluster.ObjectMeta = metav1.ObjectMeta{Name: name}
		err = hub.Create(ctx, cluster)
	}
	if err != nil {
		return err
	}
	cluster.Status = v1alpha1.GPUClusterStatus{LastHeartbeat: metav1.Now(), Pools: discovery.Discover(nodes, pods.Items, managed)}
	return hub.Status().Update(ctx, cluster)
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
