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

package workspacecontroller

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/fsadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/addcontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/clonecontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/copiescontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/resolvecontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/revisioncontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/runcontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/runtimecontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/scancontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/speccontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/statuscontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/synccontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/toolingcontroller"
	"github.com/alexandremahdhaoui/forge-factory/pkg/config"
)

const FactoryFile = "forge-factory.yaml"

var (
	ErrDrift    = errors.New("the workspace disagrees with the factory")
	ErrUnlocked = errors.New("the files were written and the dependency closure did not resolve")
	ErrProblems = errors.New("the security scan refuses at least one program, and the lines above name each reason. " +
		"Use the version that repairs a problem. " +
		"docs/concepts.md of forge-factory describes the written exceptions in forge-factory.yaml")
)

type Input struct {
	Config       string
	Root         string
	ToolingFrom  string
	Offline      bool
	PrunePins    bool
	RegisterHead bool
}

type Workspace interface {
	Validate(ctx context.Context, input Input) (string, error)
	Clone(ctx context.Context, input Input) (string, error)
	Sync(ctx context.Context, input Input) (string, error)
	Lock(ctx context.Context, input Input) (string, error)
	Take(ctx context.Context, input Input, file string) (string, error)
	Status(ctx context.Context, input Input) (string, error)
	SecurityScan(ctx context.Context, input Input) (string, error)
	Add(ctx context.Context, input Input, repo config.Repo) (string, error)
	Bump(ctx context.Context, input Input, dependency, version string) (string, error)
	Checkout(ctx context.Context, input Input, revision string) (string, error)
	Bootstrap(ctx context.Context, input Input, request runcontroller.BootstrapRequest) (string, error)
	Run(ctx context.Context, request runcontroller.Request) (int, error)
	CleanCache(ctx context.Context, directory string) (string, error)
}

type Parts struct {
	Files        fsadapter.FS
	Clone        clonecontroller.Cloner
	Add          addcontroller.Adder
	Copies       copiescontroller.Keeper
	Sync         synccontroller.Syncer
	Revise       revisioncontroller.Reviser
	State        statuscontroller.Stater
	Run          runcontroller.Runner
	Tooling      toolingcontroller.Applier
	Runtimes     runtimecontroller.Provisioner
	Scan         scancontroller.Scanner
	Distribution func(address string) toolingcontroller.Fetcher
}

type Controller struct{ parts Parts }

var _ Workspace = (*Controller)(nil)

func New(parts Parts) *Controller { return &Controller{parts: parts} }

type opened struct {
	Parts

	input   Input
	factory config.Factory
	path    string
	root    string
	text    strings.Builder
}

func (p Parts) factoryIn(file string, atItsHead bool) (config.Factory, error) {
	raw, err := p.Files.ReadFile(file)
	if err != nil {
		return config.Factory{}, err
	}

	factory, err := config.Parse(raw)
	if err != nil {
		return config.Factory{}, fmt.Errorf("reading %s: %w", file, err)
	}

	if atItsHead && factory.Register != nil {
		factory.Register.Revision = ""
	}

	return factory, nil
}

func (c *Controller) open(input Input) (*opened, error) {
	factory, err := c.parts.factoryIn(input.Config, input.RegisterHead)
	if err != nil {
		return nil, err
	}

	root := input.Root
	if root == "" {
		root = filepath.Dir(input.Config)
	}

	absolute, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolving %s: %w", root, err)
	}

	return &opened{Parts: c.parts, input: input, factory: factory, path: input.Config, root: absolute}, nil
}

func (c *Controller) inside(input Input, work func(w *opened) error) (string, error) {
	w, err := c.open(input)
	if err != nil {
		return "", err
	}

	err = work(w)

	return w.text.String(), err
}

func (c *Controller) Validate(_ context.Context, input Input) (string, error) {
	return c.inside(input, func(w *opened) error {
		w.text.WriteString(describe(w.factory))

		return nil
	})
}

func (c *Controller) Clone(ctx context.Context, input Input) (string, error) {
	return c.inside(input, func(w *opened) error { return w.clone(ctx) })
}

func (c *Controller) Sync(ctx context.Context, input Input) (string, error) {
	return c.inside(input, func(w *opened) error { return w.sync(ctx) })
}

func (c *Controller) Lock(ctx context.Context, input Input) (string, error) {
	return c.inside(input, func(w *opened) error { return w.lock(ctx) })
}

func (c *Controller) Take(ctx context.Context, input Input, file string) (string, error) {
	return c.inside(input, func(w *opened) error {
		report, err := w.Parts.Sync.Take(w.root, file)
		if err != nil {
			return err
		}

		w.text.WriteString(renderTake(report))

		return w.sync(ctx)
	})
}

func (c *Controller) Status(ctx context.Context, input Input) (string, error) {
	return c.inside(input, func(w *opened) error {
		report, err := w.State.Status(ctx, w.factory, w.root, input.Offline)
		if err != nil {
			return err
		}

		w.text.WriteString(renderStatus(report))

		if !report.Agrees() {
			return ErrDrift
		}

		return nil
	})
}

func (c *Controller) SecurityScan(ctx context.Context, input Input) (string, error) {
	return c.inside(input, func(w *opened) error {
		report, err := w.Scan.Scan(ctx, w.factory, w.root)
		if err != nil {
			return fmt.Errorf("scanning the built programs: %w", err)
		}

		w.text.WriteString(renderScan(report))

		if !report.Passes() {
			return ErrProblems
		}

		return nil
	})
}

func (c *Controller) Add(ctx context.Context, input Input, repo config.Repo) (string, error) {
	return c.inside(input, func(w *opened) error {
		report, err := w.Parts.Add.Add(ctx, w.factory, w.path, w.root, repo)
		if err != nil {
			return err
		}

		w.text.WriteString(renderAdd(repo, report))
		w.factory.Repos = append(w.factory.Repos, repo)

		return w.sync(ctx)
	})
}

func (c *Controller) Bump(ctx context.Context, input Input, dependency, version string) (string, error) {
	return c.inside(input, func(w *opened) error {
		copies, err := w.Copies.Read(w.factory, w.path, w.root)
		if err != nil {
			return fmt.Errorf("bumping %q: %w", dependency, err)
		}

		next, edit, err := speccontroller.Bump(copies.Content, dependency, version)
		if err != nil {
			if declared := speccontroller.Dependencies(w.factory); len(declared) > 0 {
				return fmt.Errorf("%w\n  the factory declares: %s", err, strings.Join(declared, ", "))
			}

			return err
		}

		if err := w.Copies.Write(copies, next); err != nil {
			return fmt.Errorf("bumping %q: %w", dependency, err)
		}

		w.text.WriteString(renderChange("bumped "+dependency, copies, edit))

		if w.factory, err = config.Parse(next); err != nil {
			return err
		}

		if err := w.sync(ctx); err != nil {
			return err
		}

		return w.lock(ctx)
	})
}

func (c *Controller) Checkout(ctx context.Context, input Input, revision string) (string, error) {
	return c.inside(input, func(w *opened) error {
		result, err := w.Revise.Checkout(ctx, w.factory, w.root, revision)
		if err != nil {
			return err
		}

		w.text.WriteString(renderCheckout(result))

		if slices.Contains(result.Copies, FactoryFile) {
			atItsHead := w.factory.Register != nil && w.factory.Register.Revision == ""
			if w.factory, err = w.factoryIn(w.path, atItsHead); err != nil {
				return err
			}
		}

		if err := w.sync(ctx); err != nil {
			return err
		}

		locks, err := w.Revise.RestoreLocks(ctx, w.factory, w.root, result.Revision)
		if err != nil {
			return err
		}

		for _, lock := range locks {
			fmt.Fprintf(&w.text, "restored lock %s\n", lock)
		}

		return nil
	})
}

func (c *Controller) Bootstrap(ctx context.Context, input Input, request runcontroller.BootstrapRequest) (string, error) {
	factory, root, err := c.parts.Run.Bootstrap(ctx, request)
	if err != nil {
		return "", err
	}

	w := &opened{Parts: c.parts, input: input, factory: factory, path: filepath.Join(root, FactoryFile), root: root}
	err = w.clone(ctx)

	return w.text.String(), err
}

func (c *Controller) Run(ctx context.Context, request runcontroller.Request) (int, error) {
	return c.parts.Run.Run(ctx, request)
}

func (c *Controller) CleanCache(_ context.Context, directory string) (string, error) {
	if exists, _ := c.parts.Files.IsDir(directory); !exists {
		return "cache: nothing at " + directory + "\n", nil
	}

	if err := c.parts.Files.Remove(directory); err != nil {
		return "", fmt.Errorf("cleaning the cache: %w", err)
	}

	return fmt.Sprintf("cache: removed %s - the next run rebuilds it\n", directory), nil
}

func (w *opened) clone(ctx context.Context) error {
	report, err := w.Clone.Clone(ctx, w.factory, w.root)
	if err != nil {
		return err
	}

	w.text.WriteString(renderClone(report))

	return w.sync(ctx)
}

func (w *opened) lock(ctx context.Context) error {
	report, err := w.Sync.Lock(ctx, w.factory, w.root, "")
	if err != nil {
		return err
	}

	w.text.WriteString(renderSync(report))

	return w.refuseUnlocked(report)
}

func (w *opened) refuseUnlocked(report synccontroller.Report) error {
	if len(report.Unlocked) > 0 && !w.input.Offline {
		return fmt.Errorf("%w: %s", ErrUnlocked, report.Unlocked[0])
	}

	return nil
}

func (w *opened) sync(ctx context.Context) error {
	if !w.input.PrunePins {
		_, err := w.syncOnce(ctx)

		return err
	}

	w.input.PrunePins = false

	copies, err := w.Copies.Read(w.factory, w.path, w.root)
	if err != nil {
		return fmt.Errorf("pruning dead pins: %w", err)
	}

	report, err := w.syncOnce(ctx)
	if err != nil {
		return err
	}

	isPruned, err := w.pruneDeadPins(copies, report)
	if err != nil || !isPruned {
		return err
	}

	_, err = w.syncOnce(ctx)

	return err
}

func (w *opened) syncOnce(ctx context.Context) (synccontroller.Report, error) {
	report, err := w.Sync.Sync(ctx, w.factory, w.root, "")
	if err != nil {
		return synccontroller.Report{}, err
	}

	locksAgain := len(report.Unlocked) > 0 && len(report.Runtimes) > 0

	shown := report
	if locksAgain {
		shown.Unlocked = nil
	}

	w.text.WriteString(renderSync(shown))

	if err := w.provide(ctx, report); err != nil {
		return synccontroller.Report{}, err
	}

	if locksAgain {
		withRuntimes, err := w.Sync.Lock(ctx, w.factory, w.root, "")
		if err != nil {
			return synccontroller.Report{}, err
		}

		w.text.WriteString(renderSync(withRuntimes))

		report.Unlocked = withRuntimes.Unlocked
	}

	return report, w.refuseUnlocked(report)
}

func (w *opened) provide(ctx context.Context, sync synccontroller.Report) error {
	if from := w.input.ToolingFrom; from != "" {
		report, err := w.Tooling.Apply(toolingcontroller.Request{Root: w.root, Source: w.Distribution(from), SourceName: from})
		if err != nil {
			return fmt.Errorf("consuming the distribution from %s: %w", from, err)
		}

		w.text.WriteString(renderTooling(report))
	}

	if len(sync.Runtimes) > 0 {
		report, err := w.Runtimes.Provision(ctx, w.factory, w.root, "", sync.Runtimes)
		if err != nil {
			return fmt.Errorf("provisioning the runtimes: %w", err)
		}

		w.text.WriteString(renderRuntimes(report))
	}

	if len(sync.Toolchain) > 0 {
		report, err := w.Tooling.ProvisionBinaries(ctx, w.root, "", sync.Toolchain)
		if err != nil {
			return fmt.Errorf("provisioning the toolchain: %w", err)
		}

		w.text.WriteString(renderBinaries(report))
	}

	return nil
}

func (w *opened) pruneDeadPins(copies copiescontroller.Copies, report synccontroller.Report) (bool, error) {
	var dead []string

	for _, note := range report.Notes {
		if dependency, ok := resolvecontroller.DeadPin(note); ok {
			dead = append(dead, dependency)
		}
	}

	if len(dead) == 0 {
		return false, nil
	}

	next, edits, err := speccontroller.PrunePins(copies.Content, dead)
	if err != nil {
		return false, err
	}

	if err := w.Copies.Write(copies, next); err != nil {
		return false, fmt.Errorf("pruning dead pins: %w", err)
	}

	for _, edit := range edits {
		w.text.WriteString(renderChange("pruned a dead pin", copies, edit))
	}

	w.factory, err = config.Parse(next)

	return err == nil, err
}
