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
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/fsadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/vulnadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/scancontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/mocks/vulnadaptermock"
	"github.com/alexandremahdhaoui/forge-factory/pkg/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const (
	host   = "linux/amd64"
	lfs    = "example.com/lfs/v3"
	header = `version: "1"
name: golden
repos:
  - name: tools
    url: u
  - name: spec
    url: u
engines:
  - alias: go
    engine: forge://example.com/lang-go
`
)

var (
	today   = time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	trailer = vulnadapter.Finding{
		ID: "GO-1", Summary: "memory exhaustion", Module: "golang.org/x/net", Version: "v0.57.0", FixedIn: "v0.60.0",
	}
	hpack = vulnadapter.Finding{
		ID: "GO-2", Summary: "server crash", Module: "golang.org/x/net", Version: "v0.57.0", FixedIn: "v0.60.0",
	}
)

func exception(version, id, expires string) string {
	out := `toolchain:
  binaries:
    - name: lfs
      module: ` + lfs + `
      version: ` + version + `
      acknowledge:
        - id: ` + id + `
          reason: the program starts no server
`
	if expires != "" {
		out += "          expires: \"" + expires + "\"\n"
	}

	return out
}

func parse(t *testing.T, rest string) config.Factory {
	t.Helper()

	f, err := config.Parse([]byte(header + rest))
	require.NoError(t, err)

	return f
}

func record(name, arch, location string) string {
	return "- name: " + name + "\n  type: binary\n  os: linux\n  arch: " + arch + "\n  location: " + location + "\n"
}

func workspace(t *testing.T, records ...string) string {
	t.Helper()

	root := t.TempDir()
	dir := filepath.Join(root, "tools", ".forge")
	require.NoError(t, os.MkdirAll(dir, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "artifact-store.yaml"),
		[]byte("artifacts:\n"+strings.Join(records, "")), 0o600))

	return root
}

func scan(t *testing.T, scanner vulnadapter.Scanner, rest, root string) (scancontroller.Report, error) {
	t.Helper()

	return scancontroller.New(fsadapter.New(), scanner, func() time.Time { return today }, host).
		Scan(t.Context(), parse(t, rest), root)
}

func scannerOfLFS(t *testing.T, root, version string, findings ...vulnadapter.Finding) *vulnadaptermock.MockScanner {
	t.Helper()

	scanner := vulnadaptermock.NewMockScanner(t)
	path := filepath.Join(root, "tools", "build/bin/lfs")
	scanner.EXPECT().Identify(path).Return(vulnadapter.Program{Package: lfs, Version: version}, true, nil).Once()
	scanner.EXPECT().Findings(mock.Anything, path).Return(findings, nil).Once()

	return scanner
}

func TestScanStopsForAProblemWithoutAnException(t *testing.T) {
	t.Parallel()

	root := workspace(t, record("lfs", "amd64", "build/bin/lfs"))

	report, err := scan(t, scannerOfLFS(t, root, "v3.8.1", trailer), "", root)
	require.NoError(t, err)
	assert.Equal(t, 1, report.Programs)
	assert.Equal(t, []scancontroller.Problem{{
		Program: "lfs", ProgramVersion: "v3.8.1", Platforms: []string{"linux/amd64"}, Finding: trailer,
	}}, report.Refused)
}

func TestScanAcceptsAProblemWithAWrittenException(t *testing.T) {
	t.Parallel()

	for name, expires := range map[string]string{
		"no end date":       "",
		"a later date":      "2027-03-31",
		"the end date runs": "2027-01-10",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			root := workspace(t, record("lfs", "amd64", "build/bin/lfs"))

			report, err := scan(t, scannerOfLFS(t, root, "v3.8.1", trailer), exception("v3.8.1", "GO-1", expires), root)
			require.NoError(t, err)
			assert.Empty(t, report.Refused)
			assert.Empty(t, report.Outdated)
			require.Len(t, report.Accepted, 1)
			assert.Equal(t, "the program starts no server", report.Accepted[0].Exception.Reason)
		})
	}
}

func TestAnExceptionCoversOnlyItsOwnIDVersionAndTime(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		rest string
		why  string
	}{
		"another id":                     {exception("v3.8.1", "GO-9", ""), ""},
		"another version of the program": {exception("v3.8.0", "GO-1", ""), "counts for v3.8.0 only"},
		"after the end date":             {exception("v3.8.1", "GO-1", "2027-01-09"), "accepted until 2027-01-09"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			root := workspace(t, record("lfs", "amd64", "build/bin/lfs"))

			report, err := scan(t, scannerOfLFS(t, root, "v3.8.1", trailer), c.rest, root)
			require.NoError(t, err)
			require.Len(t, report.Refused, 1)
			assert.Contains(t, report.Refused[0].Why, c.why)
			assert.Empty(t, report.Accepted)
		})
	}
}

func TestAnExceptionForOneProblemDoesNotCoverTheSecond(t *testing.T) {
	t.Parallel()

	root := workspace(t, record("lfs", "amd64", "build/bin/lfs"))

	report, err := scan(t, scannerOfLFS(t, root, "v3.8.1", trailer, hpack), exception("v3.8.1", "GO-1", ""), root)
	require.NoError(t, err)
	require.Len(t, report.Accepted, 1)
	require.Len(t, report.Refused, 1)
	assert.Equal(t, "GO-2", report.Refused[0].Finding.ID)
}

func TestAnExceptionWithoutItsProblemIsOutdated(t *testing.T) {
	t.Parallel()

	root := workspace(t, record("lfs", "amd64", "build/bin/lfs"))

	report, err := scan(t, scannerOfLFS(t, root, "v3.8.1"), exception("v3.8.1", "GO-1", ""), root)
	require.NoError(t, err)
	assert.Equal(t, []scancontroller.Outdated{{Program: "lfs", ID: "GO-1"}}, report.Outdated)
}

func TestAnExceptionThatOnePlatformStillNeedsIsNotOutdated(t *testing.T) {
	t.Parallel()

	root := workspace(t,
		record("lfs", "amd64", "build/bin/lfs"),
		record("lfs", "arm64", "build/bin/lfs_linux_arm64"))

	scanner := vulnadaptermock.NewMockScanner(t)
	scanner.EXPECT().Identify(mock.Anything).Return(vulnadapter.Program{Package: lfs, Version: "v3.8.1"}, true, nil).Twice()
	scanner.EXPECT().Findings(mock.Anything, filepath.Join(root, "tools", "build/bin/lfs")).Return(nil, nil).Once()
	scanner.EXPECT().Findings(mock.Anything, filepath.Join(root, "tools", "build/bin/lfs_linux_arm64")).
		Return([]vulnadapter.Finding{trailer}, nil).Once()

	report, err := scan(t, scanner, exception("v3.8.1", "GO-1", ""), root)
	require.NoError(t, err)
	assert.Empty(t, report.Outdated)
	assert.Len(t, report.Accepted, 1)
}

func TestOneProblemOnTwoPlatformsIsOneEntry(t *testing.T) {
	t.Parallel()

	root := workspace(t,
		record("lfs", "arm64", "build/bin/lfs_linux_arm64"),
		record("lfs", "amd64", "build/bin/lfs"))

	scanner := vulnadaptermock.NewMockScanner(t)
	scanner.EXPECT().Identify(mock.Anything).Return(vulnadapter.Program{Package: lfs, Version: "v3.8.1"}, true, nil).Twice()
	scanner.EXPECT().Findings(mock.Anything, mock.Anything).Return([]vulnadapter.Finding{trailer}, nil).Twice()

	report, err := scan(t, scanner, "", root)
	require.NoError(t, err)
	assert.Equal(t, 2, report.Programs)
	require.Len(t, report.Refused, 1)
	assert.Equal(t, []string{"linux/amd64", "linux/arm64"}, report.Refused[0].Platforms)
}

func TestAForeignProgramIsNamedWithItsVersionAndDoesNotStop(t *testing.T) {
	t.Parallel()

	root := workspace(t,
		record("bwrap", "arm64", "build/bin/bwrap_linux_arm64"),
		record("bwrap", "amd64", "build/bin/bwrap"))

	scanner := vulnadaptermock.NewMockScanner(t)
	scanner.EXPECT().Identify(mock.Anything).Return(vulnadapter.Program{}, false, nil).Twice()
	scanner.EXPECT().Version(mock.Anything, filepath.Join(root, "tools", "build/bin/bwrap")).
		Return("bubblewrap 0.13.1", nil).Once()

	report, err := scan(t, scanner, "", root)
	require.NoError(t, err)
	assert.Empty(t, report.Refused)
	assert.Equal(t, []scancontroller.Unchecked{{
		Program: "bwrap", Version: "bubblewrap 0.13.1", Platforms: []string{"linux/amd64", "linux/arm64"},
	}}, report.Unchecked)
}

func TestAForeignProgramWithoutAVersionSaysWhy(t *testing.T) {
	t.Parallel()

	root := workspace(t,
		record("odd", "amd64", "build/bin/odd"),
		record("other", "arm64", "build/bin/other"))

	scanner := vulnadaptermock.NewMockScanner(t)
	scanner.EXPECT().Identify(mock.Anything).Return(vulnadapter.Program{}, false, nil).Twice()
	scanner.EXPECT().Version(mock.Anything, mock.Anything).Return("", assert.AnError).Once()

	report, err := scan(t, scanner, "", root)
	require.NoError(t, err)
	require.Len(t, report.Unchecked, 2)
	assert.Contains(t, report.Unchecked[0].Version, assert.AnError.Error())
	assert.Contains(t, report.Unchecked[1].Version, "no program for linux/amd64")
}

func TestScanTakesTheSameRecordsAsTheRelease(t *testing.T) {
	t.Parallel()

	root := workspace(t,
		"- name: image\n  type: container\n  os: linux\n  arch: amd64\n  location: build/images/x\n",
		"- name: own\n  type: binary\n  location: build/bin/own\n",
		record("remote", "amd64", "https://example.com/remote"),
		record("lfs", "amd64", "build/bin/lfs"),
		record("lfs", "amd64", "build/bin/lfs"))

	report, err := scan(t, scannerOfLFS(t, root, "v3.8.1"), "", root)
	require.NoError(t, err)
	assert.Equal(t, 1, report.Programs)
}

func TestScanReadsAnAbsoluteLocation(t *testing.T) {
	t.Parallel()

	root := workspace(t, record("lfs", "amd64", "file:///w/lfs"))

	scanner := vulnadaptermock.NewMockScanner(t)
	scanner.EXPECT().Identify("/w/lfs").Return(vulnadapter.Program{Package: lfs}, true, nil).Once()
	scanner.EXPECT().Findings(mock.Anything, "/w/lfs").Return(nil, nil).Once()

	_, err := scan(t, scanner, "", root)
	require.NoError(t, err)
}

func TestScanRefusesAWorkspaceWithoutAProgram(t *testing.T) {
	t.Parallel()

	_, err := scan(t, vulnadaptermock.NewMockScanner(t), "", t.TempDir())
	require.ErrorIs(t, err, scancontroller.ErrNoPrograms)
}

func TestScanRefusesARecordItCannotRead(t *testing.T) {
	t.Parallel()

	root := workspace(t, "  : broken\n: x")

	_, err := scan(t, vulnadaptermock.NewMockScanner(t), "", root)
	require.ErrorContains(t, err, "artifact-store.yaml")
}

func TestTheFirstFailureStopsTheOtherScansAndIsTheReportedCause(t *testing.T) {
	t.Parallel()

	root := workspace(t, record("a", "amd64", "a"), record("b", "amd64", "b"))
	started := make(chan struct{})

	scanner := vulnadaptermock.NewMockScanner(t)
	scanner.EXPECT().Identify(mock.Anything).Return(vulnadapter.Program{Package: lfs}, true, nil).Maybe()
	scanner.EXPECT().Findings(mock.Anything, filepath.Join(root, "tools", "a")).
		RunAndReturn(func(ctx context.Context, _ string) ([]vulnadapter.Finding, error) {
			close(started)
			<-ctx.Done()

			return nil, ctx.Err()
		}).Once()
	scanner.EXPECT().Findings(mock.Anything, filepath.Join(root, "tools", "b")).
		RunAndReturn(func(context.Context, string) ([]vulnadapter.Finding, error) {
			<-started

			return nil, assert.AnError
		}).Once()

	_, err := scan(t, scanner, "", root)
	require.ErrorIs(t, err, assert.AnError)
	require.ErrorContains(t, err, "scanning b for linux/amd64")
}

func TestAFailedScanIsNoCleanScan(t *testing.T) {
	t.Parallel()

	root := workspace(t, record("lfs", "amd64", "build/bin/lfs"))

	unread := vulnadaptermock.NewMockScanner(t)
	unread.EXPECT().Identify(mock.Anything).Return(vulnadapter.Program{}, false, assert.AnError).Once()

	_, err := scan(t, unread, "", root)
	require.ErrorIs(t, err, assert.AnError)

	unasked := vulnadaptermock.NewMockScanner(t)
	unasked.EXPECT().Identify(mock.Anything).Return(vulnadapter.Program{}, true, nil).Once()
	unasked.EXPECT().Findings(mock.Anything, mock.Anything).Return(nil, assert.AnError).Once()

	_, err = scan(t, unasked, "", root)
	require.ErrorIs(t, err, assert.AnError)
}
