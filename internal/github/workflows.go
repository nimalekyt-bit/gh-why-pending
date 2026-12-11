package github

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"strings"
)

type WorkflowFile struct {
	Path string
	Data []byte
}

const workflowTreeQuery = `
query($owner: String!, $repo: String!, $expression: String!) {
  repository(owner: $owner, name: $repo) {
    object(expression: $expression) {
      __typename
      ... on Tree { entries { name type object { ... on Blob { isTruncated text } } } }
    }
  }
}`

// Workflows reads the workflow directory at a pinned revision in one request.
func (c *Client) Workflows(ctx context.Context, repo Repository, sha string) ([]WorkflowFile, error) {
	args := append(graphqlArgs(repo, workflowTreeQuery), "-f", "expression="+sha+":"+strings.TrimSuffix(workflowDirectory, "/"))
	output, err := c.execute(ctx, args...)
	if err != nil {
		return nil, err
	}
	var response struct {
		Data struct {
			Repository struct {
				Object *struct {
					Type    string `json:"__typename"`
					Entries []struct {
						Name   string
						Type   string
						Object struct {
							IsTruncated bool
							Text        *string
						}
					}
				}
			}
		}
	}
	if err := json.Unmarshal(output, &response); err != nil {
		return nil, fmt.Errorf("decode GitHub workflow directory: %w", err)
	}
	tree := response.Data.Repository.Object
	if tree == nil {
		return nil, nil
	}
	if tree.Type != "Tree" {
		return nil, fmt.Errorf("%s is not a directory at the selected revision", workflowDirectory)
	}
	var files []WorkflowFile
	var unavailable []string
	for _, entry := range tree.Entries {
		ext := path.Ext(entry.Name)
		if entry.Type != "blob" || (ext != ".yml" && ext != ".yaml") {
			continue
		}
		filename := workflowDirectory + entry.Name
		if entry.Object.IsTruncated || entry.Object.Text == nil {
			unavailable = append(unavailable, filename)
			continue
		}
		files = append(files, WorkflowFile{Path: filename, Data: []byte(*entry.Object.Text)})
	}
	if len(unavailable) > 0 {
		return files, fmt.Errorf("GitHub did not return full workflow contents for %s", strings.Join(unavailable, ", "))
	}
	return files, nil
}
