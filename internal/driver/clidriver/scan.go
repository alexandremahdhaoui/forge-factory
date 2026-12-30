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

package clidriver

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/alexandremahdhaoui/forge-factory/internal/controller/scancontroller"
	"github.com/alexandremahdhaoui/forge-factory/pkg/config"
)

var (
	ErrProblems = errors.New("the security scan refuses at least one program, and the lines above name each reason. " +
		"Use the version that repairs a problem. " +
		"docs/concepts.md of forge-factory describes the written exceptions in forge-factory.yaml")
	errScanOffline = fmt.Errorf("security-scan asks the public list of security problems, so it cannot run with --offline: %w", ErrUsage)
)

func (d *Driver) runScan(ctx context.Context, f config.Factory, root string) error {
	if d.offline {
		return errScanOffline
	}

	report, err := d.scan.Scan(ctx, f, root)
	if err != nil {
		return fmt.Errorf("scanning the built programs: %w", err)
	}

	if err := d.write(renderScan(report)); err != nil {
		return err
	}

	if !report.Passes() {
		return ErrProblems
	}

	return nil
}

func renderScan(report scancontroller.Report) string {
	var b strings.Builder

	fmt.Fprintf(&b, "scanned %d programs, %d known problems and %d programs that nobody can check have no valid exception\n",
		report.Programs, len(report.Refused), len(report.RefusedUnchecked))

	for _, u := range report.Unchecked {
		fmt.Fprintf(&b, "  nobody can check %s, accepted %s: %s\n",
			describeUnchecked(u), lastDay(u.Exception.Expires), u.Exception.Reason)
	}

	for _, p := range report.Accepted {
		fmt.Fprintf(&b, "  accepted %s of %s %s in %s %s %s: %s\n",
			p.Finding.ID, p.Finding.Module, p.Finding.Version, p.Program, p.ProgramVersion,
			lastDay(p.Exception.Expires), p.Exception.Reason)
	}

	for _, line := range report.Outdated {
		fmt.Fprintf(&b, "  WARN no program needs %s any more, so delete it\n", line)
	}

	for _, u := range report.RefusedUnchecked {
		fmt.Fprintf(&b, "  nobody can check %s\n", describeUnchecked(u))
		fmt.Fprintf(&b, "    govulncheck needs the build information of Go, and the file has none that somebody can read\n")
		fmt.Fprintf(&b, "    %s\n", u.Why)
	}

	for _, p := range report.Refused {
		fmt.Fprintf(&b, "  problem %s in %s %s for %s: %s\n",
			p.Finding.ID, p.Program, p.ProgramVersion, strings.Join(p.Platforms, " and "), p.Finding.Summary)

		repaired := "no version repairs it"
		if p.Finding.FixedIn != "" {
			repaired = p.Finding.FixedIn + " repairs it"
		}

		fmt.Fprintf(&b, "    the program contains %s %s, %s\n", p.Finding.Module, p.Finding.Version, repaired)

		if p.Why != "" {
			fmt.Fprintf(&b, "    %s\n", p.Why)
		}
	}

	return b.String()
}

func describeUnchecked(u scancontroller.Unchecked) string {
	return fmt.Sprintf("%s with the version %q for %s", u.Program, u.Version, strings.Join(u.Platforms, " and "))
}

func lastDay(expires string) string {
	if expires == "" {
		return "without an end date"
	}

	return "until " + expires
}
