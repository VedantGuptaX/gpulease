package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// EnvironmentLabel on a namespace names the environment its requests belong to.
const EnvironmentLabel = "gpulease.dev/environment"

// RequestPhase is where a request is in its life.
// +kubebuilder:validation:Enum=Pending;Queued;Active;Extended;Released;Expired;Reclaimed;Rejected
type RequestPhase string

const (
	RequestPending   RequestPhase = "Pending" // waiting for approval
	RequestQueued    RequestPhase = "Queued"  // approved, waiting for capacity
	RequestActive    RequestPhase = "Active"
	RequestExtended  RequestPhase = "Extended" // an extension that has been applied
	RequestReleased  RequestPhase = "Released"
	RequestExpired   RequestPhase = "Expired"
	RequestReclaimed RequestPhase = "Reclaimed"
	RequestRejected  RequestPhase = "Rejected"
)

// GPURequestSpec is what someone asks for. It cannot change once filed.
type GPURequestSpec struct {
	// Resource is nvidia.com/gpu or a MIG slice such as nvidia.com/mig-1g.18gb.
	// +kubebuilder:validation:Pattern=`^nvidia\.com/(gpu|mig-[0-9]+g\.[0-9]+gb)$`
	Resource string `json:"resource"`
	// +kubebuilder:validation:Minimum=1
	Count int32 `json:"count"`
	// Duration is how long the lease should last, for example 4h.
	// +kubebuilder:validation:Type=string
	// +kubebuilder:validation:MaxLength=32
	// +kubebuilder:validation:XValidation:rule="duration(self) > duration('0s')",message="duration must be positive"
	Duration metav1.Duration `json:"duration"`
	// +kubebuilder:validation:MinLength=3
	// +kubebuilder:validation:MaxLength=500
	Purpose string `json:"purpose"`
	// Cluster restricts placement to one cluster. Empty means any.
	// +optional
	Cluster string `json:"cluster,omitempty"`
	// Extends names an active request in this namespace whose lease should last Duration longer.
	// Resource and count must match it.
	// +optional
	Extends string `json:"extends,omitempty"`
	// RequestedBy is filled in by the cluster from the login. Anything typed here is replaced.
	// +optional
	RequestedBy string `json:"requestedBy,omitempty"`
}

// GPURequestStatus is written only by the hub.
type GPURequestStatus struct {
	Phase       RequestPhase `json:"phase,omitempty"`
	Environment string       `json:"environment,omitempty"`
	Message     string       `json:"message,omitempty"`
	Lease       string       `json:"lease,omitempty"`

	// Approvals are decided once, from the policy in force at that moment.
	Approvals []RequiredApproval `json:"approvals,omitempty"`
	// Approvers is the same list as text, for display.
	Approvers         string       `json:"approvers,omitempty"`
	CountedAsWholeGPU bool         `json:"countedAsWholeGPU,omitempty"`
	PolicyGeneration  int64        `json:"policyGeneration,omitempty"`
	ApproveBy         *metav1.Time `json:"approveBy,omitempty"`
	QueuedAt          *metav1.Time `json:"queuedAt,omitempty"`
}

// RequiredApproval is one environment whose admin must approve, and the rules that asked for it.
type RequiredApproval struct {
	Environment string   `json:"environment"`
	Rules       []string `json:"rules"`
	// ApprovedBy is empty until that environment has approved.
	// +optional
	ApprovedBy string `json:"approvedBy,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:resource:shortName=greq
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Env",type=string,JSONPath=`.status.environment`
// +kubebuilder:printcolumn:name="Resource",type=string,JSONPath=`.spec.resource`
// +kubebuilder:printcolumn:name="Count",type=integer,JSONPath=`.spec.count`
// +kubebuilder:printcolumn:name="Duration",type=string,JSONPath=`.spec.duration`
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Approvers",type=string,JSONPath=`.status.approvers`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type GPURequest struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="a request cannot be changed; file a new one"
	Spec   GPURequestSpec   `json:"spec"`
	Status GPURequestStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type GPURequestList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []GPURequest `json:"items"`
}

func init() { SchemeBuilder.Register(&GPURequest{}, &GPURequestList{}) }
