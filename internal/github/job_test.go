package github

import "testing"

func TestActionsJobReferencesUseThePRRepositoryOrFork(t *testing.T) {
	pr := checkTestPR()
	pr.HeadRepository = "users/project"
	cases := []struct {
		url  string
		app  string
		want string
	}{
		{"https://github.com/team/project/actions/runs/48584637926/job/149287491794#step:5:1", "github-actions", "team/project"},
		{"https://github.com/users/project/actions/runs/48584637926/job/149287491794", "github-actions", "users/project"},
		{"https://github.com/another/project/actions/runs/48584637926/job/149287491794", "github-actions", ""},
		{"https://example.net/team/project/actions/runs/48584637926/job/149287491794", "github-actions", ""},
		{"https://github.com/team/project/actions/runs/48584637926/job/149287491794", "other-ci", ""},
	}
	for _, tt := range cases {
		check := Check{Kind: "check_run", App: tt.app, URL: tt.url}
		ref, ok := check.ActionsJob(pr)
		if ok != (tt.want != "") || ok && (ref.Repository.String() != tt.want || ref.RunID != 48584637926 || ref.JobID != 149287491794) {
			t.Errorf("job link %s: %+v, %v", tt.url, ref, ok)
		}
	}
}

func TestReadExactJobAttempt(t *testing.T) {
	ref := JobRef{Repository: checkTestPR().Repository, RunID: 8, JobID: 11}
	client := withCalls(t, call{
		args:   apiArgs("github.com", "repos/team/project/actions/jobs/11", false),
		stdout: `{"id":11,"run_id":8,"run_attempt":2,"name":"Test","steps":[{"name":"Run tests","number":3,"conclusion":"failure"}]}`,
	})
	job, err := client.Job(t.Context(), ref)
	if err != nil || job.Attempt != 2 || len(job.Steps) != 1 || job.Steps[0].Number != 3 {
		t.Fatalf("job: %+v, %v", job, err)
	}
}
