package approval

import (
	"testing"

	"github.com/VedantGuptaX/gpulease/api/v1alpha1"
)

func TestEvaluate(t *testing.T) {
	need := []v1alpha1.RequiredApproval{{Environment: "dev"}, {Environment: "prod"}}
	yes := func(env, who string) v1alpha1.GPUApprovalSpec {
		return v1alpha1.GPUApprovalSpec{Environment: env, Approver: who, Decision: v1alpha1.Approve}
	}
	no := func(env, who string) v1alpha1.GPUApprovalSpec {
		return v1alpha1.GPUApprovalSpec{Environment: env, Approver: who, Decision: v1alpha1.Reject, Reason: "busy"}
	}
	cases := []struct {
		name      string
		requester string
		decisions []v1alpha1.GPUApprovalSpec
		want      v1alpha1.RequestPhase
	}{
		{"filing signs only own environment", "dana", nil, v1alpha1.RequestPending},
		{"both signed", "dana", []v1alpha1.GPUApprovalSpec{yes("prod", "pat")}, v1alpha1.RequestQueued},
		{"same person cannot sign twice", "dana", []v1alpha1.GPUApprovalSpec{yes("prod", "dana")}, v1alpha1.RequestPending},
		{"someone else can then sign", "dana", []v1alpha1.GPUApprovalSpec{yes("prod", "dana"), yes("prod", "pat")}, v1alpha1.RequestQueued},
		{"any rejection wins", "dana", []v1alpha1.GPUApprovalSpec{yes("prod", "pat"), no("prod", "priya")}, v1alpha1.RequestRejected},
		{"environment not required is ignored", "dana", []v1alpha1.GPUApprovalSpec{yes("test", "tom"), no("test", "tom")}, v1alpha1.RequestPending},
		{"unnamed decision is ignored", "dana", []v1alpha1.GPUApprovalSpec{yes("prod", "")}, v1alpha1.RequestPending},
		{"unnamed requester signs nothing", "", []v1alpha1.GPUApprovalSpec{yes("prod", "pat")}, v1alpha1.RequestPending},
	}
	for _, c := range cases {
		got := Evaluate(need, "dev", c.requester, c.decisions)
		if got.Phase != c.want {
			t.Errorf("%s: got %s (%s), want %s", c.name, got.Phase, got.Message, c.want)
		}
	}
	if Evaluate(nil, "dev", "dana", nil).Phase != v1alpha1.RequestPending {
		t.Error("no required approvals must never count as approved")
	}
}
