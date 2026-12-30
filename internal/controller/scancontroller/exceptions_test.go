// Copyright 2026 Alexandre Mahdhaoui
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package scancontroller_test

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/fsadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/vulnadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/resolvecontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/scancontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/mocks/resolvecontrollermock"
	"github.com/alexandremahdhaoui/forge-factory/internal/mocks/vulnadaptermock"
	"github.com/alexandremahdhaoui/forge-factory/pkg/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const (
	registered = "register:\n  url: u\n"
	library    = registered + `dependencies:
  go:
    golang.org/x/net:
      track: "0"
      wraps: ">=%s"
      acknowledge:
        - id: GO-1
          reason: no version repairs it
          expires: "2027-03-31"
    golang.org/x/other:
      track: "0"
`
	tracked = registered + `toolchain:
  binaries:
    - name: lfs
      module: ` + lfs + `
      track: "go:` + lfs + `"
      acknowledge:
        - id: GO-1
          reason: the program starts no server
`
)

func scanWith(
	t *testing.T, scanner vulnadapter.Scanner, resolver resolvecontroller.Resolver, rest, root string,
) (scancontroller.Report, error) {
	t.Helper()

	return scancontroller.New(fsadapter.New(), scanner, resolver, func() time.Time { return today }, host).
		Scan(t.Context(), parse(t, rest), root)
}

func resolves(t *testing.T, name, version string) *resolvecontrollermock.MockResolver {
	t.Helper()

	resolver := resolvecontrollermock.NewMockResolver(t)
	resolver.EXPECT().Resolve(mock.Anything, mock.Anything, mock.Anything, "go",
		mock.MatchedBy(func(deps map[string]config.DependencySpec) bool {
			d, ok := deps[name]

			return ok && len(deps) == 1 && len(d.Acknowledge) == 1 && d.Wraps == ""
		})).Return(map[string]string{name: version}, nil, nil).Once()

	return resolver
}

func withoutTheException(resolver *resolvecontrollermock.MockResolver, err error) {
	resolver.EXPECT().Resolve(mock.Anything, mock.Anything, mock.Anything, "go",
		mock.MatchedBy(func(deps map[string]config.DependencySpec) bool {
			for _, d := range deps {
				return len(d.Acknowledge) == 0
			}

			return false
		})).Return(nil, nil, err).Once()
}

func TestAnExceptionOfALibraryCoversEachProgramWithThisVersion(t *testing.T) {
	t.Parallel()

	root := workspace(t, record("one", "amd64", "one"), record("two", "amd64", "two"))

	scanner := vulnadaptermock.NewMockScanner(t)
	scanner.EXPECT().Identify(filepath.Join(root, "tools", "one")).Return(vulnadapter.Program{Package: "own/one"}, true, nil).Once()
	scanner.EXPECT().Identify(filepath.Join(root, "tools", "two")).Return(vulnadapter.Program{Package: "own/two"}, true, nil).Once()
	scanner.EXPECT().Findings(mock.Anything, mock.Anything).Return([]vulnadapter.Finding{trailer}, nil).Twice()

	report, err := scanWith(t, scanner, resolves(t, "golang.org/x/net", "v0.57.0"), library, root)
	require.NoError(t, err)
	assert.True(t, report.Passes())
	assert.Empty(t, report.Outdated)
	require.Len(t, report.Accepted, 2)
	assert.Equal(t, "one", report.Accepted[0].Program)
	assert.Equal(t, "two", report.Accepted[1].Program)
	assert.Equal(t, "2027-03-31", report.Accepted[1].Exception.Expires)
}

func TestAnExceptionOfALibraryDoesNotCoverAnotherVersionOrLibrary(t *testing.T) {
	t.Parallel()

	other := trailer
	other.Module = "stdlib"

	for name, c := range map[string]struct {
		resolved string
		finding  vulnadapter.Finding
		why      string
	}{
		"another version": {"v0.58.0", trailer, "counts for golang.org/x/net v0.58.0 only"},
		"another library": {"v0.57.0", other, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			root := workspace(t, record("lfs", "amd64", "build/bin/lfs"))
			resolver := resolves(t, "golang.org/x/net", c.resolved)

			if c.why == "" {
				withoutTheException(resolver, nil)
			}

			report, err := scanWith(t, scannerOfLFS(t, root, "v3.8.1", c.finding), resolver, library, root)
			require.NoError(t, err)
			assert.False(t, report.Passes())
			require.Len(t, report.Refused, 1)
			assert.Contains(t, report.Refused[0].Why, c.why)
		})
	}
}

func TestAnExceptionOfATrackedProgramUsesTheVersionOfTheRegister(t *testing.T) {
	t.Parallel()

	for resolved, passes := range map[string]bool{"v3.8.1": true, "v3.8.0": false} {
		t.Run(resolved, func(t *testing.T) {
			t.Parallel()

			root := workspace(t, record("lfs", "amd64", "build/bin/lfs"))

			report, err := scanWith(t, scannerOfLFS(t, root, "v3.8.1", trailer), resolves(t, lfs, resolved), tracked, root)
			require.NoError(t, err)
			assert.Equal(t, passes, report.Passes())
		})
	}
}

func TestAnUnneededExceptionStaysWithoutAWarningWhileSyncNeedsIt(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		err  error
		want []string
	}{
		"sync needs it":   {fmt.Errorf("resolving: %w", resolvecontroller.ErrAdvisory), nil},
		"nobody needs it": {nil, []string{"the exception GO-1 for golang.org/x/net"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			root := workspace(t, record("lfs", "amd64", "build/bin/lfs"))
			resolver := resolves(t, "golang.org/x/net", "v0.57.0")
			withoutTheException(resolver, c.err)

			report, err := scanWith(t, scannerOfLFS(t, root, "v3.8.1"), resolver, library, root)
			require.NoError(t, err)
			assert.True(t, report.Passes())
			assert.Equal(t, c.want, report.Outdated)
		})
	}
}

func TestAFailedResolutionStopsTheScan(t *testing.T) {
	t.Parallel()

	root := workspace(t, record("lfs", "amd64", "build/bin/lfs"))

	broken := resolvecontrollermock.NewMockResolver(t)
	broken.EXPECT().Resolve(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(nil, nil, assert.AnError).Once()

	for _, rest := range []string{library, tracked} {
		broken.EXPECT().Resolve(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
			Return(nil, nil, assert.AnError).Maybe()

		_, err := scanWith(t, vulnadaptermock.NewMockScanner(t), broken, rest, root)
		require.ErrorIs(t, err, assert.AnError)
	}

	late := resolves(t, "golang.org/x/net", "v0.57.0")
	withoutTheException(late, assert.AnError)

	_, err := scanWith(t, scannerOfLFS(t, root, "v3.8.1"), late, library, root)
	require.ErrorIs(t, err, assert.AnError)
}

func TestAnExceptionOfAProgramDoesNotCoverASecondProgramOfTheSameModule(t *testing.T) {
	t.Parallel()

	root := workspace(t, record("second", "amd64", "second"))

	scanner := vulnadaptermock.NewMockScanner(t)
	scanner.EXPECT().Identify(mock.Anything).
		Return(vulnadapter.Program{Package: lfs + "/cmd/second", Version: "v3.8.1"}, true, nil).Once()
	scanner.EXPECT().Findings(mock.Anything, mock.Anything).Return([]vulnadapter.Finding{trailer}, nil).Once()

	report, err := scan(t, scanner, exception("v3.8.1", "GO-1", ""), root)
	require.NoError(t, err)
	assert.False(t, report.Passes())
}

func ignored(name, version, expires string) string {
	return `toolchain:
  securityScan:
    ignore:
      - name: ` + name + `
        version: ` + version + `
        reason: the program is written in C
        expires: "` + expires + `"
`
}

func foreign(t *testing.T, root string) *vulnadaptermock.MockScanner {
	t.Helper()

	scanner := vulnadaptermock.NewMockScanner(t)
	scanner.EXPECT().Identify(mock.Anything).Return(vulnadapter.Program{}, false, nil).Twice()
	scanner.EXPECT().Version(mock.Anything, filepath.Join(root, "tools", "build/bin/bwrap")).
		Return("bubblewrap 0.13.1", nil).Once()

	return scanner
}

func TestAProgramThatNobodyCanCheckPassesOnlyWithItsOwnException(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		rest string
		why  string
	}{
		"a valid entry":        {ignored("bwrap", "bubblewrap 0.13.1", "2027-01-10"), ""},
		"no entry":             {"", "toolchain.securityScan.ignore does not name it"},
		"an entry for another": {ignored("other", "bubblewrap 0.13.1", "2027-01-10"), "toolchain.securityScan.ignore does not name it"},
		"another version":      {ignored("bwrap", "bubblewrap 0.13.0", "2027-01-10"), `counts for "bubblewrap 0.13.0" only`},
		"after the last day":   {ignored("bwrap", "bubblewrap 0.13.1", "2027-01-09"), "accepted until 2027-01-09"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			root := workspace(t,
				record("bwrap", "arm64", "build/bin/bwrap_linux_arm64"),
				record("bwrap", "amd64", "build/bin/bwrap"))

			report, err := scan(t, foreign(t, root), c.rest, root)
			require.NoError(t, err)

			if c.why == "" {
				assert.True(t, report.Passes())
				require.Len(t, report.Unchecked, 1)
				assert.Equal(t, "the program is written in C", report.Unchecked[0].Exception.Reason)
				assert.Equal(t, []string{"linux/amd64", "linux/arm64"}, report.Unchecked[0].Platforms)

				return
			}

			assert.False(t, report.Passes())
			assert.Empty(t, report.Unchecked)
			require.Len(t, report.RefusedUnchecked, 1)
			assert.Contains(t, report.RefusedUnchecked[0].Why, c.why)
		})
	}
}

func TestAnUncheckedProgramWithoutAVersionStops(t *testing.T) {
	t.Parallel()

	root := workspace(t, record("odd", "amd64", "build/bin/odd"), record("other", "arm64", "build/bin/other"))

	scanner := vulnadaptermock.NewMockScanner(t)
	scanner.EXPECT().Identify(mock.Anything).Return(vulnadapter.Program{}, false, nil).Twice()
	scanner.EXPECT().Version(mock.Anything, mock.Anything).Return("", assert.AnError).Once()

	report, err := scan(t, scanner, ignored("other", "other 1", "2027-03-31"), root)
	require.NoError(t, err)
	assert.False(t, report.Passes())
	require.Len(t, report.RefusedUnchecked, 2)
	assert.Contains(t, report.RefusedUnchecked[0].Version, assert.AnError.Error())
	assert.Contains(t, report.RefusedUnchecked[1].Version, "no program for linux/amd64")
}

func TestNoExceptionIsOutdatedWhileNobodyCanCheckAProgram(t *testing.T) {
	t.Parallel()

	root := workspace(t, record("lfs", "amd64", "build/bin/lfs"))

	scanner := vulnadaptermock.NewMockScanner(t)
	scanner.EXPECT().Identify(mock.Anything).Return(vulnadapter.Program{}, false, nil).Once()
	scanner.EXPECT().Version(mock.Anything, mock.Anything).Return("lfs 3", nil).Once()

	report, err := scan(t, scanner, exception("v3.8.1", "GO-1", ""), root)
	require.NoError(t, err)
	assert.False(t, report.Passes())
	assert.Empty(t, report.Outdated)
}

func TestAnIgnoredEntryWithoutAProgramIsOutdated(t *testing.T) {
	t.Parallel()

	root := workspace(t, record("lfs", "amd64", "build/bin/lfs"))

	report, err := scan(t, scannerOfLFS(t, root, "v3.8.1"), ignored("bwrap", "bubblewrap 0.13.1", "2027-03-31"), root)
	require.NoError(t, err)
	assert.True(t, report.Passes())
	assert.Equal(t, []string{"the entry bwrap in toolchain.securityScan.ignore"}, report.Outdated)
}

func TestScanReadsAFileWithAColonInItsPathLikeTheRelease(t *testing.T) {
	t.Parallel()

	root := workspace(t, record("lfs", "amd64", "file:///w/a:b/lfs"))

	scanner := vulnadaptermock.NewMockScanner(t)
	scanner.EXPECT().Identify("/w/a:b/lfs").Return(vulnadapter.Program{Package: lfs}, true, nil).Once()
	scanner.EXPECT().Findings(mock.Anything, "/w/a:b/lfs").Return([]vulnadapter.Finding{trailer}, nil).Once()

	report, err := scan(t, scanner, "", root)
	require.NoError(t, err)
	assert.False(t, report.Passes())
}
