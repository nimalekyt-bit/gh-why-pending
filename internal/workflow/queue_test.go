package workflow

import "testing"

func TestMergeGroupUsesChecksRequestedAndTargetsBaseBranch(t *testing.T) {
	data := []byte("on:\n  merge_group:\n    types: [checks_requested]\n    branches: [main]\n")
	cases := []struct {
		activity string
		branch   string
		reason   string
	}{
		{"", "main", "trigger_matches"},
		{"checks_requested", "release", "branch_filtered"},
		{"synchronize", "main", "activity_filtered"},
	}
	for _, tt := range cases {
		result, err := Evaluate(data, Input{Event: "merge_group", Activity: tt.activity, BaseBranch: tt.branch})
		if err != nil || result.Reason != tt.reason {
			t.Errorf("merge group %q on %q: %+v, %v", tt.activity, tt.branch, result, err)
		}
	}
}
