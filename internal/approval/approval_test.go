package approval

import (
	"reflect"
	"strings"
	"testing"

	"github.com/VedantGuptaX/gpulease/api/v1alpha1"
)

const card = 144384 // H200

func TestIsWholeGPU(t *testing.T) {
	cases := []struct {
		name     string
		resource string
		count    int32
		slice    int64
		earlier  int64
		percent  int32
		want     bool
	}{
		{"a whole GPU", WholeResource, 1, 0, 0, 85, true},
		{"2 x 18GB", "nvidia.com/mig-1g.18gb", 2, 18432, 0, 85, false},
		{"2 x 35GB", "nvidia.com/mig-2g.35gb", 2, 35840, 0, 85, false},
		{"6 x 18GB", "nvidia.com/mig-1g.18gb", 6, 18432, 0, 85, false},
		{"7 x 18GB", "nvidia.com/mig-1g.18gb", 7, 18432, 0, 85, true},
		{"7 x 18GB, strict", "nvidia.com/mig-1g.18gb", 7, 18432, 0, 100, false},
		{"2 x 71GB", "nvidia.com/mig-3g.71gb", 2, 72704, 0, 85, true},
		{"split: 3 after 4", "nvidia.com/mig-1g.18gb", 3, 18432, 4 * 18432, 85, true},
	}
	for _, c := range cases {
		got, err := IsWholeGPU(c.resource, c.count, c.slice, c.earlier, card, c.percent)
		if err != nil || got != c.want {
			t.Errorf("%s: got %v %v, want %v", c.name, got, err, c.want)
		}
	}
	if _, err := IsWholeGPU("nvidia.com/mig-1g.18gb", 1, 0, 0, card, 85); err == nil {
		t.Error("unknown slice memory must be an error")
	}
	if _, err := IsWholeGPU("nvidia.com/mig-1g.18gb", 1, 18432, 0, 0, 85); err == nil {
		t.Error("unknown card memory must be an error")
	}
}

func TestRequired(t *testing.T) {
	yes := true
	rules := []v1alpha1.ApprovalRule{
		{Name: "own-environment", Approvers: []string{"own"}},
		{Name: "whole-gpu-from-dev", Match: v1alpha1.RuleMatch{Environments: []string{"dev"}, WholeGPU: &yes}, Approvers: []string{"prod"}},
	}
	envs := func(env string, whole bool) string {
		got, err := Required(env, WholeResource, whole, rules)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, a := range got {
			out = append(out, a.Environment)
		}
		return strings.Join(out, ",")
	}
	for _, c := range []struct {
		env   string
		whole bool
		want  string
	}{{"dev", false, "dev"}, {"dev", true, "dev,prod"}, {"test", true, "test"}, {"prod", true, "prod"}} {
		if got := envs(c.env, c.whole); got != c.want {
			t.Errorf("%s whole=%v: got %s, want %s", c.env, c.whole, got, c.want)
		}
	}
	if _, err := Required("dev", WholeResource, true, nil); err == nil {
		t.Error("no rules must not approve anything")
	}
}

func TestReclaim(t *testing.T) {
	off := v1alpha1.EmergencyReclaim{}
	on := v1alpha1.EmergencyReclaim{Force: v1alpha1.ForceReclaim{Enabled: true}}
	devTest := []Holder{{"test"}, {"dev"}, {"dev"}}

	check := func(name string, holders []Holder, p v1alpha1.EmergencyReclaim, force bool, want []string) {
		got, err := Reclaim(holders, p, force)
		if (want == nil) != (err != nil) || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %v %v, want %v", name, got, err, want)
		}
	}
	check("owners approve", devTest, off, false, []string{"dev", "test"})
	check("prod owner approves", []Holder{{"prod"}}, on, false, []string{"prod"})
	check("force is off", devTest, off, true, nil)
	check("force", devTest, on, true, []string{"super-admin"})
	check("prod cannot be forced", []Holder{{"dev"}, {"prod"}}, on, true, nil)
	check("custom protected list", []Holder{{"prod-eu"}}, v1alpha1.EmergencyReclaim{Force: v1alpha1.ForceReclaim{Enabled: true, ProtectedEnvironments: []string{"prod-eu"}}}, true, nil)
	check("nothing to take", nil, on, true, nil)
}
