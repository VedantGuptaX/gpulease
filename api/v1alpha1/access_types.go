package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// DefaultMappingName is the one RoleMapping in use.
const DefaultMappingName = "default"

// Subjects are login users and groups, as the cluster's authentication reports them.
type Subjects struct {
	// +optional
	Users []string `json:"users,omitempty"`
	// +optional
	Groups []string `json:"groups,omitempty"`
}

// EnvironmentRoles says who administers and who belongs to one environment.
type EnvironmentRoles struct {
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
	// Admins file requests for this environment and approve where it is listed.
	// +optional
	Admins Subjects `json:"admins,omitempty"`
	// Members can only view.
	// +optional
	Members Subjects `json:"members,omitempty"`
}

// RoleMappingSpec links logins to roles.
type RoleMappingSpec struct {
	// SuperAdmins edit the policy and this mapping, and label namespaces.
	// +optional
	SuperAdmins Subjects `json:"superAdmins,omitempty"`
	// +optional
	// +listType=map
	// +listMapKey=name
	Environments []EnvironmentRoles `json:"environments,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Cluster
// +kubebuilder:validation:XValidation:rule="self.metadata.name == 'default'",message="the mapping must be named default"
type RoleMapping struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              RoleMappingSpec `json:"spec"`
}

// +kubebuilder:object:root=true
type RoleMappingList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []RoleMapping `json:"items"`
}

// Decision is an approver's answer.
// +kubebuilder:validation:Enum=Approve;Reject
type Decision string

const (
	Approve Decision = "Approve"
	Reject  Decision = "Reject"
)

// GPUApprovalSpec is one signature. It cannot change once filed.
// +kubebuilder:validation:XValidation:rule="has(self.request) != has(self.reclaim)",message="name either a request or a reclaim"
type GPUApprovalSpec struct {
	// Request is the name of a GPURequest in the same namespace.
	// +optional
	Request string `json:"request,omitempty"`
	// Reclaim is the name of a GPUReclaim in the same namespace, signed by a holder.
	// +optional
	Reclaim string `json:"reclaim,omitempty"`
	// Environment the approver signs for.
	// +kubebuilder:validation:MinLength=1
	Environment string   `json:"environment"`
	Decision    Decision `json:"decision"`
	// +optional
	// +kubebuilder:validation:MaxLength=500
	Reason string `json:"reason,omitempty"`
	// Approver is filled in by the cluster from the login. Anything typed here is replaced.
	// +optional
	Approver string `json:"approver,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:resource:shortName=gapproval
// +kubebuilder:printcolumn:name="Request",type=string,JSONPath=`.spec.request`
// +kubebuilder:printcolumn:name="Env",type=string,JSONPath=`.spec.environment`
// +kubebuilder:printcolumn:name="Decision",type=string,JSONPath=`.spec.decision`
// +kubebuilder:printcolumn:name="Approver",type=string,JSONPath=`.spec.approver`
type GPUApproval struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="a decision cannot be changed"
	Spec GPUApprovalSpec `json:"spec"`
}

// +kubebuilder:object:root=true
type GPUApprovalList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []GPUApproval `json:"items"`
}

func init() {
	SchemeBuilder.Register(&RoleMapping{}, &RoleMappingList{}, &GPUApproval{}, &GPUApprovalList{})
}
