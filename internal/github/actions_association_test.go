package github

import "testing"

func TestRunMatchesPullRequestRevisionAndBase(t *testing.T) {
	pr := PullRequest{
		Repository: Repository{Owner: "Team", Name: "Project"}, RepositoryID: 431,
		Number: 23, HeadSHA: "pr-head",
	}
	legacy := RunPullRequest{Number: 23}
	foreign := RunPullRequest{Number: 23, HeadSHA: "pr-head", BaseRepositoryURL: "https://api.github.com/repos/fork/project"}
	current := RunPullRequest{Number: 23, HeadSHA: "pr-head", BaseRepositoryURL: "https://api.github.com/repos/team/project"}

	for _, tt := range []struct {
		name  string
		links []RunPullRequest
		want  bool
	}{
		{"legacy run head", []RunPullRequest{legacy}, true},
		{"different revision", []RunPullRequest{{Number: 23, HeadSHA: "old-head", BaseRepository: "team/project"}}, false},
		{"different number", []RunPullRequest{{Number: 24, HeadSHA: "pr-head", BaseRepository: "team/project"}}, false},
		{"URL alone", []RunPullRequest{current}, true},
		{"known foreign URL", []RunPullRequest{foreign}, false},
		{"foreign and matching candidates", []RunPullRequest{foreign, current}, true},
		{"ambiguous legacy candidate", []RunPullRequest{foreign, legacy}, false},
		{"matching full name", []RunPullRequest{{Number: 23, BaseRepository: "team/project"}}, true},
		{"matching repository ID", []RunPullRequest{{Number: 23, BaseRepositoryID: 431}}, true},
		{"different repository ID", []RunPullRequest{{Number: 23, BaseRepository: "team/project", BaseRepositoryID: 432}}, false},
		{"different host", []RunPullRequest{{Number: 23, BaseRepositoryURL: "https://ghe.example.com/api/v3/repos/team/project"}}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			run := Run{HeadSHA: "pr-head", PullRequests: tt.links}
			if got := run.MatchesPullRequest(pr); got != tt.want {
				t.Fatalf("MatchesPullRequest() = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestRunMatchesEnterpriseRepositoryURL(t *testing.T) {
	for _, tt := range []struct {
		host string
		url  string
	}{
		{"ghe.example.com", "https://ghe.example.com/api/v3/repos/team/project"},
		{"example.ghe.com", "https://api.example.ghe.com/repos/team/project"},
	} {
		t.Run(tt.host, func(t *testing.T) {
			pr := PullRequest{Repository: Repository{Host: tt.host, Owner: "team", Name: "project"}, Number: 23, HeadSHA: "pr-head"}
			run := Run{HeadSHA: "pr-head", PullRequests: []RunPullRequest{{Number: 23, BaseRepositoryURL: tt.url}}}
			if !run.MatchesPullRequest(pr) {
				t.Fatalf("could not match base URL %s", tt.url)
			}
		})
	}
}
