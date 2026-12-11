package releasesmoke

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	fixtureMode = "WHY_PENDING_RELEASE_GH_FIXTURE"
	fixtureRepo = "smoke/release-fixture"
	fixturePR   = "https://github.com/" + fixtureRepo + "/pull/42"
	fixtureHead = "try-native"
)

func TestMain(m *testing.M) {
	if mode := os.Getenv(fixtureMode); mode != "" {
		reply, err := ghResponse(mode, os.Args[1:])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println(reply)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestReleaseArtifact(t *testing.T) {
	dir := os.Getenv("WHY_PENDING_RELEASE_DIR")
	if dir == "" {
		t.Skip("requires staged release artifacts")
	}
	tag := os.Getenv("WHY_PENDING_RELEASE_TAG")
	platform := os.Getenv("WHY_PENDING_RELEASE_PLATFORM")
	if tag == "" || platform != runtime.GOOS+"-"+runtime.GOARCH {
		t.Fatalf("release smoke needs a tag and a native runner for %q, got %s-%s", platform, runtime.GOOS, runtime.GOARCH)
	}

	name := "gh-why-pending_" + tag + "_" + platform
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	binary, err := filepath.Abs(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	verifyChecksum(t, binary)
	// Artifact downloads use a generic file mode on Unix.
	if runtime.GOOS != "windows" {
		if err := os.Chmod(binary, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	version, err := exec.CommandContext(ctx, binary, "--version").CombinedOutput()
	if err != nil || strings.TrimSpace(string(version)) != tag {
		t.Fatalf("staged version = %q, error = %v, want %s", version, err, tag)
	}

	gh, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Run("ready watch", func(t *testing.T) {
		runReport(t, ctx, binary, gh, "ready", "--watch")
	})
	t.Run("draft exit code", func(t *testing.T) {
		runReport(t, ctx, binary, gh, "draft")
	})
}

func verifyChecksum(t *testing.T, binary string) {
	t.Helper()
	manifest, err := os.ReadFile(filepath.Join(filepath.Dir(binary), "checksums.txt"))
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("%x  %s", sha256.Sum256(content), filepath.Base(binary))
	for line := range strings.Lines(string(manifest)) {
		if strings.TrimSpace(line) == want {
			return
		}
	}
	t.Fatalf("staged binary does not match its checksum in checksums.txt: %s", binary)
}

func runReport(t *testing.T, ctx context.Context, binary, gh, mode string, flags ...string) {
	t.Helper()
	args := append([]string{fixtureHead, "-R", fixtureRepo, "--json", "--exit-code"}, flags...)
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Env = append(os.Environ(), "GH_EXTENSION=1", "GH_PATH="+gh, "GH_HOST=github.com",
		fixtureMode+"="+mode, "GH_TOKEN=", "GITHUB_TOKEN=", "GH_ENTERPRISE_TOKEN=", "GITHUB_ENTERPRISE_TOKEN=")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	var exit *exec.ExitError
	code := 0
	if errors.As(err, &exit) {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatalf("run staged report: %v", err)
	}
	wantState, wantCode := "ready", 0
	if mode == "draft" {
		wantState, wantCode = "blocked", 3
	}
	if code != wantCode || stderr.Len() != 0 {
		t.Fatalf("report exited %d, want %d\nstderr: %s\nstdout: %s", code, wantCode, &stderr, output)
	}

	var report struct {
		Repository     string `json:"repository"`
		PullRequest    int    `json:"pull_request"`
		ChecksComplete bool   `json:"checks_complete"`
		Readiness      struct {
			State    string `json:"state"`
			Blockers []struct {
				Code string `json:"code"`
			} `json:"blockers"`
		} `json:"readiness"`
		Checks []struct {
			Name  string `json:"name"`
			State string `json:"state"`
		} `json:"checks"`
	}
	if err := json.Unmarshal(output, &report); err != nil {
		t.Fatalf("expected a JSON report, got %q: %v", output, err)
	}
	if report.Repository != fixtureRepo || report.PullRequest != 42 || report.Readiness.State != wantState ||
		!report.ChecksComplete || len(report.Checks) != 1 || report.Checks[0].Name != "Release fixture" ||
		report.Checks[0].State != "success" {
		t.Fatalf("unexpected report: %s", output)
	}
	if mode == "draft" && (len(report.Readiness.Blockers) != 1 || report.Readiness.Blockers[0].Code != "draft") {
		t.Fatalf("expected draft blocker: %s", output)
	}
}

func ghResponse(mode string, args []string) (string, error) {
	if slices.Equal(args, []string{"pr", "view", "--json", "url", "--repo", "github.com/" + fixtureRepo, "--", fixtureHead}) {
		return `{"url":"` + fixturePR + `"}`, nil
	}
	if len(args) >= 4 && slices.Equal(args[:3], []string{"api", "--method", "GET"}) {
		switch args[len(args)-1] {
		case "repos/" + fixtureRepo + "/pulls/42":
			return `{"number":42,"state":"open","mergeable":true,"html_url":"` + fixturePR + `",
				"base":{"ref":"main","sha":"base"},"head":{"ref":"try-native","sha":"head"},"merge_commit_sha":"merge"}`, nil
		case "repos/" + fixtureRepo + "/branches/main":
			return `{"name":"main","protection":{"required_status_checks":{"contexts":["Release fixture"]}}}`, nil
		case "repos/" + fixtureRepo + "/rules/branches/main":
			return `[]`, nil
		}
	}
	if len(args) >= 2 && slices.Equal(args[:2], []string{"api", "graphql"}) && slices.Contains(args, "number=42") {
		read := slices.ContainsFunc(args, func(arg string) bool {
			return strings.HasPrefix(strings.TrimSpace(strings.TrimPrefix(arg, "query=")), "query(")
		})
		if read {
			return checkRollup(mode, slices.Contains(args, "merge=true")), nil
		}
	}
	return "", fmt.Errorf("unexpected GitHub CLI command: %q", args)
}

func checkRollup(mode string, merge bool) string {
	rollup := `"statusCheckRollup":{"contexts":{"nodes":[{"__typename":"CheckRun","name":"Release fixture",
		"status":"COMPLETED","conclusion":"SUCCESS","isRequired":true}]}}`
	commits := `"potentialMergeCommit":{"oid":"merge"},"commits":{"nodes":[{"commit":{"oid":"head",` + rollup + `}}]}`
	if merge {
		commits = `"potentialMergeCommit":{"oid":"merge",` + rollup + `}`
	}
	mergeState := "CLEAN"
	if mode == "draft" {
		mergeState = "BLOCKED"
	}
	return fmt.Sprintf(`{"data":{"repository":{"pullRequest":{"headRefOid":"head","baseRefName":"main",
		"baseRefOid":"base","state":"OPEN","isDraft":%t,"mergeStateStatus":%q,%s}}}}`,
		mode == "draft", mergeState, commits)
}
