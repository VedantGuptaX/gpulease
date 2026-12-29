package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// LeasePhase is the state of a granted lease.
// +kubebuilder:validation:Enum=Active;Expiring;Released;Expired;Reclaimed
type LeasePhase string

// GPULeaseSpec is capacity granted to a request. Only the expiry may change.
// +kubebuilder:validation:XValidation:rule="self.request == oldSelf.request && self.cluster == oldSelf.cluster && self.resource == oldSelf.resource && self.count == oldSelf.count",message="only expiresAt can change"
type GPULeaseSpec struct {
	Request  string `json:"request"`
	Cluster  string `json:"cluster"`
	Resource string `json:"resource"`
	// +kubebuilder:validation:Minimum=1
	Count     int32       `json:"count"`
	ExpiresAt metav1.Time `json:"expiresAt"`
}

// GPULeaseStatus is written only by the hub.
type GPULeaseStatus struct {
	Phase LeasePhase `json:"phase,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:resource:shortName=glease
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Cluster",type=string,JSONPath=`.spec.cluster`
// +kubebuilder:printcolumn:name="Resource",type=string,JSONPath=`.spec.resource`
// +kubebuilder:printcolumn:name="Count",type=integer,JSONPath=`.spec.count`
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Expires",type=string,JSONPath=`.spec.expiresAt`
type GPULease struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              GPULeaseSpec   `json:"spec"`
	Status            GPULeaseStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type GPULeaseList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []GPULease `json:"items"`
}

func init() { SchemeBuilder.Register(&GPULease{}, &GPULeaseList{}) }
