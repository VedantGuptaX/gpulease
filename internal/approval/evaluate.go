package approval

import (
	"fmt"
	"slices"
	"strings"

	"github.com/VedantGuptaX/gpulease/api/v1alpha1"
)

// Result is where a request stands after counting the signatures.
type Result struct {
	Approvals []v1alpha1.RequiredApproval
	Phase     v1alpha1.RequestPhase // Pending, Queued or Rejected
	Message   string
}

// Evaluate counts decisions, oldest first, against the required approvals.
// Filing a request signs for the requester's own environment. One person signs for
// one environment only. A rejection from any required environment rejects the request.
func Evaluate(required []v1alpha1.RequiredApproval, ownEnvironment, requestedBy string, decisions []v1alpha1.GPUApprovalSpec) Result {
	approvals := slices.Clone(required)
	signed := map[string]bool{} // people who have already signed
	for i := range approvals {
		approvals[i].ApprovedBy = ""
		if approvals[i].Environment == ownEnvironment && requestedBy != "" {
			approvals[i].ApprovedBy = requestedBy
			signed[requestedBy] = true
		}
	}
	var ignored string
	for _, d := range decisions {
		i := slices.IndexFunc(approvals, func(a v1alpha1.RequiredApproval) bool { return a.Environment == d.Environment })
		if i < 0 || d.Approver == "" {
			continue
		}
		if d.Decision == v1alpha1.Reject {
			msg := "rejected for " + d.Environment + " by " + d.Approver
			if d.Reason != "" {
				msg += ": " + d.Reason
			}
			return Result{Approvals: approvals, Phase: v1alpha1.RequestRejected, Message: msg}
		}
		if approvals[i].ApprovedBy != "" {
			continue
		}
		if signed[d.Approver] {
			ignored = fmt.Sprintf(" (%s already signed once; another %s admin must approve)", d.Approver, d.Environment)
			continue
		}
		approvals[i].ApprovedBy = d.Approver
		signed[d.Approver] = true
	}
	var waiting []string
	for _, a := range approvals {
		if a.ApprovedBy == "" {
			waiting = append(waiting, a.Environment)
		}
	}
	if len(waiting) == 0 && len(approvals) > 0 {
		return Result{Approvals: approvals, Phase: v1alpha1.RequestQueued, Message: "approved, waiting for capacity"}
	}
	return Result{Approvals: approvals, Phase: v1alpha1.RequestPending,
		Message: "waiting for approval from: " + strings.Join(waiting, ", ") + ignored}
}
