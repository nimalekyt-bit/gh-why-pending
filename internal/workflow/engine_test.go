package workflow

import (
	"strings"
	"testing"
)

const filteredWorkflow = "name: CI\n" +
	"on:\n" +
	"  pull_request:\n" +
	"    branches: [main]\n" +
	"    paths:\n" +
	"      - 'packages/api/**'\n" +
	"      - '!packages/api/docs/**'\n" +
	"      - 'packages/api/docs/publish.md'\n"

func TestEvaluateFilters(t *testing.T) {
	tests := []struct {
		name   string
		yaml   string
		input  Input
		status string
		reason string
		detail string
		line   int
	}{
		{
			name:   "scalar shorthand",
			yaml:   "on: pull_request\n",
			input:  Input{Event: "pull_request"},
			status: "matches", reason: "trigger_matches", detail: "synchronize", line: 1,
		},
		{
			name:   "sequence shorthand",
			yaml:   "on:\n  - push\n  - pull_request\n",
			input:  Input{Event: "pull_request", Activity: "reopened"},
			status: "matches", reason: "trigger_matches", detail: "reopened", line: 3,
		},
		{
			name:   "empty mapping",
			yaml:   "on:\n  pull_request: {}\n",
			input:  Input{Event: "pull_request", Activity: "opened"},
			status: "matches", reason: "trigger_matches", detail: "opened", line: 2,
		},
		{
			name:   "mapping shorthand",
			yaml:   "on:\n  pull_request:\n",
			input:  Input{Event: "pull_request"},
			status: "matches", reason: "trigger_matches", detail: "synchronize", line: 2,
		},
		{
			name:   "different event only",
			yaml:   "on:\n  push:\n    branches: [main]\n",
			input:  Input{Event: "pull_request"},
			status: "not_configured", reason: "event_not_configured", detail: "on.pull_request", line: 1,
		},
		{
			name:   "default activities",
			yaml:   "on: pull_request\n",
			input:  Input{Event: "pull_request", Activity: "labeled"},
			status: "skipped", reason: "activity_filtered", detail: "opened, synchronize, reopened", line: 1,
		},
		{
			name:   "custom activities",
			yaml:   "on:\n  pull_request:\n    types: [opened, ready_for_review]\n",
			input:  Input{Event: "pull_request", Activity: "synchronize"},
			status: "skipped", reason: "activity_filtered", detail: "ready_for_review", line: 3,
		},
		{
			name:   "branch takes precedence over changed file cap",
			yaml:   filteredWorkflow,
			input:  Input{Event: "pull_request", BaseBranch: "release", ChangedFiles: 4000},
			status: "skipped", reason: "branch_filtered", detail: "release", line: 4,
		},
		{
			name:   "base branch exclusion",
			yaml:   "on:\n  pull_request_target:\n    branches-ignore:\n      - 'releases/**'\n",
			input:  Input{Event: "pull_request_target", BaseBranch: "releases/stable"},
			status: "skipped", reason: "branch_filtered", detail: "releases/**", line: 4,
		},
		{
			name:   "base branch re-inclusion",
			yaml:   "on:\n  pull_request:\n    branches: ['releases/**', '!releases/**-alpha', 'releases/test-alpha']\n",
			input:  Input{Event: "pull_request", BaseBranch: "releases/test-alpha"},
			status: "matches", reason: "trigger_matches", detail: "releases/test-alpha", line: 3,
		},
		{
			name:   "PR changes docs rather than packages",
			yaml:   filteredWorkflow,
			input:  Input{Event: "pull_request", BaseBranch: "main", Files: []File{{Path: "docs/install.md"}}, FilesComplete: true, ChangedFiles: 1},
			status: "skipped", reason: "path_filtered", detail: "docs/install.md", line: 5,
		},
		{
			name:   "ordered negative path",
			yaml:   filteredWorkflow,
			input:  Input{Event: "pull_request", BaseBranch: "main", Files: []File{{Path: "packages/api/docs/design.md"}}, FilesComplete: true, ChangedFiles: 1},
			status: "skipped", reason: "path_filtered", detail: "!packages/api/docs/**", line: 7,
		},
		{
			name:   "ordered positive re-inclusion",
			yaml:   filteredWorkflow,
			input:  Input{Event: "pull_request", BaseBranch: "main", Files: []File{{Path: "packages/api/docs/publish.md"}}, FilesComplete: true, ChangedFiles: 1},
			status: "matches", reason: "trigger_matches", detail: "packages/api/docs/publish.md", line: 8,
		},
		{
			name:   "matching file passes paths-ignore",
			yaml:   "on:\n  pull_request:\n    paths-ignore:\n      - 'docs/**'\n",
			input:  Input{Event: "pull_request", Files: []File{{Path: "docs/install.md"}, {Path: "cmd/main.go"}}, FilesComplete: true, ChangedFiles: 2},
			status: "matches", reason: "trigger_matches", detail: "cmd/main.go", line: 3,
		},
		{
			name:   "every changed file matches paths-ignore",
			yaml:   "on:\n  pull_request:\n    paths-ignore:\n      - 'docs/**'\n      - '**/*.txt'\n",
			input:  Input{Event: "pull_request", Files: []File{{Path: "docs/install.md"}, {Path: "terms.txt"}}, FilesComplete: true, ChangedFiles: 2},
			status: "skipped", reason: "path_filtered", detail: "docs/**", line: 4,
		},
		{
			name:   "no changed files to match",
			yaml:   filteredWorkflow,
			input:  Input{Event: "pull_request", BaseBranch: "main", FilesComplete: true},
			status: "skipped", reason: "path_filtered", detail: "no changed files", line: 5,
		},
		{
			name:   "API number suggests missing files",
			yaml:   filteredWorkflow,
			input:  Input{Event: "pull_request", BaseBranch: "main", Files: []File{{Path: "docs/install.md"}}, FilesComplete: true, ChangedFiles: 2},
			status: "unknown", reason: "path_data_incomplete", detail: "incomplete", line: 5,
		},
		{
			name:   "API count and file listing come from different snapshots",
			yaml:   filteredWorkflow,
			input:  Input{Event: "pull_request", BaseBranch: "main", Files: []File{{Path: "packages/api/latest.go"}, {Path: "docs/install.md"}}, FilesComplete: true, ChangedFiles: 1},
			status: "unknown", reason: "path_data_incomplete", detail: "incomplete", line: 5,
		},
		{
			name:   "file listing unavailable",
			yaml:   filteredWorkflow,
			input:  Input{Event: "pull_request", BaseBranch: "main"},
			status: "unknown", reason: "path_data_incomplete", detail: "incomplete", line: 5,
		},
		{
			name:   "current GitHub diff window",
			yaml:   filteredWorkflow,
			input:  Input{Event: "pull_request", BaseBranch: "main", ChangedFiles: 3001},
			status: "unknown", reason: "path_file_limit", detail: "3000", line: 5,
		},
		{
			name:   "merge conflict blocks pull_request",
			yaml:   "on: pull_request\n",
			input:  Input{Event: "pull_request", Conflicted: true},
			status: "skipped", reason: "merge_conflict", detail: "merge conflict",
		},
		{
			name:   "merge conflict itself does not block pull_request_target",
			yaml:   "on: pull_request_target\n",
			input:  Input{Event: "pull_request_target", Conflicted: true},
			status: "matches", reason: "trigger_matches", detail: "on.pull_request_target", line: 1,
		},
		{
			name:   "missing base branch",
			yaml:   "on:\n  pull_request:\n    branches: [main]\n",
			input:  Input{Event: "pull_request"},
			status: "unknown", reason: "base_branch_unknown", detail: "base branch", line: 3,
		},
		{
			name:   "sequence aliased from another event",
			yaml:   "on:\n  push:\n    paths: &scope\n      - 'packages/api/**'\n  pull_request:\n    paths: *scope\n",
			input:  Input{Event: "pull_request", Files: []File{{Path: "packages/api/main.go"}}, FilesComplete: true, ChangedFiles: 1},
			status: "matches", reason: "trigger_matches", detail: "packages/api/**", line: 4,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := Evaluate([]byte(test.yaml), test.input)
			if err != nil {
				t.Fatal(err)
			}
			if got.Status != test.status || got.Reason != test.reason || got.Line != test.line || !strings.Contains(got.Detail, test.detail) {
				t.Fatalf("Evaluate() = %+v, want status %s, reason %s, line %d and detail containing %q", got, test.status, test.reason, test.line, test.detail)
			}
		})
	}
}

func TestEvaluateRenamedPaths(t *testing.T) {
	for _, test := range []struct {
		name   string
		files  []File
		status string
		reason string
	}{
		{"rename outside the filter", []File{{Path: "docs/main.go", PreviousPath: "packages/api/main.go"}}, "unknown", "renamed_path_ambiguous"},
		{"rename into the filter", []File{{Path: "packages/api/main.go", PreviousPath: "docs/main.go"}}, "unknown", "renamed_path_ambiguous"},
		{"rename within the filter", []File{{Path: "packages/api/main.go", PreviousPath: "packages/api/old.go"}}, "matches", "trigger_matches"},
		{"rename of unrelated paths", []File{{Path: "docs/main.go", PreviousPath: "tools/main.go"}}, "skipped", "path_filtered"},
		{"another file clearly qualifies", []File{{Path: "docs/main.go", PreviousPath: "packages/api/old.go"}, {Path: "packages/api/deploy.go"}}, "matches", "trigger_matches"},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := Evaluate([]byte(filteredWorkflow), Input{
				Event: "pull_request", BaseBranch: "main", Files: test.files, FilesComplete: true, ChangedFiles: len(test.files),
			})
			if err != nil {
				t.Fatal(err)
			}
			if got.Status != test.status || got.Reason != test.reason {
				t.Fatalf("Evaluate() = %+v, want status %s and reason %s", got, test.status, test.reason)
			}
		})
	}
}

func TestEvaluateRejectsMalformedFilters(t *testing.T) {
	for _, test := range []struct{ yaml, message string }{
		{"on:\n  pull_request:\n    paths: 'packages/**'\n", "line 3"},
		{"on:\n  pull_request:\n    paths: ['packages/**']\n    paths-ignore: ['docs/**']\n", "line 4"},
		{"on:\n  pull_request:\n    paths: ['!docs/**']\n", "at least one include pattern"},
		{"on:\n  pull_request:\n    paths-ignore: ['!docs/**']\n", "negated pattern"},
		{"on:\n  pull_request:\n    paths: ['[a-]']\n", "invalid paths pattern"},
		{"on:\n  pull_request:\n    paths: [null]\n", "nonempty string"},
		{"on:\n  pull_request:\n    branches: [main]\n    branches: [stable]\n", "repeated key"},
		{"on:\n  pull_request:\n    path: ['packages/**']\n", "unsupported pull_request filter"},
		{"on:\n  pull_request: false\n", "settings must be a mapping"},
		{"on:\n  pull_request:\n    paths: [unclosed\n", "read workflow YAML"},
		{"on: pull_request\n---\non: push\n", "single workflow YAML document"},
	} {
		_, err := Evaluate([]byte(test.yaml), Input{Event: "pull_request"})
		if err == nil || !strings.Contains(err.Error(), test.message) {
			t.Errorf("Evaluate(%q) error = %v, want %q", test.yaml, err, test.message)
		}
	}
}
