// Package approval decides who must approve what. It is pure: no cluster access.
package approval

import (
	"errors"
	"fmt"
	"slices"

	"github.com/VedantGuptaX/gpulease/api/v1alpha1"
)

// WholeResource is the resource name of a full card.
const WholeResource = "nvidia.com/gpu"

// IsWholeGPU reports whether a request amounts to a whole card. For slices it compares
// memory, including what the same namespace already asks for in slices (earlierMiB),
// so that splitting a card into several requests does not avoid a rule.
func IsWholeGPU(resource string, count int32, sliceMiB, earlierMiB, cardMiB int64, thresholdPercent int32) (bool, error) {
	if resource == WholeResource {
		return true, nil
	}
	if sliceMiB <= 0 || cardMiB <= 0 {
		return false, errors.New("GPU memory size is not known yet")
	}
	return (int64(count)*sliceMiB+earlierMiB)*100 >= cardMiB*int64(thresholdPercent), nil
}

// Required returns the approvals a request needs, sorted by environment.
// Every matching rule adds its approvers. No matching rule is an error: nothing is approved by default.
func Required(environment, resource string, whole bool, rules []v1alpha1.ApprovalRule) ([]v1alpha1.RequiredApproval, error) {
	byEnv := map[string][]string{}
	for _, rule := range rules {
		m := rule.Match
		if len(m.Environments) > 0 && !slices.Contains(m.Environments, environment) {
			continue
		}
		if len(m.Resources) > 0 && !slices.Contains(m.Resources, resource) {
			continue
		}
		if m.WholeGPU != nil && *m.WholeGPU != whole {
			continue
		}
		for _, approver := range rule.Approvers {
			if approver == v1alpha1.OwnEnvironment {
				approver = environment
			}
			if !slices.Contains(byEnv[approver], rule.Name) {
				byEnv[approver] = append(byEnv[approver], rule.Name)
			}
		}
	}
	if len(byEnv) == 0 {
		return nil, fmt.Errorf("no policy rule matches, so nobody can approve this request")
	}
	var result []v1alpha1.RequiredApproval
	for env, names := range byEnv {
		result = append(result, v1alpha1.RequiredApproval{Environment: env, Rules: names})
	}
	slices.SortFunc(result, func(a, b v1alpha1.RequiredApproval) int {
		if a.Environment < b.Environment {
			return -1
		}
		return 1
	})
	return result, nil
}

// Holder is capacity an emergency request would take.
type Holder struct{ Environment string }

// Reclaim returns who must approve taking capacity from the holders.
// Normally that is each holder. A forced reclaim needs only the super admin, but
// only when enabled, and never against a protected environment.
func Reclaim(holders []Holder, policy v1alpha1.EmergencyReclaim, force bool) ([]string, error) {
	if len(holders) == 0 {
		return nil, errors.New("there is nothing to reclaim")
	}
	var owners []string
	for _, h := range holders {
		if !slices.Contains(owners, h.Environment) {
			owners = append(owners, h.Environment)
		}
	}
	slices.Sort(owners)
	if !force {
		return owners, nil
	}
	if !policy.Force.Enabled {
		return nil, errors.New("forced reclaim is turned off")
	}
	protected := policy.Force.ProtectedEnvironments
	if len(protected) == 0 {
		protected = []string{"prod"}
	}
	for _, owner := range owners {
		if slices.Contains(protected, owner) {
			return nil, fmt.Errorf("%s is protected: only its admin can give up its capacity", owner)
		}
	}
	return []string{v1alpha1.SuperAdmin}, nil
}
