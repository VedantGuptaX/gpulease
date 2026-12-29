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
	"github.com/VedantGuptaX/gpulease/internal/discovery"
)

const interval = 30 * time.Second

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
		ctx, cancel := context.WithTimeout(context.Background(), interval)
		if err := report(ctx, local, hub, name); err != nil {
			log.Printf("report failed, will retry: %v", err)
		}
		cancel()
		time.Sleep(interval)
	}
}

// report reads local nodes and pods and writes this cluster's GPUCluster status on the hub.
func report(ctx context.Context, local, hub client.Client, name string) error {
	var nodes corev1.NodeList
	if err := local.List(ctx, &nodes); err != nil {
		return err
	}
	var pods corev1.PodList
	if err := local.List(ctx, &pods); err != nil {
		return err
	}
	cluster := &v1alpha1.GPUCluster{}
	err := hub.Get(ctx, client.ObjectKey{Name: name}, cluster)
	if apierrors.IsNotFound(err) {
		cluster.ObjectMeta = metav1.ObjectMeta{Name: name}
		err = hub.Create(ctx, cluster)
	}
	if err != nil {
		return err
	}
	cluster.Status = v1alpha1.GPUClusterStatus{LastHeartbeat: metav1.Now(), Pools: discovery.Discover(nodes.Items, pods.Items)}
	return hub.Status().Update(ctx, cluster)
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
