package workflow

import (
	"regexp"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v3"
)

type JobNames struct {
	workflow string
	jobs     []*regexp.Regexp
}

var matrixExpression = regexp.MustCompile(`\$\{\{\s*matrix\.[A-Za-z_][A-Za-z_0-9.-]*\s*\}\}`)

// ReadJobNames uses the job ID when there is no display name. Names that
// depend on expressions are considered only for simple matrix templates.
func ReadJobNames(data []byte) (JobNames, error) {
	fields, err := workflowFields(data)
	if err != nil {
		return JobNames{}, err
	}
	names := JobNames{workflow: stringField(fields["name"])}
	if fields["jobs"].value == nil {
		return names, nil
	}
	jobs, err := readMapping(fields["jobs"].value)
	if err != nil {
		return JobNames{}, err
	}
	for id, job := range jobs {
		settings, err := readMapping(job.value)
		if err != nil {
			return JobNames{}, err
		}
		name := id
		if entry, ok := settings["name"]; ok {
			name = stringField(entry)
		}
		if name == "" {
			continue
		}
		hasMatrix := false
		if strategy := settings["strategy"].value; strategy != nil && strategy.Kind == yaml.MappingNode {
			strategyFields, err := readMapping(strategy)
			if err != nil {
				return JobNames{}, err
			}
			hasMatrix = strategyFields["matrix"].value != nil
		}
		pattern := jobPattern(name, hasMatrix)
		if pattern == "" {
			continue
		}
		if settings["uses"].value != nil {
			pattern += ` / .+`
		}
		matcher, err := regexp.Compile("^" + pattern + "$")
		if err != nil {
			return JobNames{}, err
		}
		names.jobs = append(names.jobs, matcher)
	}
	return names, nil
}

func (names JobNames) Matches(check string) bool {
	jobLabel := check
	if names.workflow != "" {
		jobLabel = strings.TrimPrefix(check, names.workflow+" / ")
	}
	for _, job := range names.jobs {
		if job.MatchString(check) || job.MatchString(jobLabel) {
			return true
		}
	}
	return false
}

func stringField(entry field) string {
	if entry.value != nil && entry.value.Kind == yaml.ScalarNode && entry.value.ShortTag() == "!!str" {
		return entry.value.Value
	}
	return ""
}

func jobPattern(name string, hasMatrix bool) string {
	if !strings.Contains(name, "${{") {
		pattern := regexp.QuoteMeta(name)
		if hasMatrix {
			pattern += `( \(.+\))?`
		}
		return pattern
	}
	if !hasMatrix {
		return ""
	}
	parts := matrixExpression.Split(name, -1)
	literal := strings.Join(parts, "")
	if len(parts) < 2 || strings.Contains(literal, "${{") {
		return ""
	}
	// A name that consists entirely of expressions matches too many jobs.
	if strings.IndexFunc(literal, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) < 0 {
		return ""
	}
	for i, part := range parts {
		parts[i] = regexp.QuoteMeta(part)
	}
	return strings.Join(parts, ".+")
}
