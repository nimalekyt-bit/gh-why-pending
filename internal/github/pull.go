package github

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
)

const workflowDirectory = ".github/workflows/"

type PullRequest struct {
	Repository     Repository
	RepositoryID   int64
	Number         int
	URL            string
	State          string
	BaseRef        string
	BaseSHA        string
	HeadRef        string
	HeadSHA        string
	HeadRepository string
	MergeSHA       string
	Mergeable      *bool
	ChangedFiles   int
	Commits        int
}

type gitSide struct {
	Ref  string `json:"ref"`
	SHA  string `json:"sha"`
	Repo struct {
		ID       int64                  `json:"id"`
		FullName string                 `json:"full_name"`
		URL      string                 `json:"url"`
		Name     string                 `json:"name"`
		Owner    struct{ Login string } `json:"owner"`
	} `json:"repo"`
}

func (c *Client) PullRequest(ctx context.Context, selector, repoOverride string) (PullRequest, error) {
	repo, number, err := c.resolvePull(ctx, selector, repoOverride)
	if err != nil {
		return PullRequest{}, err
	}
	var data struct {
		Number       int     `json:"number"`
		URL          string  `json:"html_url"`
		State        string  `json:"state"`
		Base         gitSide `json:"base"`
		Head         gitSide `json:"head"`
		MergeSHA     string  `json:"merge_commit_sha"`
		Mergeable    *bool   `json:"mergeable"`
		ChangedFiles int     `json:"changed_files"`
		Commits      int     `json:"commits"`
	}
	endpoint := repo.endpoint("pulls/" + strconv.Itoa(number))
	if err := c.getJSON(ctx, repo, endpoint, &data); err != nil {
		return PullRequest{}, err
	}
	if data.Number != number || data.Base.SHA == "" || data.Head.SHA == "" || data.Base.Ref == "" || data.Head.Ref == "" {
		return PullRequest{}, fmt.Errorf("GitHub returned incomplete pull request metadata for %s#%d", repo, number)
	}
	if data.Base.Repo.FullName != "" {
		canonical, err := parseRepository(data.Base.Repo.FullName, repo.hostname())
		if err != nil {
			return PullRequest{}, fmt.Errorf("invalid base repository in pull request metadata: %w", err)
		}
		if canonical.Host != repo.hostname() {
			return PullRequest{}, fmt.Errorf("pull request base repository must be on the selected GitHub host")
		}
		repo = canonical
	}
	return PullRequest{
		Repository: repo, RepositoryID: data.Base.Repo.ID, Number: data.Number, URL: data.URL, State: data.State,
		BaseRef: data.Base.Ref, BaseSHA: data.Base.SHA, HeadRef: data.Head.Ref, HeadSHA: data.Head.SHA,
		HeadRepository: data.Head.Repo.FullName, MergeSHA: data.MergeSHA, Mergeable: data.Mergeable,
		ChangedFiles: data.ChangedFiles, Commits: data.Commits,
	}, nil
}

func (c *Client) resolvePull(ctx context.Context, selector, repoOverride string) (Repository, int, error) {
	selector = strings.TrimSpace(selector)
	host := os.Getenv("GH_HOST")
	if host == "" {
		host = defaultHost
	}
	var override Repository
	if repoOverride != "" {
		var err error
		override, err = parseRepository(repoOverride, host)
		if err != nil {
			return Repository{}, 0, err
		}
	}
	if strings.Contains(selector, "://") {
		repo, number, err := parsePullURL(selector)
		if err != nil {
			return Repository{}, 0, err
		}
		if repoOverride != "" && !strings.EqualFold(repo.String(), override.String()) {
			return Repository{}, 0, fmt.Errorf("pull request URL is for %s, which does not match --repo %s", repo, override)
		}
		// Confirm custom hosts before gh can attach its enterprise credentials to a pasted URL.
		if repoOverride == "" && repo.Host != defaultHost && !strings.EqualFold(repo.Host, host) {
			return Repository{}, 0, fmt.Errorf("confirm the Enterprise host with --repo %s or set GH_HOST=%s", repo, repo.Host)
		}
		return repo, number, nil
	}
	numberText := strings.TrimPrefix(selector, "#")
	if pullNumber.MatchString(numberText) {
		number, err := parsePullNumber(numberText)
		if err != nil {
			return Repository{}, 0, err
		}
		if repoOverride != "" {
			return override, number, nil
		}
		selector = strconv.Itoa(number)
	} else if selector == "" && repoOverride != "" {
		return Repository{}, 0, fmt.Errorf("give a pull request number, URL, or branch when using --repo")
	}
	args := []string{"pr", "view", "--json", "url"}
	if repoOverride != "" {
		// An explicit GitHub.com override must take precedence over GH_HOST.
		args = append(args, "--repo", override.QualifiedName())
	}
	if selector != "" {
		args = append(args, "--", selector)
	}
	output, err := c.execute(ctx, args...)
	if err != nil {
		return Repository{}, 0, fmt.Errorf("find pull request with gh pr view: %w", err)
	}
	var locator struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(output, &locator); err != nil {
		return Repository{}, 0, fmt.Errorf("decode gh pr view response: %w", err)
	}
	repo, number, err := parsePullURL(locator.URL)
	if err == nil && repoOverride != "" && !strings.EqualFold(repo.String(), override.String()) {
		return Repository{}, 0, fmt.Errorf("pull request selected by gh pr view is for %s, which does not match --repo %s", repo, override)
	}
	return repo, number, err
}

type FileList struct {
	Files    []File
	Complete bool
}

type File struct {
	Path         string `json:"filename"`
	PreviousPath string `json:"previous_filename"`
}

func (c *Client) Files(ctx context.Context, pr PullRequest) (FileList, error) {
	endpoint := pr.Repository.endpoint("pulls/" + strconv.Itoa(pr.Number) + "/files?per_page=100")
	pages, err := getPages[[]File](ctx, c, pr.Repository, endpoint)
	if err != nil {
		return FileList{}, err
	}
	var files []File
	for _, page := range pages {
		files = append(files, page...)
	}
	return FileList{Files: files, Complete: len(files) == pr.ChangedFiles}, nil
}

func workflowFileName(path string) (string, error) {
	name := strings.TrimPrefix(path, workflowDirectory)
	if strings.ContainsAny(name, `/\`) || (!strings.HasSuffix(name, ".yml") && !strings.HasSuffix(name, ".yaml")) {
		return "", fmt.Errorf("invalid workflow path %q: use a YAML file in .github/workflows", path)
	}
	return name, nil
}

func (c *Client) Workflow(ctx context.Context, repo Repository, path, sha string) ([]byte, error) {
	name, err := workflowFileName(path)
	if err != nil {
		return nil, err
	}
	if sha == "" {
		return nil, fmt.Errorf("the commit SHA is required to read workflow %s", path)
	}
	query := url.Values{"ref": {sha}}.Encode()
	endpoint := repo.endpoint("contents/" + workflowDirectory + url.PathEscape(name) + "?" + query)
	var data struct {
		Type     string `json:"type"`
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
	}
	if err := c.getJSON(ctx, repo, endpoint, &data); err != nil {
		return nil, err
	}
	if data.Type != "file" || data.Encoding != "base64" {
		return nil, fmt.Errorf("GitHub did not return file content for %s at %s", path, sha)
	}
	content, err := base64.StdEncoding.DecodeString(data.Content)
	if err != nil {
		return nil, fmt.Errorf("decode GitHub workflow %s: %w", path, err)
	}
	return content, nil
}

// DefaultBranch resolves the repository's current default branch to a pinned revision.
func (c *Client) DefaultBranch(ctx context.Context, repo Repository) (string, error) {
	// Without a `sha` parameter, the commit list starts at the repository's default branch.
	endpoint := repo.endpoint("commits?per_page=1")
	var commits []struct {
		SHA string `json:"sha"`
	}
	if err := c.getJSON(ctx, repo, endpoint, &commits); err != nil {
		return "", err
	}
	if len(commits) == 0 || commits[0].SHA == "" {
		return "", fmt.Errorf("GitHub did not return the default branch commit for %s", repo)
	}
	return commits[0].SHA, nil
}

func (c *Client) HeadCommitMessage(ctx context.Context, pr PullRequest) (string, error) {
	if pr.HeadSHA == "" {
		return "", fmt.Errorf("the pull request head SHA is required to read its commit message")
	}
	var data struct {
		Commit *struct {
			Message string `json:"message"`
		} `json:"commit"`
	}
	path := "commits/" + url.PathEscape(pr.HeadSHA)
	repo := pr.Repository
	err := c.getJSON(ctx, repo, repo.endpoint(path), &data)
	if errors.Is(err, ErrNotFound) && pr.HeadRepository != "" && !strings.EqualFold(pr.HeadRepository, repo.Owner+"/"+repo.Name) {
		// The base repository may not expose a commit from a separate fork.
		fork, parseErr := parseRepository(pr.HeadRepository, repo.hostname())
		if parseErr != nil {
			return "", fmt.Errorf("invalid head repository in pull request metadata: %w", parseErr)
		}
		if !strings.EqualFold(fork.Host, repo.hostname()) {
			return "", fmt.Errorf("pull request head repository must be on the base repository's GitHub host")
		}
		err = c.getJSON(ctx, fork, fork.endpoint(path), &data)
	}
	if err != nil {
		return "", err
	}
	if data.Commit == nil {
		return "", fmt.Errorf("GitHub did not return the head commit for %s#%d", repo, pr.Number)
	}
	return data.Commit.Message, nil
}
