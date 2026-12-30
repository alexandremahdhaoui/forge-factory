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

package vulnadapter_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/execadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/vulnadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/mocks/execadaptermock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const answer = `{"config":{"scanner_name":"govulncheck","scan_level":"symbol","scan_mode":"binary"}}
{"progress":{"message":"Checking the binary"}}
{"osv":{"id":"GO-2026-6603","summary":"memory exhaustion in net/http"}}
{"osv":{"id":"GO-2026-6303","summary":"a problem in a package that the program does not contain"}}
{"finding":{"osv":"GO-2026-6603","fixed_version":"v0.60.0","trace":[{"module":"golang.org/x/net","version":"v0.57.0"}]}}
{"finding":{"osv":"GO-2026-6603","fixed_version":"v0.60.0","trace":[{"module":"golang.org/x/net","version":"v0.57.0","package":"golang.org/x/net/http2"}]}}
{"finding":{"osv":"GO-2026-6603","fixed_version":"v0.60.0","trace":[{"module":"golang.org/x/net","version":"v0.57.0","package":"golang.org/x/net/http2","function":"ReadFrame"}]}}
{"finding":{"osv":"GO-2026-6603","fixed_version":"v0.60.0","trace":[{"module":"golang.org/x/net","version":"v0.57.0","package":"golang.org/x/net/http2","function":"Close"}]}}
{"finding":{"osv":"GO-2026-6303","fixed_version":"v0.55.0","trace":[{"module":"golang.org/x/crypto","version":"v0.54.0"}]}}
`

type quiet struct {
	waits []time.Duration
	lines int
}

func (q *quiet) adapter(runner execadapter.Runner) *vulnadapter.Vulncheck {
	return vulnadapter.New(runner,
		func(d time.Duration) { q.waits = append(q.waits, d) },
		func(string, ...any) { q.lines++ })
}

func runnerWithGovulncheck(t *testing.T) *execadaptermock.MockRunner {
	t.Helper()

	runner := execadaptermock.NewMockRunner(t)
	runner.EXPECT().LookPath("govulncheck").Return("/bin/govulncheck", true).Maybe()

	return runner
}

func expectScan(runner *execadaptermock.MockRunner, res execadapter.Result, err error) *execadaptermock.MockRunner_Run_Call {
	return runner.EXPECT().Run(mock.Anything, "", "govulncheck", "-mode", "binary", "-format", "json", "/w/tool").
		Return(res, err)
}

func TestFindingsNamesOnlyTheProblemsWhoseCodeIsInsideTheProgram(t *testing.T) {
	t.Parallel()

	runner := runnerWithGovulncheck(t)
	expectScan(runner, execadapter.Result{Stdout: answer}, nil).Once()

	got, err := (&quiet{}).adapter(runner).Findings(t.Context(), "/w/tool")
	require.NoError(t, err)

	assert.Equal(t, []vulnadapter.Finding{{
		ID: "GO-2026-6603", Summary: "memory exhaustion in net/http",
		Module: "golang.org/x/net", Version: "v0.57.0", FixedIn: "v0.60.0",
	}}, got)
}

func TestFindingsComeInTheSameOrderInEachRun(t *testing.T) {
	t.Parallel()

	const line = `{"finding":{"osv":"%s","trace":[{"module":"%s","function":"f"}]}}`

	stdout := `{"config":{"scan_level":"symbol"}}` +
		fmt.Sprintf(line, "GO-2", "a") + fmt.Sprintf(line, "GO-1", "b") + fmt.Sprintf(line, "GO-1", "a")

	runner := runnerWithGovulncheck(t)
	expectScan(runner, execadapter.Result{Stdout: stdout}, nil).Once()

	got, err := (&quiet{}).adapter(runner).Findings(t.Context(), "/w/tool")
	require.NoError(t, err)
	assert.Equal(t, []vulnadapter.Finding{{ID: "GO-1", Module: "a"}, {ID: "GO-1", Module: "b"}, {ID: "GO-2", Module: "a"}}, got)
}

func TestFindingsAsksAgainAfterABrokenConnection(t *testing.T) {
	t.Parallel()

	runner := runnerWithGovulncheck(t)
	expectScan(runner, execadapter.Result{ExitCode: 1, Stderr: "dial tcp: timeout"}, nil).Twice()
	expectScan(runner, execadapter.Result{Stdout: answer}, nil).Once()

	q := &quiet{}

	got, err := q.adapter(runner).Findings(t.Context(), "/w/tool")
	require.NoError(t, err)
	assert.Len(t, got, 1)
	assert.Equal(t, []time.Duration{2 * time.Second, 4 * time.Second}, q.waits)
	assert.Equal(t, 2, q.lines)
}

func TestFindingsStopsAfterFiveTriesAndNamesTheCause(t *testing.T) {
	t.Parallel()

	runner := runnerWithGovulncheck(t)
	expectScan(runner, execadapter.Result{ExitCode: 1, Stderr: "dial tcp: timeout"}, nil).Times(5)

	_, err := (&quiet{}).adapter(runner).Findings(t.Context(), "/w/tool")
	require.ErrorContains(t, err, "dial tcp: timeout")
	require.ErrorContains(t, err, "All 5 tries failed")
}

func TestFindingsDoesNotAskAgainAfterTheCallerStopped(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	runner := runnerWithGovulncheck(t)
	expectScan(runner, execadapter.Result{}, errors.New("signal: killed")).Once()

	_, err := (&quiet{}).adapter(runner).Findings(ctx, "/w/tool")
	require.ErrorContains(t, err, "signal: killed")
}

func TestFindingsRefusesAnAnswerThatProvesNoScanOfTheCode(t *testing.T) {
	t.Parallel()

	for name, stdout := range map[string]string{
		"an empty answer":         "",
		"no config":               `{"progress":{"message":"x"}}`,
		"a scan of modules only":  `{"config":{"scan_level":"module"}}`,
		"a broken line":           `{"config":{"scan_level":"symbol"}} {`,
		"a finding with no trace": `{"config":{"scan_level":"symbol"}} {"finding":{"osv":"GO-1"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			runner := runnerWithGovulncheck(t)
			expectScan(runner, execadapter.Result{Stdout: stdout}, nil).Once()

			_, err := (&quiet{}).adapter(runner).Findings(t.Context(), "/w/tool")
			require.ErrorContains(t, err, "/w/tool")
		})
	}
}

func TestFindingsRefusesByNameWithoutGovulncheck(t *testing.T) {
	t.Parallel()

	runner := execadaptermock.NewMockRunner(t)
	runner.EXPECT().LookPath("govulncheck").Return("", false).Once()

	_, err := (&quiet{}).adapter(runner).Findings(t.Context(), "/w/tool")
	require.ErrorIs(t, err, vulnadapter.ErrNoScanner)
}

func TestIdentifyReadsTheNameThatGoWroteIntoTheProgram(t *testing.T) {
	t.Parallel()

	self, err := os.Executable()
	require.NoError(t, err)

	got, isGo, err := (&quiet{}).adapter(runnerWithGovulncheck(t)).Identify(self)
	require.NoError(t, err)
	assert.True(t, isGo)
	assert.Contains(t, got.Package, "vulnadapter")
}

func TestIdentifyAnswersThatAForeignFileIsNoGoProgram(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "foreign")
	require.NoError(t, os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o600))

	_, isGo, err := (&quiet{}).adapter(runnerWithGovulncheck(t)).Identify(path)
	require.NoError(t, err)
	assert.False(t, isGo)
}

func TestIdentifyRefusesAFileThatIsNotThere(t *testing.T) {
	t.Parallel()

	_, _, err := (&quiet{}).adapter(runnerWithGovulncheck(t)).Identify("/nowhere/tool")
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestVersionIsTheFirstLineThatTheProgramPrints(t *testing.T) {
	t.Parallel()

	runner := runnerWithGovulncheck(t)
	runner.EXPECT().Run(mock.Anything, "", "/w/bwrap", "--version").
		Return(execadapter.Result{Stdout: "bubblewrap 0.13.1\nmore\n"}, nil).Once()

	got, err := (&quiet{}).adapter(runner).Version(t.Context(), "/w/bwrap")
	require.NoError(t, err)
	assert.Equal(t, "bubblewrap 0.13.1", got)
}

func TestEachForeignCallHasALimitOfTime(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		runner := runnerWithGovulncheck(t)
		runner.EXPECT().Run(mock.Anything, "", mock.Anything, mock.Anything).
			RunAndReturn(waitForTheLimit).Once()
		runner.EXPECT().Run(mock.Anything, "", "govulncheck", "-mode", "binary", "-format", "json", "/w/tool").
			RunAndReturn(waitForTheLimit).Times(5)

		start := time.Now()
		_, err := (&quiet{}).adapter(runner).Version(t.Context(), "/w/bwrap")
		require.ErrorContains(t, err, "did not end within the limit of 10s")
		assert.Equal(t, 10*time.Second, time.Since(start))

		_, err = (&quiet{}).adapter(runner).Findings(t.Context(), "/w/tool")
		require.ErrorContains(t, err, "did not end within the limit of 2m0s")
	})
}

func waitForTheLimit(ctx context.Context, _, _ string, _ ...string) (execadapter.Result, error) {
	<-ctx.Done()

	return execadapter.Result{ExitCode: -1}, nil
}

func TestVersionRefusesAProgramThatNamesNone(t *testing.T) {
	t.Parallel()

	for name, res := range map[string]execadapter.Result{
		"a failed call":   {ExitCode: 2, Stdout: "x", Stderr: "unknown flag"},
		"an empty answer": {},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			runner := runnerWithGovulncheck(t)
			runner.EXPECT().Run(mock.Anything, "", "/w/bwrap", "--version").Return(res, nil).Once()

			_, err := (&quiet{}).adapter(runner).Version(t.Context(), "/w/bwrap")
			require.ErrorContains(t, err, "/w/bwrap")
		})
	}

	runner := runnerWithGovulncheck(t)
	runner.EXPECT().Run(mock.Anything, "", "/w/bwrap", "--version").
		Return(execadapter.Result{}, assert.AnError).Once()

	_, err := (&quiet{}).adapter(runner).Version(t.Context(), "/w/bwrap")
	require.ErrorIs(t, err, assert.AnError)
}
