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

package scancontroller

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/alexandremahdhaoui/forge/pkg/forge"
	"sigs.k8s.io/yaml"

	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/fsadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/vulnadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/resolvecontroller"
	"github.com/alexandremahdhaoui/forge-factory/pkg/config"
)

const storePath = ".forge/artifact-store.yaml"

var ErrNoPrograms = errors.New("no repository of the workspace holds a built program for a platform. Run forge build first")

type Problem struct {
	Program        string
	ProgramVersion string
	Platforms      []string
	Finding        vulnadapter.Finding
	Exception      config.Acknowledgement
	Why            string
}

type Unchecked struct {
	Program   string
	Version   string
	Platforms []string
	Exception config.IgnoredProgram
	Why       string
}

type Report struct {
	Programs         int
	Refused          []Problem
	Accepted         []Problem
	RefusedUnchecked []Unchecked
	Unchecked        []Unchecked
	Outdated         []string
}

func (r Report) Passes() bool {
	return len(r.Refused) == 0 && len(r.RefusedUnchecked) == 0
}

type Scanner interface {
	Scan(ctx context.Context, f config.Factory, root string) (Report, error)
}

type Controller struct {
	fs       fsadapter.FS
	scanner  vulnadapter.Scanner
	resolver resolvecontroller.Resolver
	now      func() time.Time
	host     string
}

var _ Scanner = (*Controller)(nil)

func New(
	fs fsadapter.FS, scanner vulnadapter.Scanner, resolver resolvecontroller.Resolver, now func() time.Time, host string,
) *Controller {
	return &Controller{fs: fs, scanner: scanner, resolver: resolver, now: now, host: host}
}

type built struct {
	name     string
	platform string
	path     string
}

type scanned struct {
	built
	program  vulnadapter.Program
	isGo     bool
	findings []vulnadapter.Finding
}

func (c *Controller) Scan(ctx context.Context, f config.Factory, root string) (Report, error) {
	programs, err := c.builtPrograms(f, root)
	if err != nil {
		return Report{}, err
	}

	if len(programs) == 0 {
		return Report{}, ErrNoPrograms
	}

	exceptions, err := c.exceptionsOf(ctx, f, root)
	if err != nil {
		return Report{}, err
	}

	results, err := c.scanEach(ctx, programs)
	if err != nil {
		return Report{}, err
	}

	report := Report{Programs: len(programs)}
	c.decide(&report, exceptions, results)
	c.decideUnchecked(&report, f, c.uncheckedOf(ctx, results))

	if len(report.RefusedUnchecked) > 0 {
		return report, nil
	}

	outdated, err := c.outdated(ctx, f, root, exceptions)
	if err != nil {
		return Report{}, err
	}

	report.Outdated = append(report.Outdated, outdated...)

	return report, nil
}

func (c *Controller) builtPrograms(f config.Factory, root string) ([]built, error) {
	var out []built

	seen := map[string]bool{}

	for _, repo := range f.Repos {
		dir := filepath.Join(root, repo.Name)
		path := filepath.Join(dir, storePath)

		exists, err := c.fs.Exists(path)
		if err != nil {
			return nil, fmt.Errorf("looking for the built programs of %s: %w", repo.Name, err)
		}

		if !exists {
			continue
		}

		raw, err := c.fs.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("looking for the built programs of %s: %w", repo.Name, err)
		}

		var store forge.ArtifactStore
		if err := yaml.Unmarshal(raw, &store); err != nil {
			return nil, fmt.Errorf("reading %s: %w", path, err)
		}

		for _, artifact := range store.Artifacts {
			location, isFile := strings.CutPrefix(artifact.Location, "file://")
			isRemote := !isFile && strings.Contains(location, ":")

			if artifact.Type != forge.TypeBinary || artifact.OS == "" || artifact.Arch == "" ||
				location == "" || isRemote {
				continue
			}

			if !filepath.IsAbs(location) {
				location = filepath.Join(dir, location)
			}

			if seen[location] {
				continue
			}

			seen[location] = true

			out = append(out, built{
				name: artifact.Name, platform: artifact.OS + "/" + artifact.Arch, path: location,
			})
		}
	}

	slices.SortFunc(out, func(a, b built) int {
		return cmp.Or(cmp.Compare(a.name, b.name), cmp.Compare(a.platform, b.platform))
	})

	return out, nil
}

func (c *Controller) scanEach(ctx context.Context, programs []built) ([]scanned, error) {
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)

	results := make([]scanned, len(programs))
	slots := make(chan struct{}, max(2, runtime.GOMAXPROCS(0)))

	var group sync.WaitGroup

	for i, program := range programs {
		slots <- struct{}{}

		group.Go(func() {
			defer func() { <-slots }()

			if context.Cause(ctx) != nil {
				return
			}

			result, err := c.scanOne(ctx, program)
			if err != nil {
				stop(fmt.Errorf("scanning %s for %s: %w", program.name, program.platform, err))
			}

			results[i] = result
		})
	}

	group.Wait()

	return results, context.Cause(ctx)
}

func (c *Controller) scanOne(ctx context.Context, program built) (scanned, error) {
	out := scanned{built: program}

	var err error

	out.program, out.isGo, err = c.scanner.Identify(program.path)
	if err != nil || !out.isGo {
		return out, err
	}

	out.findings, err = c.scanner.Findings(ctx, program.path)

	return out, err
}

func (c *Controller) decide(report *Report, exceptions []*exception, results []scanned) {
	for _, result := range results {
		for _, finding := range result.findings {
			problem := Problem{
				Program: result.name, ProgramVersion: result.program.Version,
				Platforms: []string{result.platform}, Finding: finding,
			}

			accepted, why := judge(exceptions, result.program, finding, c.now())
			if accepted == nil {
				problem.Why = why
				report.Refused = addProblem(report.Refused, problem)

				continue
			}

			problem.Exception = accepted.Acknowledgement
			report.Accepted = addProblem(report.Accepted, problem)
		}
	}
}

func addProblem(problems []Problem, next Problem) []Problem {
	for i, p := range problems {
		if p.Program == next.Program && p.ProgramVersion == next.ProgramVersion && p.Finding == next.Finding {
			problems[i].Platforms = append(problems[i].Platforms, next.Platforms...)

			return problems
		}
	}

	return append(problems, next)
}

func (c *Controller) decideUnchecked(report *Report, f config.Factory, found []Unchecked) {
	const key = "toolchain.securityScan.ignore"

	var entries []config.IgnoredProgram
	if f.Toolchain != nil {
		entries = f.Toolchain.SecurityScan.Ignore
	}

	for _, u := range found {
		i := slices.IndexFunc(entries, func(e config.IgnoredProgram) bool { return e.Name == u.Program })

		switch {
		case i < 0:
			u.Why = key + " does not name it"
		case entries[i].Version != u.Version:
			u.Why = fmt.Sprintf("the entry in %s counts for %q only", key, entries[i].Version)
		case entries[i].Refusal(c.now()) != "":
			u.Why = "the entry in " + key + " ended, " + entries[i].Refusal(c.now())
		default:
			u.Exception = entries[i]
			report.Unchecked = append(report.Unchecked, u)

			continue
		}

		report.RefusedUnchecked = append(report.RefusedUnchecked, u)
	}

	for _, e := range entries {
		if !slices.ContainsFunc(found, func(u Unchecked) bool { return u.Program == e.Name }) {
			report.Outdated = append(report.Outdated, fmt.Sprintf("the entry %s in %s", e.Name, key))
		}
	}
}

func (c *Controller) uncheckedOf(ctx context.Context, results []scanned) []Unchecked {
	var out []Unchecked

	for _, result := range results {
		if result.isGo {
			continue
		}

		i := slices.IndexFunc(out, func(u Unchecked) bool { return u.Program == result.name })
		if i < 0 {
			i = len(out)
			out = append(out, Unchecked{
				Program: result.name,
				Version: fmt.Sprintf("version unknown, because there is no program for %s to ask", c.host),
			})
		}

		out[i].Platforms = append(out[i].Platforms, result.platform)

		if result.platform != c.host {
			continue
		}

		version, err := c.scanner.Version(ctx, result.path)
		if err != nil {
			version = fmt.Sprintf("version unknown: %v", err)
		}

		out[i].Version = version
	}

	return out
}
