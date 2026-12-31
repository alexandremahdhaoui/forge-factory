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

package clidriver_test

import (
	"testing"

	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/vulnadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/scancontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/workspacecontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/driver/clidriver"
	"github.com/alexandremahdhaoui/forge-factory/pkg/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func (h *harness) scans(report scancontroller.Report, err error) {
	h.reads(factory)
	h.scan.EXPECT().Scan(mock.Anything, mock.Anything, mock.Anything).Return(report, err).Once()
}

func problem(id, fixed, why string) scancontroller.Problem {
	return scancontroller.Problem{
		Program: "lfs", ProgramVersion: "v3.8.1", Platforms: []string{"linux/amd64", "linux/arm64"}, Why: why,
		Finding: vulnadapter.Finding{
			ID: id, Summary: "server crash", Module: "golang.org/x/net", Version: "v0.57.0", FixedIn: fixed,
		},
	}
}

func TestScanFailsAndNamesEachProblemWithTheVersionThatRepairsIt(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.scans(scancontroller.Report{Programs: 2, Refused: []scancontroller.Problem{
		problem("GO-1", "v0.60.0", "the exception counts for v3.8.0 only"),
		problem("GO-2", "", ""),
	}}, nil)

	require.ErrorIs(t, h.driver.Run(t.Context(), []string{"security-scan"}), workspacecontroller.ErrProblems)
	assert.Equal(t, `scanned 2 programs, 2 known problems and 0 programs that nobody can check have no valid exception
  problem GO-1 in lfs v3.8.1 for linux/amd64 and linux/arm64: server crash
    the program contains golang.org/x/net v0.57.0, v0.60.0 repairs it
    the exception counts for v3.8.0 only
  problem GO-2 in lfs v3.8.1 for linux/amd64 and linux/arm64: server crash
    the program contains golang.org/x/net v0.57.0, no version repairs it
`, h.out.String())
}

func TestScanPassesAndNamesWhatNobodyCheckedAndWhatIsAccepted(t *testing.T) {
	t.Parallel()

	limited, unlimited := problem("GO-1", "", ""), problem("GO-2", "", "")
	limited.Exception = config.Acknowledgement{ID: "GO-1", Reason: "no server", Expires: "2027-03-31"}
	unlimited.Exception = config.Acknowledgement{ID: "GO-2", Reason: "no client"}

	h := newHarness(t)
	h.scans(scancontroller.Report{
		Programs: 4,
		Accepted: []scancontroller.Problem{limited, unlimited},
		Unchecked: []scancontroller.Unchecked{{
			Program: "bwrap", Version: "bubblewrap 0.13.1", Platforms: []string{"linux/amd64", "linux/arm64"},
			Exception: config.IgnoredProgram{Reason: "written in C", Expires: "2027-03-31"},
		}},
		Outdated: []string{"the exception GO-3 for lfs"},
	}, nil)

	require.NoError(t, h.driver.Run(t.Context(), []string{"security-scan"}))
	assert.Equal(t, `scanned 4 programs, 0 known problems and 0 programs that nobody can check have no valid exception
  nobody can check bwrap with the version "bubblewrap 0.13.1" for linux/amd64 and linux/arm64, accepted until 2027-03-31: written in C
  accepted GO-1 of golang.org/x/net v0.57.0 in lfs v3.8.1 until 2027-03-31: no server
  accepted GO-2 of golang.org/x/net v0.57.0 in lfs v3.8.1 without an end date: no client
  WARN no program needs the exception GO-3 for lfs any more, so delete it
`, h.out.String())
}

func TestScanFailsForAProgramThatNobodyCanCheckAndPrintsNoControlCharacter(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.scans(scancontroller.Report{Programs: 2, RefusedUnchecked: []scancontroller.Unchecked{
		{
			Program: "odd", Version: "\x1b[31modd 1\r", Platforms: []string{"linux/amd64"},
			Why: "toolchain.securityScan.ignore does not name it",
		},
		{
			Program: "bwrap", Version: "bubblewrap 0.13.1", Platforms: []string{"linux/arm64"},
			Why: "the entry in toolchain.securityScan.ignore ended, accepted until 2027-01-09",
		},
	}}, nil)

	require.ErrorIs(t, h.driver.Run(t.Context(), []string{"security-scan"}), workspacecontroller.ErrProblems)
	assert.Equal(t, `scanned 2 programs, 0 known problems and 2 programs that nobody can check have no valid exception
  nobody can check odd with the version "\x1b[31modd 1\r" for linux/amd64
    govulncheck needs the build information of Go, and the file has none that somebody can read
    toolchain.securityScan.ignore does not name it
  nobody can check bwrap with the version "bubblewrap 0.13.1" for linux/arm64
    govulncheck needs the build information of Go, and the file has none that somebody can read
    the entry in toolchain.securityScan.ignore ended, accepted until 2027-01-09
`, h.out.String())
}

func TestScanReportsAFailure(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.scans(scancontroller.Report{}, assert.AnError)

	require.ErrorIs(t, h.driver.Run(t.Context(), []string{"security-scan"}), assert.AnError)
}

func TestScanRefusesOffline(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.reads(factory)

	err := h.driver.Run(t.Context(), []string{"security-scan", "--offline"})
	require.ErrorIs(t, err, clidriver.ErrUsage)
	require.ErrorContains(t, err, "security-scan asks the public list of security problems")
}
