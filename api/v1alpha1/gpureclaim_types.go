package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// ReclaimPhase is where a reclaim is in its life.
// +kubebuilder:validation:Enum=Pending;Noticed;Completed;Refused;Rejected;Expired;Cancelled
type ReclaimPhase string

const (
	ReclaimPending   ReclaimPhase = "Pending" // waiting for the holders
	ReclaimNoticed   ReclaimPhase = "Noticed" // agreed; holders have their notice
	ReclaimCompleted ReclaimPhase = "Completed"
	ReclaimRefused   ReclaimPhase = "Refused"
	ReclaimRejected  ReclaimPhase = "Rejected"
	ReclaimExpired   ReclaimPhase = "Expired" // not answered in time
	ReclaimCancelled ReclaimPhase = "Cancelled"
)

// GPUReclaimSpec asks for capacity back so that a queued request can be granted.
type GPUReclaimSpec struct {
	// Request is the name of a queued GPURequest in the same namespace.
	// +kubebuilder:validation:MinLength=1
	Request string `json:"request"`
	// Force skips the holders' approval. Super admin only, and only if the policy allows it.
	// +optional
	Force bool `json:"force,omitempty"`
	// +kubebuilder:validation:MinLength=3
	// +kubebuilder:validation:MaxLength=500
	Reason string `json:"reason"`
	// RequestedBy is filled in by the cluster from the login.
	// +optional
	RequestedBy string `json:"requestedBy,omitempty"`
}

// ReclaimTarget is one lease that would be taken.
type ReclaimTarget struct {
	Namespace   string `json:"namespace"`
	Lease       string `json:"lease"`
	Environment string `json:"environment"`
	Count       int32  `json:"count"`
}

// GPUReclaimStatus is written only by the hub.
type GPUReclaimStatus struct {
	Phase     ReclaimPhase       `json:"phase,omitempty"`
	Message   string             `json:"message,omitempty"`
	Cluster   string             `json:"cluster,omitempty"`
	Targets   []ReclaimTarget    `json:"targets,omitempty"`
	Approvals []RequiredApproval `json:"approvals,omitempty"`
	Approvers string             `json:"approvers,omitempty"`
	ApproveBy *metav1.Time       `json:"approveBy,omitempty"`
	// ExecuteAt is when the targeted leases end.
	ExecuteAt *metav1.Time `json:"executeAt,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:resource:shortName=greclaim
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Request",type=string,JSONPath=`.spec.request`
// +kubebuilder:printcolumn:name="Force",type=boolean,JSONPath=`.spec.force`
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Approvers",type=string,JSONPath=`.status.approvers`
// +kubebuilder:printcolumn:name="Takes-At",type=string,JSONPath=`.status.executeAt`
type GPUReclaim struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="a reclaim cannot be changed; delete it and file a new one"
	Spec   GPUReclaimSpec   `json:"spec"`
	Status GPUReclaimStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type GPUReclaimList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []GPUReclaim `json:"items"`
}

func init() { SchemeBuilder.Register(&GPUReclaim{}, &GPUReclaimList{}) }
