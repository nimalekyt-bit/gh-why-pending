package workflow

import (
	"fmt"
	"regexp"
	"strings"
)

type pattern struct {
	value   string
	line    int
	exclude bool
	matcher *regexp.Regexp
}

type filter struct {
	name     string
	line     int
	ignore   bool
	patterns []pattern
}

func parseFilter(settings map[string]field, event, key string) (*filter, error) {
	include, hasInclude := settings[key]
	ignore, hasIgnore := settings[key+"-ignore"]
	if hasInclude && hasIgnore {
		return nil, fmt.Errorf("workflow line %d: %s cannot use both %s and %s-ignore", ignore.line, event, key, key)
	}
	selected := include
	if hasIgnore {
		selected = ignore
		key += "-ignore"
	}
	if selected.value == nil {
		return nil, nil
	}

	values, err := readStrings(selected)
	if err != nil {
		return nil, err
	}
	f := &filter{name: "on." + event + "." + key, line: selected.line, ignore: hasIgnore}
	hasPositive := false
	for _, item := range values {
		value := item.value.Value
		glob, exclude := strings.CutPrefix(value, "!")
		if exclude && hasIgnore {
			return nil, fmt.Errorf("workflow line %d: negated pattern %q is unsupported in %s", item.line, value, key)
		}
		matcher, err := compileGlob(glob)
		if err != nil {
			return nil, fmt.Errorf("workflow line %d: invalid %s pattern %q: %w", item.line, key, value, err)
		}
		hasPositive = hasPositive || !exclude
		f.patterns = append(f.patterns, pattern{value: value, line: item.line, exclude: exclude, matcher: matcher})
	}
	if !hasPositive {
		return nil, fmt.Errorf("workflow line %d: %s needs at least one include pattern", selected.line, key)
	}
	return f, nil
}

func (f *filter) accepts(value string) (bool, *pattern) {
	var lastMatch *pattern
	for i := range f.patterns {
		if f.patterns[i].matcher.MatchString(value) {
			lastMatch = &f.patterns[i]
			if f.ignore {
				break
			}
		}
	}
	if f.ignore {
		return lastMatch == nil, lastMatch
	}
	return lastMatch != nil && !lastMatch.exclude, lastMatch
}

func (f *filter) rejectBranch(base string, excluded *pattern) Result {
	result := Result{Status: "skipped", Reason: "branch_filtered", Line: f.line}
	if excluded != nil {
		result.Line = excluded.line
		result.Detail = fmt.Sprintf("Base branch %q is excluded by %q in %s.", base, excluded.value, f.name)
	} else {
		result.Detail = fmt.Sprintf("Base branch %q does not match %s (%s).", base, f.name, f.displayPatterns())
	}
	return result
}

func (f *filter) evaluatePaths(input Input) Result {
	if input.ChangedFiles > maxChangedFiles || len(input.Files) > maxChangedFiles {
		return Result{
			Status: "unknown",
			Reason: "path_file_limit",
			Detail: fmt.Sprintf("GitHub evaluates at most %d paths. The exact paths evaluated for this PR are unavailable for %s.", maxChangedFiles, f.name),
			Line:   f.line,
		}
	}
	if !input.FilesComplete || (input.ChangedFiles > 0 && input.ChangedFiles != len(input.Files)) {
		return f.incompletePaths()
	}
	if len(input.Files) == 0 {
		return Result{
			Status: "skipped",
			Reason: "path_filtered",
			Detail: fmt.Sprintf("The PR has no changed files to satisfy %s.", f.name),
			Line:   f.line,
		}
	}

	samplePath := input.Files[0].Path
	var samplePattern *pattern
	var ambiguousRename *File
	for i := range input.Files {
		file := &input.Files[i]
		if file.Path == "" {
			return f.incompletePaths()
		}
		accept, rule := f.accepts(file.Path)
		if file.PreviousPath != "" && file.PreviousPath != file.Path {
			previousAccepted, _ := f.accepts(file.PreviousPath)
			if previousAccepted != accept {
				if ambiguousRename == nil {
					ambiguousRename = file
				}
				continue
			}
		}
		if accept {
			result := Result{Status: "matches", Reason: "trigger_matches", Line: f.line}
			if rule != nil {
				result.Line = rule.line
				result.Detail = fmt.Sprintf("Changed file %q matches %q in %s.", file.Path, rule.value, f.name)
			} else {
				result.Detail = fmt.Sprintf("Changed file %q is outside all exclusions in %s.", file.Path, f.name)
			}
			return result
		}
		if samplePattern == nil && rule != nil {
			samplePath, samplePattern = file.Path, rule
		}
	}
	if ambiguousRename != nil {
		return Result{
			Status: "unknown",
			Reason: "renamed_path_ambiguous",
			Detail: fmt.Sprintf("Rename from %q to %q changes the %s result depending on which name GitHub evaluates.", ambiguousRename.PreviousPath, ambiguousRename.Path, f.name),
			Line:   f.line,
		}
	}

	result := Result{Status: "skipped", Reason: "path_filtered", Line: f.line}
	if samplePattern != nil {
		result.Line = samplePattern.line
		result.Detail = fmt.Sprintf("All changed files were excluded by %s. For example, %q is excluded by %q.", f.name, samplePath, samplePattern.value)
	} else {
		result.Detail = fmt.Sprintf("None of the changed files match %s (%s). The PR changes %q.", f.name, f.displayPatterns(), samplePath)
	}
	return result
}

func (f *filter) incompletePaths() Result {
	return Result{
		Status: "unknown",
		Reason: "path_data_incomplete",
		Detail: fmt.Sprintf("The changed file list is incomplete, so %s cannot be evaluated.", f.name),
		Line:   f.line,
	}
}

func (f *filter) displayPatterns() string {
	values := make([]string, 0, len(f.patterns))
	for _, rule := range f.patterns {
		values = append(values, rule.value)
	}
	return displayValues(values)
}
