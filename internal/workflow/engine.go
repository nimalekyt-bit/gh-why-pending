// Package workflow models the documented GitHub Actions filters for pull requests.
package workflow

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

const maxChangedFiles = 3000

type Input struct {
	Event         string
	Activity      string
	BaseBranch    string
	Files         []File
	FilesComplete bool
	ChangedFiles  int
	Commits       int
	Conflicted    bool
}

type File struct {
	Path         string
	PreviousPath string
}

type Result struct {
	Status string `json:"status"`
	Reason string `json:"reason"`
	Detail string `json:"detail"`
	Line   int    `json:"line,omitempty"`
}

// Evaluate describes how the supplied workflow revision would handle this PR
// event. GitHub's workflow runs are separate evidence of what actually happened.
func Evaluate(data []byte, input Input) (Result, error) {
	if input.Event != "pull_request" && input.Event != "pull_request_target" && input.Event != "merge_group" {
		return Result{}, fmt.Errorf("unsupported workflow event %q", input.Event)
	}
	trigger, err := parseTrigger(data, input.Event)
	if err != nil {
		return Result{}, err
	}
	event := "on." + input.Event
	if !trigger.configured {
		return Result{
			Status: "not_configured",
			Reason: "event_not_configured",
			Detail: fmt.Sprintf("The workflow has no %s trigger.", event),
			Line:   trigger.line,
		}, nil
	}

	if input.Event == "pull_request" && input.Conflicted {
		return Result{
			Status: "skipped",
			Reason: "merge_conflict",
			Detail: "GitHub cannot start a pull_request workflow while this PR has a merge conflict. Resolve the conflict to enable the trigger.",
		}, nil
	}

	if input.Activity == "" {
		input.Activity = "synchronize"
		if input.Event == "merge_group" {
			input.Activity = "checks_requested"
		}
	}
	if !slices.Contains(trigger.activities, input.Activity) {
		detail := fmt.Sprintf("Activity %q is outside the default %s activities (%s).", input.Activity, event, strings.Join(trigger.activities, ", "))
		line := trigger.line
		if trigger.typesLine != 0 {
			detail = fmt.Sprintf("Activity %q is outside %s.types (%s).", input.Activity, event, displayValues(trigger.activities))
			line = trigger.typesLine
		}
		return Result{
			Status: "skipped",
			Reason: "activity_filtered",
			Detail: detail,
			Line:   line,
		}, nil
	}

	result := Result{
		Status: "matches",
		Reason: "trigger_matches",
		Detail: fmt.Sprintf("Activity %q passes the configured %s filters.", input.Activity, event),
		Line:   trigger.line,
	}
	branchUnknown := trigger.branches != nil && input.BaseBranch == ""
	if trigger.branches != nil && !branchUnknown {
		matches, pattern := trigger.branches.accepts(input.BaseBranch)
		if !matches {
			return trigger.branches.rejectBranch(input.BaseBranch, pattern), nil
		}
		result.Detail = fmt.Sprintf("Activity %q and base branch %q pass the configured %s filters.", input.Activity, input.BaseBranch, event)
		result.Line = trigger.branches.line
		if pattern != nil {
			result.Line = pattern.line
		}
	}

	if trigger.paths != nil {
		result = trigger.paths.evaluatePaths(input)
		if result.Status != "matches" {
			return result, nil
		}
	}
	if branchUnknown {
		return Result{
			Status: "unknown",
			Reason: "base_branch_unknown",
			Detail: fmt.Sprintf("The PR's base branch is unavailable for %s.", trigger.branches.name),
			Line:   trigger.branches.line,
		}, nil
	}
	return result, nil
}

type eventTrigger struct {
	configured bool
	line       int
	typesLine  int
	activities []string
	branches   *filter
	paths      *filter
}

func workflowFields(data []byte) (map[string]field, error) {
	var document, trailing yaml.Node
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&document); err != nil {
		return nil, fmt.Errorf("read workflow YAML: %w", err)
	}
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, fmt.Errorf("read workflow YAML: %w", err)
		}
		return nil, fmt.Errorf("expected a single workflow YAML document")
	}
	if len(document.Content) == 0 {
		return nil, fmt.Errorf("workflow YAML is empty")
	}
	return readMapping(document.Content[0])
}

func parseTrigger(data []byte, event string) (eventTrigger, error) {
	fields, err := workflowFields(data)
	if err != nil {
		return eventTrigger{}, err
	}
	on, ok := fields["on"]
	if !ok {
		return eventTrigger{}, nil
	}
	entry, err := selectEvent(on, event)
	if err != nil {
		return eventTrigger{}, err
	}
	if entry.value == nil {
		return eventTrigger{line: on.line}, nil
	}

	trigger := eventTrigger{
		configured: true,
		line:       entry.line,
		activities: []string{"opened", "synchronize", "reopened"},
	}
	if event == "merge_group" {
		trigger.activities = []string{"checks_requested"}
	}
	if on.value.Kind != yaml.MappingNode || entry.value.ShortTag() == "!!null" {
		return trigger, nil
	}
	if entry.value.Kind != yaml.MappingNode {
		return eventTrigger{}, fmt.Errorf("workflow line %d: %s settings must be a mapping", entry.line, event)
	}
	settings, err := readMapping(entry.value)
	if err != nil {
		return eventTrigger{}, err
	}
	for i := 0; i < len(entry.value.Content); i += 2 {
		key := entry.value.Content[i]
		switch name := resolveAlias(key).Value; name {
		case "types", "branches", "branches-ignore":
		case "paths", "paths-ignore":
			if event == "merge_group" {
				return eventTrigger{}, fmt.Errorf("workflow line %d: unsupported %s filter %q", key.Line, event, name)
			}
		default:
			return eventTrigger{}, fmt.Errorf("workflow line %d: unsupported %s filter %q", key.Line, event, name)
		}
	}
	if types, ok := settings["types"]; ok {
		values, err := readStrings(types)
		if err != nil {
			return eventTrigger{}, err
		}
		trigger.activities = make([]string, 0, len(values))
		for _, value := range values {
			trigger.activities = append(trigger.activities, value.value.Value)
		}
		trigger.typesLine = types.line
	}

	trigger.branches, err = parseFilter(settings, event, "branches")
	if err != nil {
		return eventTrigger{}, err
	}
	trigger.paths, err = parseFilter(settings, event, "paths")
	if err != nil {
		return eventTrigger{}, err
	}
	return trigger, nil
}

type field struct {
	value *yaml.Node
	line  int
}

func selectEvent(on field, event string) (field, error) {
	switch on.value.Kind {
	case yaml.ScalarNode:
		switch on.value.ShortTag() {
		case "!!null":
			return field{}, nil
		case "!!str":
			if on.value.Value == event {
				return on, nil
			}
			return field{}, nil
		}
	case yaml.SequenceNode:
		entries, err := readStrings(on)
		if err != nil {
			return field{}, err
		}
		for _, item := range entries {
			if item.value.Value == event {
				return item, nil
			}
		}
		return field{}, nil
	case yaml.MappingNode:
		events, err := readMapping(on.value)
		if err != nil {
			return field{}, err
		}
		return events[event], nil
	}
	return field{}, fmt.Errorf("workflow line %d: on must be an event, a list, or a mapping", on.line)
}

func readMapping(node *yaml.Node) (map[string]field, error) {
	node = resolveAlias(node)
	if node.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("workflow line %d: expected a YAML mapping", node.Line)
	}
	values := make(map[string]field, len(node.Content)/2)
	for i := 0; i < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		resolvedKey := resolveAlias(key)
		if resolvedKey.Kind != yaml.ScalarNode || resolvedKey.ShortTag() != "!!str" {
			return nil, fmt.Errorf("workflow line %d: expected a string key", key.Line)
		}
		if _, ok := values[resolvedKey.Value]; ok {
			return nil, fmt.Errorf("workflow line %d: repeated key %q", key.Line, resolvedKey.Value)
		}
		values[resolvedKey.Value] = field{value: resolveAlias(value), line: key.Line}
	}
	return values, nil
}

func readStrings(entry field) ([]field, error) {
	if entry.value.Kind != yaml.SequenceNode || len(entry.value.Content) == 0 {
		return nil, fmt.Errorf("workflow line %d: expected a nonempty list of strings", entry.line)
	}
	list := make([]field, 0, len(entry.value.Content))
	for _, item := range entry.value.Content {
		value := resolveAlias(item)
		if value.Kind != yaml.ScalarNode || value.ShortTag() != "!!str" || value.Value == "" {
			return nil, fmt.Errorf("workflow line %d: expected a nonempty string", item.Line)
		}
		list = append(list, field{value: value, line: item.Line})
	}
	return list, nil
}

func resolveAlias(node *yaml.Node) *yaml.Node {
	if node.Kind == yaml.AliasNode && node.Alias != nil {
		return node.Alias
	}
	return node
}

func displayValues(values []string) string {
	const sampleSize = 4
	shown := make([]string, 0, min(len(values), sampleSize))
	for _, value := range values[:min(len(values), sampleSize)] {
		shown = append(shown, fmt.Sprintf("%q", value))
	}
	if len(values) > sampleSize {
		shown = append(shown, fmt.Sprintf("%d more", len(values)-sampleSize))
	}
	return strings.Join(shown, ", ")
}
