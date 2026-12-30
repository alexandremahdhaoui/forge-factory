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

package vulnadapter

import (
	"cmp"
	"context"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
	"time"

	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/execadapter"
)

const (
	program        = "govulncheck"
	tries          = 5
	firstWait      = 2 * time.Second
	limitOfOneTry  = 2 * time.Minute
	limitOfVersion = 10 * time.Second
)

var (
	ErrNoScanner = errors.New("govulncheck is not in PATH. " +
		"Name it below toolchain.binaries in forge-factory.yaml and run forge-factory sync")
	errNoScan = errors.New("the answer of govulncheck proves no scan of the code")
)

type Program struct {
	Package string
	Version string
}

type Finding struct {
	ID      string
	Summary string
	Module  string
	Version string
	FixedIn string
}

type Scanner interface {
	Identify(path string) (found Program, isGo bool, err error)
	Findings(ctx context.Context, path string) ([]Finding, error)
	Version(ctx context.Context, path string) (string, error)
}

type Vulncheck struct {
	runner execadapter.Runner
	sleep  func(time.Duration)
	log    func(format string, values ...any)
}

var _ Scanner = (*Vulncheck)(nil)

func New(runner execadapter.Runner, sleep func(time.Duration), log func(format string, values ...any)) *Vulncheck {
	return &Vulncheck{runner: runner, sleep: sleep, log: log}
}

func (v *Vulncheck) Identify(path string) (Program, bool, error) {
	info, err := buildinfo.ReadFile(path)

	var unreadable *fs.PathError

	switch {
	case errors.As(err, &unreadable):
		return Program{}, false, fmt.Errorf("reading the program: %w", err)
	case err != nil:
		return Program{}, false, nil
	}

	return Program{Package: info.Path, Version: info.Main.Version}, true, nil
}

func (v *Vulncheck) Findings(ctx context.Context, path string) ([]Finding, error) {
	if _, ok := v.runner.LookPath(program); !ok {
		return nil, ErrNoScanner
	}

	wait := firstWait

	for try := 1; ; try++ {
		out, err := v.ask(ctx, path)

		switch {
		case err == nil:
			return parse(path, out)
		case ctx.Err() != nil:
			return nil, err
		case try == tries:
			return nil, fmt.Errorf("%w. All %d tries failed", err, tries)
		}

		v.log("try %d of %d failed, the next try starts in %s: %v", try, tries, wait, err)
		v.sleep(wait)

		wait *= 2
	}
}

func (v *Vulncheck) ask(ctx context.Context, path string) (string, error) {
	res, err := v.runWithin(ctx, limitOfOneTry, program, "-mode", "binary", "-format", "json", path)
	if err != nil {
		return "", fmt.Errorf("scanning %s: %w", path, err)
	}

	if res.ExitCode != 0 {
		return "", fmt.Errorf("scanning %s: govulncheck exited %d: %s", path, res.ExitCode, strings.TrimSpace(res.Stderr))
	}

	return res.Stdout, nil
}

func (v *Vulncheck) runWithin(
	ctx context.Context, limit time.Duration, name string, args ...string,
) (execadapter.Result, error) {
	limited, stop := context.WithTimeout(ctx, limit)
	defer stop()

	res, err := v.runner.Run(limited, "", name, args...)
	if ctx.Err() == nil && errors.Is(limited.Err(), context.DeadlineExceeded) {
		return execadapter.Result{}, fmt.Errorf("%s did not end within the limit of %s", name, limit)
	}

	return res, err
}

type message struct {
	Config *struct {
		ScanLevel string `json:"scan_level"`
	} `json:"config"`
	OSV *struct {
		ID      string `json:"id"`
		Summary string `json:"summary"`
	} `json:"osv"`
	Finding *struct {
		OSV          string `json:"osv"`
		FixedVersion string `json:"fixed_version"`
		Trace        []struct {
			Module   string `json:"module"`
			Version  string `json:"version"`
			Function string `json:"function"`
		} `json:"trace"`
	} `json:"finding"`
}

func parse(path, out string) ([]Finding, error) {
	decoder := json.NewDecoder(strings.NewReader(out))
	summaries := map[string]string{}
	readsCode := false

	var findings []Finding

	for {
		var m message

		err := decoder.Decode(&m)
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return nil, fmt.Errorf("reading the answer of govulncheck for %s: %w", path, err)
		}

		if m.Config != nil {
			readsCode = m.Config.ScanLevel == "symbol"
		}

		if m.OSV != nil {
			summaries[m.OSV.ID] = m.OSV.Summary
		}

		if m.Finding == nil {
			continue
		}

		if len(m.Finding.Trace) == 0 {
			return nil, fmt.Errorf("%w: %s, finding %s has no trace", errNoScan, path, m.Finding.OSV)
		}

		if m.Finding.Trace[0].Function == "" {
			continue
		}

		found := Finding{
			ID: m.Finding.OSV, Module: m.Finding.Trace[0].Module,
			Version: m.Finding.Trace[0].Version, FixedIn: m.Finding.FixedVersion,
		}

		if !slices.Contains(findings, found) {
			findings = append(findings, found)
		}
	}

	if !readsCode {
		return nil, fmt.Errorf("%w: %s", errNoScan, path)
	}

	for i := range findings {
		findings[i].Summary = summaries[findings[i].ID]
	}

	slices.SortFunc(findings, func(a, b Finding) int {
		return cmp.Or(cmp.Compare(a.ID, b.ID), cmp.Compare(a.Module, b.Module))
	})

	return findings, nil
}

func (v *Vulncheck) Version(ctx context.Context, path string) (string, error) {
	res, err := v.runWithin(ctx, limitOfVersion, path, "--version")
	if err != nil {
		return "", fmt.Errorf("asking %s for its version: %w", path, err)
	}

	line, _, _ := strings.Cut(strings.TrimSpace(res.Stdout), "\n")
	if res.ExitCode != 0 || line == "" {
		return "", fmt.Errorf("asking %s for its version: exit code %d and the text %q", path, res.ExitCode, line)
	}

	return line, nil
}
