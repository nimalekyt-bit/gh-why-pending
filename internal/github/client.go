package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const defaultHost = "github.com"

var ErrNotFound = errors.New("GitHub resource not found")

var (
	hostPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]*$`)
	repoPattern = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)
	httpStatus  = regexp.MustCompile(`(?m)(?:^(?:gh: )?HTTP |\(HTTP )([1-5][0-9]{2})(?::|\)[ \t\r]*$)`)
	pullNumber  = regexp.MustCompile(`^[0-9]+$`)
)

type Repository struct {
	Host  string
	Owner string
	Name  string
}

func (r Repository) String() string {
	name := r.Owner + "/" + r.Name
	if r.hostname() == defaultHost {
		return name
	}
	return r.hostname() + "/" + name
}

func (r Repository) QualifiedName() string {
	return r.hostname() + "/" + r.Owner + "/" + r.Name
}

func (r Repository) hostname() string {
	if r.Host == "" {
		return defaultHost
	}
	return r.Host
}

func (r Repository) endpoint(path string) string {
	return "repos/" + url.PathEscape(r.Owner) + "/" + url.PathEscape(r.Name) + "/" + path
}

func parseRepository(raw, host string) (Repository, error) {
	parts := strings.Split(raw, "/")
	if len(parts) == 3 {
		host = parts[0]
		parts = parts[1:]
	}
	if len(parts) != 2 || !hostPattern.MatchString(host) || !validRepoPart(parts[0]) || !validRepoPart(parts[1]) {
		return Repository{}, fmt.Errorf("invalid GitHub repository %q: use [HOST/]OWNER/REPO", raw)
	}
	return Repository{Host: strings.ToLower(host), Owner: parts[0], Name: parts[1]}, nil
}

func validRepoPart(part string) bool {
	return repoPattern.MatchString(part) && part != "." && part != ".."
}

func parsePullURL(raw string) (Repository, int, error) {
	invalid := errors.New("invalid pull request URL: use https://HOST/OWNER/REPO/pull/NUMBER")
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || !hostPattern.MatchString(u.Host) {
		return Repository{}, 0, invalid
	}
	parts := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	if len(parts) < 4 || parts[2] != "pull" {
		return Repository{}, 0, invalid
	}
	repo, err := parseRepository(parts[0]+"/"+parts[1], u.Host)
	if err != nil {
		return Repository{}, 0, invalid
	}
	number, err := parsePullNumber(parts[3])
	if err != nil {
		return Repository{}, 0, invalid
	}
	return repo, number, nil
}

func parsePullNumber(raw string) (int, error) {
	number, err := strconv.Atoi(raw)
	if err != nil || number < 1 || !pullNumber.MatchString(raw) {
		return 0, fmt.Errorf("invalid pull request number %q: use a positive number or a GitHub pull request URL", raw)
	}
	return number, nil
}

type commandRunner func(context.Context, ...string) (stdout, stderr []byte, err error)

// Client reads GitHub through the installed gh CLI and its configured authentication.
type Client struct {
	run commandRunner
}

func NewClient() *Client {
	return &Client{run: runGH}
}

func runGH(ctx context.Context, args ...string) ([]byte, []byte, error) {
	executable := "gh"
	if path := os.Getenv("GH_PATH"); os.Getenv("GH_EXTENSION") == "1" && filepath.IsAbs(path) {
		executable = path
	}
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

type commandError struct {
	status  int
	message string
	cause   error
}

func (e *commandError) Error() string {
	if e.message != "" {
		return e.message
	}
	return e.cause.Error()
}

func (e *commandError) Unwrap() error { return e.cause }

func (e *commandError) Is(target error) bool {
	return target == ErrNotFound && e.status == 404
}

// RetryDelay reports whether a later observation can recover and how long
// to back off when GitHub has rate-limited the CLI.
func RetryDelay(err error) (time.Duration, bool) {
	if errors.Is(err, ErrPullRequestChanged) || errors.Is(err, context.DeadlineExceeded) {
		return 0, true
	}
	var command *commandError
	if !errors.As(err, &command) {
		return 0, false
	}
	message := strings.ToLower(command.message)
	if command.status == 429 || strings.Contains(message, "rate limit") {
		return time.Minute, true
	}
	return 0, command.status >= 500 || command.status == 0 &&
		(strings.Contains(message, "timeout") || strings.Contains(message, "connection reset") || strings.Contains(message, "unexpected eof"))
}

func (c *Client) execute(ctx context.Context, args ...string) ([]byte, error) {
	stdout, stderr, err := c.run(ctx, args...)
	if err == nil {
		return stdout, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if errors.Is(err, exec.ErrNotFound) {
		return nil, fmt.Errorf("install GitHub CLI (gh) and add it to PATH: %w", err)
	}
	message := strings.TrimSpace(string(stderr))
	status := 0
	if matches := httpStatus.FindAllStringSubmatch(message, -1); len(matches) != 0 {
		status, _ = strconv.Atoi(matches[len(matches)-1][1])
	}
	return nil, &commandError{status: status, message: message, cause: err}
}

func (c *Client) get(ctx context.Context, repo Repository, endpoint string, paginate bool) ([]byte, error) {
	args := []string{"api", "--method", "GET", "--hostname", repo.hostname(), "--header", "Accept: application/vnd.github+json"}
	if paginate {
		args = append(args, "--paginate")
	}
	output, err := c.execute(ctx, append(args, endpoint)...)
	if err != nil {
		return nil, fmt.Errorf("read GitHub %s: %w", endpoint, err)
	}
	return output, nil
}

func (c *Client) getJSON(ctx context.Context, repo Repository, endpoint string, target any) error {
	output, err := c.get(ctx, repo, endpoint, false)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(output, target); err != nil {
		return fmt.Errorf("decode GitHub response for %s: %w", endpoint, err)
	}
	return nil
}

func getPages[Page any](ctx context.Context, c *Client, repo Repository, endpoint string) ([]Page, error) {
	output, err := c.get(ctx, repo, endpoint, true)
	if err != nil {
		return nil, err
	}
	return decodePages[Page](output, endpoint)
}

func decodePages[Page any](output []byte, operation string) ([]Page, error) {
	decoder := json.NewDecoder(bytes.NewReader(output))
	var pages []Page
	for {
		var page Page
		err := decoder.Decode(&page)
		if errors.Is(err, io.EOF) {
			if len(pages) == 0 {
				return nil, fmt.Errorf("empty GitHub response for %s", operation)
			}
			return pages, nil
		}
		if err != nil {
			return nil, fmt.Errorf("decode GitHub response for %s: %w", operation, err)
		}
		pages = append(pages, page)
	}
}
