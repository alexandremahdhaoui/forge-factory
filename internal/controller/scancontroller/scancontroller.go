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
}

type Outdated struct {
	Program string
	ID      string
}

type Report struct {
	Programs  int
	Refused   []Problem
	Accepted  []Problem
	Unchecked []Unchecked
	Outdated  []Outdated
}

type Scanner interface {
	Scan(ctx context.Context, f config.Factory, root string) (Report, error)
}

type Controller struct {
	fs      fsadapter.FS
	scanner vulnadapter.Scanner
	now     func() time.Time
	host    string
}

var _ Scanner = (*Controller)(nil)

func New(fs fsadapter.FS, scanner vulnadapter.Scanner, now func() time.Time, host string) *Controller {
	return &Controller{fs: fs, scanner: scanner, now: now, host: host}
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

	results, err := c.scanEach(ctx, programs)
	if err != nil {
		return Report{}, err
	}

	report := Report{Programs: len(programs)}
	c.decide(&report, f, results)
	c.nameUnchecked(ctx, &report, results)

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
			location := strings.TrimPrefix(artifact.Location, "file://")

			if artifact.Type != forge.TypeBinary || artifact.OS == "" || artifact.Arch == "" ||
				location == "" || strings.Contains(location, ":") {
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

func (c *Controller) decide(report *Report, f config.Factory, results []scanned) {
	for _, result := range results {
		entry, hasEntry := entryOf(f, result.program.Package)
		sameVersion := hasEntry && entry.Version == result.program.Version

		for _, finding := range result.findings {
			problem := Problem{
				Program: result.name, ProgramVersion: result.program.Version,
				Platforms: []string{result.platform}, Finding: finding,
			}

			i := slices.IndexFunc(entry.Acknowledge, func(a config.Acknowledgement) bool { return a.ID == finding.ID })
			if i < 0 {
				report.Refused = addProblem(report.Refused, problem)

				continue
			}

			problem.Exception = entry.Acknowledge[i]

			switch why := problem.Exception.Refusal(c.now()); {
			case !sameVersion:
				problem.Why = fmt.Sprintf("the exception counts for %s only", entry.Version)
				report.Refused = addProblem(report.Refused, problem)
			case why != "":
				problem.Why = "the exception ended, " + why
				report.Refused = addProblem(report.Refused, problem)
			default:
				report.Accepted = addProblem(report.Accepted, problem)
			}
		}

		if sameVersion {
			addOutdated(report, entry, result, results)
		}
	}
}

func addOutdated(report *Report, entry config.ToolchainBinary, result scanned, results []scanned) {
	for _, ack := range entry.Acknowledge {
		outdated := Outdated{Program: result.name, ID: ack.ID}

		stillFound := slices.ContainsFunc(results, func(other scanned) bool {
			return other.program == result.program &&
				slices.ContainsFunc(other.findings, func(f vulnadapter.Finding) bool { return f.ID == ack.ID })
		})

		if !stillFound && !slices.Contains(report.Outdated, outdated) {
			report.Outdated = append(report.Outdated, outdated)
		}
	}
}

func entryOf(f config.Factory, pkg string) (config.ToolchainBinary, bool) {
	if f.Toolchain != nil {
		for _, binary := range f.Toolchain.Binaries {
			if pkg != "" && binary.Module == pkg {
				return binary, true
			}
		}
	}

	return config.ToolchainBinary{}, false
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

func (c *Controller) nameUnchecked(ctx context.Context, report *Report, results []scanned) {
	for _, result := range results {
		if result.isGo {
			continue
		}

		i := slices.IndexFunc(report.Unchecked, func(u Unchecked) bool { return u.Program == result.name })
		if i < 0 {
			i = len(report.Unchecked)
			report.Unchecked = append(report.Unchecked, Unchecked{
				Program: result.name,
				Version: fmt.Sprintf("version unknown, because there is no program for %s to ask", c.host),
			})
		}

		report.Unchecked[i].Platforms = append(report.Unchecked[i].Platforms, result.platform)

		if result.platform != c.host {
			continue
		}

		version, err := c.scanner.Version(ctx, result.path)
		if err != nil {
			version = fmt.Sprintf("version unknown: %v", err)
		}

		report.Unchecked[i].Version = version
	}
}
