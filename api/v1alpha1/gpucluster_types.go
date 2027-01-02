// Package v1alpha1 contains the gpulease.dev API.
// +kubebuilder:object:generate=true
// +groupName=gpulease.dev
package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/scheme"
)

var (
	GroupVersion  = schema.GroupVersion{Group: "gpulease.dev", Version: "v1alpha1"}
	SchemeBuilder = &scheme.Builder{GroupVersion: GroupVersion}
	AddToScheme   = SchemeBuilder.AddToScheme
)

// ManagedLabel marks a namespace on a GPU cluster whose GPU limit is set by GPULease.
const ManagedLabel = "gpulease.dev/managed"

// GPUPool is the capacity of one GPU resource in a cluster, for example whole H200s or one MIG size.
type GPUPool struct {
	Resource  string `json:"resource"` // Kubernetes resource name, e.g. nvidia.com/gpu
	Model     string `json:"model"`
	MemoryMiB int64  `json:"memoryMiB"`
	Total     int64  `json:"total"`
	Used      int64  `json:"used"`
	Free      int64  `json:"free"`
	// External is the part of Used held by namespaces GPULease does not manage.
	// +optional
	External int64 `json:"external,omitempty"`
}

// GPUClusterStatus is written by the agent running in that cluster.
type GPUClusterStatus struct {
	LastHeartbeat metav1.Time `json:"lastHeartbeat,omitempty"`
	Pools         []GPUPool   `json:"pools,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Cluster
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Resources",type=string,JSONPath=`.status.pools[*].resource`
// +kubebuilder:printcolumn:name="Total",type=string,JSONPath=`.status.pools[*].total`
// +kubebuilder:printcolumn:name="Free",type=string,JSONPath=`.status.pools[*].free`
// +kubebuilder:printcolumn:name="Heartbeat",type=date,JSONPath=`.status.lastHeartbeat`
type GPUCluster struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Status            GPUClusterStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type GPUClusterList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []GPUCluster `json:"items"`
}

func init() { SchemeBuilder.Register(&GPUCluster{}, &GPUClusterList{}) }
