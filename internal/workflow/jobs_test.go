package workflow

import "testing"

func TestMatchesStaticAndExpandedJobLabels(t *testing.T) {
	jobs, err := ReadJobNames([]byte(`
name: CI
jobs:
  lint:
    runs-on: ubuntu-latest
  style:
    name: Style
  build:
    strategy:
      matrix: {os: [ubuntu-latest, windows-latest]}
  test:
    name: Тест (${{ matrix.os }})
    strategy:
      matrix: {os: [ubuntu-latest]}
  reusable:
    uses: ./.github/workflows/other.yml
  dynamic:
    name: ${{ inputs.name }}
`))
	if err != nil {
		t.Fatal(err)
	}
	for _, label := range []string{"lint", "Style", "CI / lint", "build (ubuntu-latest)", "Тест (ubuntu-latest)", "reusable / check"} {
		if !jobs.Matches(label) {
			t.Errorf("expected to match %q", label)
		}
	}
	for _, label := range []string{"style", "ci / lint", "lint (ubuntu-latest)", "unrelated", "dynamic"} {
		if jobs.Matches(label) {
			t.Errorf("did not expect to match %q", label)
		}
	}
}
