package workflow

import "testing"

func TestDocumentedGlobSyntax(t *testing.T) {
	for _, test := range []struct {
		pattern string
		matches []string
		misses  []string
	}{
		{"*.js", []string{"index.js"}, []string{"src/index.js", "index.js.map"}},
		{"**.js", []string{"index.js", "src/index.js"}, []string{"index.ts", "index.js.map"}},
		{"*.jsx?", []string{"page.js", "page.jsx"}, []string{"page.ts", "page.jsxx"}},
		{"docs/**/*.md", []string{"docs/README.md", "docs/a/README.md"}, []string{"docs/a/README.txt", "other/docs/README.md"}},
		{"**/README.md", []string{"README.md", "docs/a/README.md"}, []string{"Readme.md", "a-README.md"}},
		{"feature/*", []string{"feature/main"}, []string{"feature/main/next", "other/feature/main"}},
		{"feature/**", []string{"feature/main", "feature/main/next"}, []string{"other/feature/main"}},
		{"v[12].[0-9]+.[0-9]+", []string{"v1.0.12", "v2.11.0"}, []string{"v3.1.0", "v1..0", "v2.1.0-alpha"}},
		{"releases/feature\\+stable", []string{"releases/feature+stable"}, []string{"releases/featurestable"}},
		{"\\!notes", []string{"!notes"}, []string{"notes"}},
		{"notes/\\[draft\\].md", []string{"notes/[draft].md"}, []string{"notes/d.md"}},
		{"café?", []string{"caf", "café"}, []string{"cafe", "caféé"}},
	} {
		t.Run(test.pattern, func(t *testing.T) {
			match, err := compileGlob(test.pattern)
			if err != nil {
				t.Fatal(err)
			}
			for _, value := range test.matches {
				if !match.MatchString(value) {
					t.Errorf("%q should match %q", test.pattern, value)
				}
			}
			for _, value := range test.misses {
				if match.MatchString(value) {
					t.Errorf("%q should not match %q", test.pattern, value)
				}
			}
		})
	}
}
