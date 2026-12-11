package github

import "testing"

func TestPendingDeploymentsReadsEnvironmentAndPermission(t *testing.T) {
	repo := Repository{Host: "github.com", Owner: "team", Name: "app"}
	client := withCalls(t, call{
		args: apiArgs("github.com", "repos/team/app/actions/runs/71/pending_deployments", false),
		stdout: `[{"environment":{"name":"production"},"current_user_can_approve":false,"reviewers":[{"type":"Team"}]},
			{"environment":{"name":"preview"},"wait_timer":5,"wait_timer_started_at":"2026-12-12T06:20:00Z"}]`,
	})
	got, err := client.PendingDeployments(t.Context(), repo, 71)
	if err != nil || len(got) != 2 || got[0].Environment != "production" || !got[0].HasReviewers ||
		got[0].CanApprove == nil || *got[0].CanApprove || got[1].Environment != "preview" ||
		got[1].WaitTimerMinutes != 5 || got[1].WaitTimerStartedAt == nil || got[1].CanApprove != nil {
		t.Fatalf("pending deployments: %+v, %v", got, err)
	}
}
