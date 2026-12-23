package features

import (
	"io"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/cucumber/godog"
)

// The file and line numbers of ci/shardmerge's TestSecondOpinionSelectors: the
// run of its selection holds those scenarios and rows, and no other.
func TestSelectRowsRunsTheSelectedScenarios(t *testing.T) {
	dir := fstest.MapFS{"rows.feature": {Data: []byte(`Feature: Rows

  Scenario Outline: add <n>
    Given <n>

    Examples:
      | n |
      | 1 |
      | 2 |

  Scenario Outline: same name
    Given <n>

    Examples:
      | n |
      | 3 |
      | 4 |

    @postgres
    Examples:
      | n |
      | 5 |

  @dedicated-database
  Scenario: same name
    Given 6

  Scenario: plain
    Given 7
`)}}
	for name, c := range map[string]struct {
		paths, ran []string
	}{
		"rows and a scenario": {[]string{"rows.feature:9", "rows.feature:22", "rows.feature:25"}, []string{"2", "5", "6"}},
		"two rows of one":     {[]string{"rows.feature:16", "rows.feature:17"}, []string{"3", "4"}},
		"a whole outline":     {[]string{"rows.feature:3", "rows.feature:8"}, []string{"1", "2"}},
		"a scenario":          {[]string{"rows.feature:28"}, []string{"7"}},
	} {
		paths, files, err := selectRows(dir, c.paths)
		if err != nil {
			t.Fatal(err)
		}
		if files == nil {
			files = dir
		}
		var ran []string
		status := godog.TestSuite{
			ScenarioInitializer: func(sc *godog.ScenarioContext) {
				sc.Step(`^(\d+)$`, func(n string) error {
					ran = append(ran, n)
					return nil
				})
			},
			Options: &godog.Options{Format: "progress", Output: io.Discard, Paths: paths, FS: files, Strict: true},
		}.Run()
		slices.Sort(ran)
		if status != 0 || !slices.Equal(ran, c.ran) {
			t.Errorf("%s: %q ran %q (status %d), want %q", name, c.paths, ran, status, c.ran)
		}
	}
}
