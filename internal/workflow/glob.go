package workflow

import (
	"fmt"
	"regexp"
	"strings"
)

// compileGlob implements GitHub Actions' documented filter patterns. In
// particular ? and + quantify the preceding token, unlike filepath.Match.
func compileGlob(glob string) (*regexp.Regexp, error) {
	if glob == "" {
		return nil, fmt.Errorf("the pattern is empty")
	}
	runes := []rune(glob)
	var expression strings.Builder
	expression.WriteString("(?s)^")
	canRepeat := false

	for i := 0; i < len(runes); i++ {
		token := runes[i]
		switch token {
		case '*':
			canRepeat = false
			if i+1 >= len(runes) || runes[i+1] != '*' {
				expression.WriteString("[^/]*")
				continue
			}
			startsSegment := i == 0 || runes[i-1] == '/'
			if startsSegment && i+2 < len(runes) && runes[i+2] == '/' {
				expression.WriteString("(?:.*/)?")
				i += 2
			} else {
				expression.WriteString(".*")
				i++
			}
		case '?', '+':
			if !canRepeat {
				return nil, fmt.Errorf("%q must follow a literal or a character class", token)
			}
			expression.WriteRune(token)
			canRepeat = false
		case '[':
			group, end, err := readRange(runes, i)
			if err != nil {
				return nil, err
			}
			expression.WriteString(group)
			i = end
			canRepeat = true
		case '\\':
			if i+1 >= len(runes) || !strings.ContainsRune(`*?+[]!\`, runes[i+1]) {
				return nil, fmt.Errorf("backslash must escape a filter metacharacter")
			}
			i++
			expression.WriteString(regexp.QuoteMeta(string(runes[i])))
			canRepeat = true
		case '\r', '\n':
			return nil, fmt.Errorf("line breaks in filter patterns are unsupported")
		default:
			expression.WriteString(regexp.QuoteMeta(string(token)))
			canRepeat = true
		}
	}
	expression.WriteByte('$')
	return regexp.Compile(expression.String())
}

func readRange(runes []rune, start int) (string, int, error) {
	end := start + 1
	for end < len(runes) && runes[end] != ']' {
		end++
	}
	if end == len(runes) || end == start+1 {
		return "", 0, fmt.Errorf("character class must be nonempty and end with ']'")
	}
	for i := start + 1; i < end; i++ {
		from := runes[i]
		if characterGroup(from) == 0 {
			return "", 0, fmt.Errorf("character classes only support letters, digits, and their ranges")
		}
		if i+1 < end && runes[i+1] == '-' {
			if i+2 >= end || characterGroup(runes[i+2]) != characterGroup(from) || from > runes[i+2] {
				return "", 0, fmt.Errorf("invalid alphanumeric range in character class")
			}
			i += 2
		}
	}
	return string(runes[start : end+1]), end, nil
}

func characterGroup(char rune) rune {
	switch {
	case char >= '0' && char <= '9':
		return '0'
	case char >= 'a' && char <= 'z':
		return 'a'
	case char >= 'A' && char <= 'Z':
		return 'A'
	default:
		return 0
	}
}
