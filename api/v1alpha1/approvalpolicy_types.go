package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

const (
	// DefaultPolicyName is the one ApprovalPolicy the hub reads.
	DefaultPolicyName = "default"
	// OwnEnvironment as an approver means the requester's own environment.
	OwnEnvironment = "own"
	// SuperAdmin is the approver of a forced reclaim.
	SuperAdmin = "super-admin"
)

// RuleMatch selects requests. Every field that is set must match; an empty match selects all.
type RuleMatch struct {
	// +optional
	Environments []string `json:"environments,omitempty"`
	// +optional
	Resources []string `json:"resources,omitempty"`
	// WholeGPU matches requests that amount to a whole card (true) or do not (false), judged by memory.
	// +optional
	WholeGPU *bool `json:"wholeGPU,omitempty"`
}

// ApprovalRule adds approvers to the requests it matches.
type ApprovalRule struct {
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
	// +optional
	Match RuleMatch `json:"match,omitempty"`
	// Approvers are environment names whose admin must approve, or "own".
	// +kubebuilder:validation:MinItems=1
	Approvers []string `json:"approvers"`
}

// ForceReclaim lets the super admin take capacity without the owner's approval.
type ForceReclaim struct {
	// +kubebuilder:default=false
	Enabled bool `json:"enabled"`
	// ProtectedEnvironments can never be force-reclaimed. If empty, prod is protected.
	// +optional
	ProtectedEnvironments []string `json:"protectedEnvironments,omitempty"`
}

// EmergencyReclaim configures taking capacity back for an urgent request.
type EmergencyReclaim struct {
	// +kubebuilder:default={enabled: false}
	Force ForceReclaim `json:"force,omitempty"`
	// Notice is the time a workload gets before its capacity is taken.
	// +kubebuilder:validation:Type=string
	// +kubebuilder:default="15m"
	Notice metav1.Duration `json:"notice,omitempty"`
}

// ApprovalPolicySpec holds every approval setting.
type ApprovalPolicySpec struct {
	// +kubebuilder:validation:Type=string
	// +kubebuilder:validation:MaxLength=32
	// +kubebuilder:validation:XValidation:rule="duration(self) > duration('0s')",message="approvalTimeout must be positive"
	// +kubebuilder:default="24h"
	ApprovalTimeout metav1.Duration `json:"approvalTimeout,omitempty"`
	// WholeGPUThresholdPercent is the share of one card's memory from which slices count as a whole GPU.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=100
	// +kubebuilder:default=85
	WholeGPUThresholdPercent int32 `json:"wholeGPUThresholdPercent,omitempty"`
	// ExpiryWarning is how long before its end a lease shows Expiring.
	// +kubebuilder:validation:Type=string
	// +kubebuilder:default="15m"
	ExpiryWarning metav1.Duration `json:"expiryWarning,omitempty"`
	// HoldAfter is how long a request waits before newer ones may no longer pass it.
	// +kubebuilder:validation:Type=string
	// +kubebuilder:default="1h"
	HoldAfter metav1.Duration `json:"holdAfter,omitempty"`
	// MaxDurations limits how long one request or extension may ask for, per environment.
	// +optional
	MaxDurations []MaxDuration `json:"maxDurations,omitempty"`
	// All matching rules add up.
	Rules []ApprovalRule `json:"rules"`
	// +kubebuilder:default={}
	EmergencyReclaim EmergencyReclaim `json:"emergencyReclaim,omitempty"`
}

// MaxDuration is the longest an environment may ask for in one go.
type MaxDuration struct {
	Environment string `json:"environment"`
	// +kubebuilder:validation:Type=string
	Duration metav1.Duration `json:"duration"`
}

// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Cluster
// +kubebuilder:validation:XValidation:rule="self.metadata.name == 'default'",message="the policy must be named default"
type ApprovalPolicy struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              ApprovalPolicySpec `json:"spec"`
}

// +kubebuilder:object:root=true
type ApprovalPolicyList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ApprovalPolicy `json:"items"`
}

func init() { SchemeBuilder.Register(&ApprovalPolicy{}, &ApprovalPolicyList{}) }
