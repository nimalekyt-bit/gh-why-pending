package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/nimalekyt-bit/gh-why-pending/internal/github"
)

type previousCheck struct {
	Name     string `json:"name"`
	Commit   string `json:"commit"`
	Source   string `json:"source"`
	Workflow string `json:"workflow,omitempty"`
	Path     string `json:"path,omitempty"`
	URL      string `json:"url"`
}

func matchesCheckName(check github.Check, name string) bool {
	return check.Name == name || check.Workflow != "" && check.Workflow+" / "+check.Name == name
}

func (report *prReport) addCheckHistory(ctx context.Context, source githubSource, pr github.PullRequest, missing []*prCheck) map[string]string {
	if len(missing) == 0 {
		return nil
	}
	history, err := source.CheckHistory(ctx, pr)
	if err != nil {
		report.Warnings = append(report.Warnings, fmt.Sprintf("Could not read all recent check history: %v", err))
	}
	type runKey struct {
		repo github.Repository
		id   int64
	}
	runPaths := make(map[runKey]string)
	paths := make(map[string]string)
	for _, entry := range history {
		for _, check := range missing {
			if check.Previous != nil || !matchesCheckName(entry.Check, check.Name) ||
				check.AppID > 0 && entry.Check.AppID != check.AppID {
				continue
			}
			ref, ok := entry.Check.ActionsJob(pr)
			if !ok {
				continue
			}
			key := runKey{repo: ref.Repository, id: ref.RunID}
			path, lookedUp := runPaths[key]
			if !lookedUp {
				run, err := source.Run(ctx, ref.Repository, ref.RunID)
				if err != nil {
					report.Warnings = append(report.Warnings, fmt.Sprintf("Could not read the workflow path for previous run %d: %v", ref.RunID, err))
				} else {
					path = historicalWorkflowPath(run.Path)
				}
				runPaths[key] = path
			}
			check.Previous = &previousCheck{
				Name: entry.Check.Name, Commit: entry.Commit, Source: entry.Source, URL: entry.Check.URL,
				Workflow: entry.Check.Workflow, Path: path,
			}
			if path != "" && strings.EqualFold(ref.Repository.String(), pr.Repository.String()) {
				paths[check.Name] = path
			}
		}
	}
	return paths
}

func historicalWorkflowPath(value string) string {
	if !strings.HasPrefix(value, workflowDirectory) {
		return ""
	}
	// The run API can suffix the filename with a Git ref.
	value, _, _ = strings.Cut(value, "@refs/")
	path, _ := workflowPath(value)
	return path
}
