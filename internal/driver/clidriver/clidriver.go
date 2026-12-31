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
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/distadapter"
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
	"github.com/alexandremahdhaoui/forge-factory/internal/util/address"
	"github.com/alexandremahdhaoui/forge-factory/pkg/config"
)

const DefaultPath = "forge-factory.yaml"

var (
	ErrUsage = errors.New(
		"usage: forge-factory <clone|sync|lock|take|add|bump|checkout|status|security-scan|validate|run|bootstrap|cache> [args] " +
			"[--config path] [--root dir] [--offline] [--register-head]")
	ErrDrift = errors.New("the workspace disagrees with the factory")

	ErrUnlocked = errors.New("the files were written and the dependency closure did not resolve")

	errCacheVerb = fmt.Errorf("cache takes one verb, clean: %w", ErrUsage)
)

type Driver struct {
	offline     bool
	prune       bool
	toolingFrom string
	out         io.Writer
	fs          fsadapter.FS
	clone       clonecontroller.Cloner
	add         addcontroller.Adder
	copies      copiescontroller.Keeper
	sync        synccontroller.Syncer
	revise      revisioncontroller.Reviser
	state       statuscontroller.Stater
	run         runcontroller.Runner
	tooling     toolingcontroller.Applier
	runtimes    runtimecontroller.Provisioner
	scan        scancontroller.Scanner
	exit        func(int)
}

func New(
	out io.Writer,
	fs fsadapter.FS,
	clone clonecontroller.Cloner,
	add addcontroller.Adder,
	copies copiescontroller.Keeper,
	sync synccontroller.Syncer,
	revise revisioncontroller.Reviser,
	state statuscontroller.Stater,
	run runcontroller.Runner,
	tooling toolingcontroller.Applier,
	runtimes runtimecontroller.Provisioner,
	scan scancontroller.Scanner,
	exit func(int),
) *Driver {
	return &Driver{
		out: out, fs: fs, clone: clone, add: add, copies: copies, sync: sync,
		revise: revise, state: state, run: run, tooling: tooling,
		runtimes: runtimes, scan: scan, exit: exit,
	}
}

func (d *Driver) Run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return ErrUsage
	}

	verb := args[0]

	switch verb {
	case "run":
		return d.runRun(ctx, args[1:])
	case "bootstrap":
		return d.runBootstrap(ctx, args[1:])
	case "cache":
		return d.runCache(args[1:])
	}

	f, path, root, rest, err := d.load(verb, args[1:])
	if err != nil {
		return err
	}

	switch verb {
	case "validate":
		return d.write(describe(f))
	case "clone":
		return d.runClone(ctx, f, path, root)
	case "sync":
		return d.runSync(ctx, f, path, root)
	case "lock":
		return d.runLock(ctx, f, root)
	case "take":
		return d.runTake(ctx, f, path, root, rest)
	case "status":
		return d.runStatus(ctx, f, root)
	case "security-scan":
		return d.runScan(ctx, f, root)
	case "add":
		return d.runAdd(ctx, f, path, root, rest)
	case "bump":
		return d.runBump(ctx, f, path, root, rest)
	case "checkout":
		return d.runCheckout(ctx, f, path, root, rest)
	default:
		return fmt.Errorf("unknown subcommand %q: %w", verb, ErrUsage)
	}
}

func (d *Driver) runClone(ctx context.Context, f config.Factory, path, root string) error {
	report, err := d.clone.Clone(ctx, f, root)
	if err != nil {
		return err
	}

	if err := d.write(renderClone(report)); err != nil {
		return err
	}

	return d.runSync(ctx, f, path, root)
}

func renderClone(report clonecontroller.Report) string {
	var b strings.Builder

	fmt.Fprintf(&b, "cloned into %s\n", report.Root)

	for _, name := range report.Cloned {
		fmt.Fprintf(&b, "  cloned %s\n", name)
	}

	if len(report.Cloned) == 0 {
		fmt.Fprintf(&b, "  every member was already there\n")
	}

	return b.String()
}

func (d *Driver) runSync(ctx context.Context, f config.Factory, path, root string) error {
	var copies copiescontroller.Copies

	if d.prune {
		var err error

		copies, err = d.copies.Read(f, path, root)
		if err != nil {
			return fmt.Errorf("pruning dead pins: %w", err)
		}
	}

	report, err := d.sync.Sync(ctx, f, root, "")
	if err != nil {
		return err
	}

	locksAgain := len(report.Unlocked) > 0 && d.runtimes != nil && len(report.Runtimes) > 0

	shown := report
	if locksAgain {
		shown.Unlocked = nil
	}

	if err := d.write(renderSync(shown)); err != nil {
		return err
	}

	if err := d.applyTooling(ctx, f, root, report); err != nil {
		return err
	}

	if locksAgain {
		withRuntimes, err := d.sync.Lock(ctx, f, root, "")
		if err != nil {
			return err
		}

		if err := d.write(renderSync(withRuntimes)); err != nil {
			return err
		}

		report.Unlocked = withRuntimes.Unlocked
	}

	if err := d.refuseUnlocked(report); err != nil {
		return err
	}

	if !d.prune {
		return nil
	}

	d.prune = false

	updated, pruned, err := d.pruneDeadPins(copies, report)
	if err != nil || !pruned {
		return err
	}

	return d.runSync(ctx, updated, path, root)
}

func (d *Driver) runTake(ctx context.Context, f config.Factory, path, root string, rest []string) error {
	if len(rest) != 1 {
		return fmt.Errorf("take names one rendered file: %w", ErrUsage)
	}

	report, err := d.sync.Take(root, rest[0])
	if err != nil {
		return err
	}

	if err := d.write(renderTake(report)); err != nil {
		return err
	}

	return d.runSync(ctx, f, path, root)
}

func renderTake(report synccontroller.TakeReport) string {
	var b strings.Builder

	fmt.Fprintf(&b, "took %s\n", report.Path)
	fmt.Fprintf(&b, "  the file on disk is kept at %s\n", report.Backup)

	return b.String()
}

func (d *Driver) runLock(ctx context.Context, f config.Factory, root string) error {
	report, err := d.sync.Lock(ctx, f, root, "")
	if err != nil {
		return err
	}

	if err := d.write(renderSync(report)); err != nil {
		return err
	}

	return d.refuseUnlocked(report)
}

func (d *Driver) refuseUnlocked(report synccontroller.Report) error {
	if len(report.Unlocked) > 0 && !d.offline {
		return fmt.Errorf("%w: %s", ErrUnlocked, report.Unlocked[0])
	}

	return nil
}

func (d *Driver) applyTooling(ctx context.Context, f config.Factory, root string, sync synccontroller.Report) error {
	if d.tooling == nil {
		return nil
	}

	base := d.toolingFrom
	if base == "" {
		base = os.Getenv("FORGE_DIST_MIRROR")
	}

	if base != "" {
		report, err := d.tooling.Apply(toolingcontroller.Request{
			Root:       root,
			Source:     distadapter.New(base),
			SourceName: base,
		})
		if err != nil {
			return fmt.Errorf("consuming the distribution from %s: %w", base, err)
		}

		if err := d.write(renderTooling(report)); err != nil {
			return err
		}
	}

	if d.runtimes != nil && len(sync.Runtimes) > 0 {
		report, err := d.runtimes.Provision(ctx, f, root, "", sync.Runtimes)
		if err != nil {
			return fmt.Errorf("provisioning the runtimes: %w", err)
		}

		if err := d.write(renderRuntimes(report)); err != nil {
			return err
		}
	}

	if len(sync.Toolchain) > 0 {
		report, err := d.tooling.ProvisionBinaries(ctx, root, "", sync.Toolchain)
		if err != nil {
			return fmt.Errorf("provisioning the toolchain: %w", err)
		}

		if err := d.write(renderBinaries(report)); err != nil {
			return err
		}
	}

	return nil
}

func renderRuntimes(report runtimecontroller.Report) string {
	var b strings.Builder

	b.WriteString("runtimes\n")

	for _, name := range report.Installed {
		fmt.Fprintf(&b, "  installed %s\n", name)
	}

	for _, name := range report.Rebuilt {
		fmt.Fprintf(&b, "  rebuilt %s: the entry lacked a bin its description names\n", name)
	}

	for _, name := range report.Reused {
		fmt.Fprintf(&b, "  reused %s\n", name)
	}

	for _, line := range report.Satisfied {
		fmt.Fprintf(&b, "  %s\n", line)
	}

	return b.String()
}

func renderBinaries(report toolingcontroller.BinaryReport) string {
	var b strings.Builder

	b.WriteString("toolchain binaries\n")

	for _, name := range report.Installed {
		fmt.Fprintf(&b, "  installed %s\n", name)
	}

	for _, name := range report.Reused {
		fmt.Fprintf(&b, "  reused %s\n", name)
	}

	return b.String()
}

func renderTooling(report toolingcontroller.Report) string {
	var b strings.Builder

	fmt.Fprintf(&b, "tooling %s (%s)\n", report.Revision, report.Platform)

	for _, name := range report.Installed {
		fmt.Fprintf(&b, "  installed %s\n", name)
	}

	for _, name := range report.Reused {
		fmt.Fprintf(&b, "  reused %s\n", name)
	}

	if report.BinDir != "" {
		fmt.Fprintf(&b, "  linked %s\n", report.BinDir)
	}

	return b.String()
}

func (d *Driver) pruneDeadPins(
	copies copiescontroller.Copies,
	report synccontroller.Report,
) (config.Factory, bool, error) {
	var dead []string

	for _, note := range report.Notes {
		if dep, ok := resolvecontroller.DeadPin(note); ok {
			dead = append(dead, dep)
		}
	}

	if len(dead) == 0 {
		return config.Factory{}, false, nil
	}

	next, edits, err := speccontroller.PrunePins(copies.Content, dead)
	if err != nil {
		return config.Factory{}, false, err
	}

	if err := d.copies.Write(copies, next); err != nil {
		return config.Factory{}, false, fmt.Errorf("pruning dead pins: %w", err)
	}

	for _, e := range edits {
		if err := d.write(renderChange("pruned a dead pin", copies, e)); err != nil {
			return config.Factory{}, false, err
		}
	}

	updated, err := config.Parse(next)
	if err != nil {
		return config.Factory{}, false, err
	}

	return updated, true, nil
}

func (d *Driver) runCache(args []string) error {
	if len(args) == 0 || args[0] != "clean" {
		return errCacheVerb
	}

	fs := flag.NewFlagSet("cache", flag.ContinueOnError)
	fs.SetOutput(d.out)
	cache := fs.String("cache", "", "cache directory, defaults to the user cache")

	if err := parseFlags(fs, args[1:]); err != nil {
		return err
	}

	if len(fs.Args()) != 0 {
		return errCacheVerb
	}

	dir := *cache
	if dir == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			return fmt.Errorf("finding the cache directory: %w", err)
		}

		dir = filepath.Join(base, "forge-factory")
	}

	if ok, _ := d.fs.IsDir(dir); !ok {
		return d.write(fmt.Sprintf("cache: nothing at %s", dir))
	}

	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("removing the cache %s: %w", dir, err)
	}

	return d.write(fmt.Sprintf("cache: removed %s - the next run rebuilds it", dir))
}

func (d *Driver) runRun(ctx context.Context, args []string) error {
	req := runcontroller.Request{}

	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(d.out)
	factory := fs.String("factory", "", "resolve through this factory url[@rev], overriding everything")
	force := fs.Bool("force", false, "refresh the run cache")
	quiet := fs.Bool("quiet", false, "silence the progress lines")
	cache := fs.String("cache", "", "cache directory, defaults to the user cache")

	if err := parseFlags(fs, args); err != nil {
		return err
	}

	rest := fs.Args()

	for i, a := range rest {
		if a == "--" {
			req.Args = rest[i+1:]
			rest = rest[:i]

			break
		}
	}

	switch len(rest) {
	case 1:
		req.Target = rest[0]
	case 2:
		req.Target, req.Name = rest[0], rest[1]
	default:
		return fmt.Errorf("run takes a target and an optional runnable name: %w", ErrUsage)
	}

	req.Factory = address.Remote(*factory)
	req.Force = *force
	req.Quiet = *quiet
	req.CacheDir = *cache

	wd, err := os.Getwd()
	if err != nil {
		return err
	}

	req.WorkDir = wd

	code, err := d.run.Run(ctx, req)
	if err != nil {
		return err
	}

	if code != 0 {
		d.exit(code)
	}

	return nil
}

func (d *Driver) runBootstrap(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("bootstrap", flag.ContinueOnError)
	fs.SetOutput(d.out)
	quiet := fs.Bool("quiet", false, "silence the progress lines")
	cache := fs.String("cache", "", "cache directory, defaults to the user cache")

	if err := parseFlags(fs, args); err != nil {
		return err
	}

	rest := fs.Args()
	if len(rest) < 1 || len(rest) > 2 {
		return fmt.Errorf("bootstrap takes a factory url[@rev] and an optional directory: %w", ErrUsage)
	}

	dir := "."
	if len(rest) == 2 {
		dir = rest[1]
	}

	f, root, err := d.run.Bootstrap(ctx, runcontroller.BootstrapRequest{
		Factory: address.Remote(rest[0]), Dir: dir, Quiet: *quiet, CacheDir: *cache,
	})
	if err != nil {
		return err
	}

	return d.runClone(ctx, f, filepath.Join(root, DefaultPath), root)
}

func (d *Driver) runStatus(ctx context.Context, f config.Factory, root string) error {
	report, err := d.state.Status(ctx, f, root, d.offline)
	if err != nil {
		return err
	}

	if err := d.write(renderStatus(report)); err != nil {
		return err
	}

	if !report.Agrees() {
		return ErrDrift
	}

	return nil
}

func (d *Driver) runAdd(ctx context.Context, f config.Factory, path, root string, rest []string) error {
	if len(rest) < 2 {
		return fmt.Errorf("add takes a name, a url and any number of languages: %w", ErrUsage)
	}

	repo := config.Repo{Name: rest[0], URL: rest[1], Languages: rest[2:]}

	report, err := d.add.Add(ctx, f, path, root, repo)
	if err != nil {
		return err
	}

	if err := d.write(renderAdd(repo, report)); err != nil {
		return err
	}

	f.Repos = append(f.Repos, repo)

	return d.runSync(ctx, f, path, root)
}

func renderAdd(repo config.Repo, report addcontroller.Report) string {
	var b strings.Builder

	fmt.Fprintf(&b, "added %s\n", repo.Name)

	if report.Cloned {
		fmt.Fprintf(&b, "  cloned %s\n", address.Remote(repo.URL))
	} else {
		fmt.Fprintf(&b, "  kept the clone that was already there\n")
	}

	fmt.Fprintf(&b, "%s%s\n", renderPlaces(report.Copies, report.Edit), report.Edit.Now)

	return b.String()
}

func renderPlaces(copies copiescontroller.Copies, edit speccontroller.Edit) string {
	return fmt.Sprintf("  edited %s:%d\n  edited %s:%d\n", copies.Source, edit.Line, copies.RootCopy, edit.Line)
}

func renderChange(title string, copies copiescontroller.Copies, edit speccontroller.Edit) string {
	return fmt.Sprintf("%s\n%s  was %s\n  now %s\n",
		title, renderPlaces(copies, edit), strings.TrimSpace(edit.Was), strings.TrimSpace(edit.Now))
}

func (d *Driver) runBump(
	ctx context.Context,
	f config.Factory,
	path, root string,
	rest []string,
) error {
	if len(rest) != 2 {
		return fmt.Errorf("bump takes a dependency and a version: %w", ErrUsage)
	}

	copies, err := d.copies.Read(f, path, root)
	if err != nil {
		return fmt.Errorf("bumping %q: %w", rest[0], err)
	}

	next, edit, err := speccontroller.Bump(copies.Content, rest[0], rest[1])
	if err != nil {
		if declared := speccontroller.Dependencies(f); len(declared) > 0 {
			return fmt.Errorf("%w\n  the factory declares: %s", err, strings.Join(declared, ", "))
		}

		return err
	}

	if err := d.copies.Write(copies, next); err != nil {
		return fmt.Errorf("bumping %q: %w", rest[0], err)
	}

	if err := d.write(renderChange("bumped "+rest[0], copies, edit)); err != nil {
		return err
	}

	updated, err := config.Parse(next)
	if err != nil {
		return err
	}

	if err := d.runSync(ctx, updated, path, root); err != nil {
		return err
	}

	return d.runLock(ctx, updated, root)
}

func (d *Driver) runCheckout(
	ctx context.Context,
	f config.Factory,
	path, root string,
	rest []string,
) error {
	if len(rest) != 1 {
		return fmt.Errorf("checkout takes one revision id: %w", ErrUsage)
	}

	result, err := d.revise.Checkout(ctx, f, root, rest[0])
	if err != nil {
		return err
	}

	if err := d.write(renderCheckout(result)); err != nil {
		return err
	}

	if slices.Contains(result.Copies, DefaultPath) {
		if f, err = d.reread(f, path); err != nil {
			return err
		}
	}

	if err := d.runSync(ctx, f, path, root); err != nil {
		return err
	}

	locks, err := d.revise.RestoreLocks(ctx, f, root, result.Revision)
	if err != nil {
		return err
	}

	for _, lock := range locks {
		if err := d.write(fmt.Sprintf("restored lock %s\n", lock)); err != nil {
			return err
		}
	}

	return nil
}

func (d *Driver) reread(before config.Factory, path string) (config.Factory, error) {
	raw, err := d.fs.ReadFile(path)
	if err != nil {
		return config.Factory{}, err
	}

	f, err := config.Parse(raw)
	if err != nil {
		return config.Factory{}, fmt.Errorf("reading %s: %w", path, err)
	}

	atItsHead := before.Register != nil && before.Register.Revision == ""
	if atItsHead && f.Register != nil {
		f.Register.Revision = ""
	}

	return f, nil
}

func parseFlags(fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("parsing flags: %w: %w", err, ErrUsage)
	}

	return nil
}

func (d *Driver) load(
	verb string,
	args []string,
) (config.Factory, string, string, []string, error) {
	fs := flag.NewFlagSet(verb, flag.ContinueOnError)
	fs.SetOutput(d.out)

	path := fs.String("config", DefaultPath, "path to the factory file")
	root := fs.String("root", "", "directory holding the repos, defaults to the factory file's parent")
	offline := fs.Bool("offline", false,
		"do not fail when a command that needs the network could not run")
	registerHead := fs.Bool("register-head", false,
		"resolve from the register checkout as it stands, ignoring the pinned revision")
	prune := fs.Bool("prune-pins", false,
		"delete the soft pins the resolver names dead, then sync again")
	toolingFrom := fs.String("tooling-from", "",
		"consume a distribution (a directory or an http(s) base URL) into the store and link .forge/bin; FORGE_DIST_MIRROR is the environment form")

	if err := parseFlags(fs, args); err != nil {
		return config.Factory{}, "", "", nil, err
	}

	d.offline = *offline
	d.prune = *prune
	d.toolingFrom = *toolingFrom

	raw, err := d.fs.ReadFile(*path)
	if err != nil {
		return config.Factory{}, "", "", nil, err
	}

	f, err := config.Parse(raw)
	if err != nil {
		return config.Factory{}, "", "", nil, fmt.Errorf("reading %s: %w", *path, err)
	}

	if *registerHead && f.Register != nil {
		f.Register.Revision = ""
	}

	if *root == "" {
		abs, err := filepath.Abs(*path)
		if err != nil {
			return config.Factory{}, "", "", nil, fmt.Errorf("resolving %s: %w", *path, err)
		}

		*root = filepath.Dir(abs)
	} else {
		abs, err := filepath.Abs(*root)
		if err != nil {
			return config.Factory{}, "", "", nil, fmt.Errorf("resolving %s: %w", *root, err)
		}

		*root = abs
	}

	return f, *path, *root, fs.Args(), nil
}

func (d *Driver) write(s string) error {
	if _, err := io.WriteString(d.out, s); err != nil {
		return fmt.Errorf("writing report: %w", err)
	}

	return nil
}

func describe(f config.Factory) string {
	var b strings.Builder

	fmt.Fprintf(&b, "%s: %d repos, %d engines, %d languages\n",
		f.Name, len(f.Repos), len(f.Engines), len(f.Languages()))

	for _, l := range f.Languages() {
		uri, _ := f.EngineFor(l)
		fmt.Fprintf(&b, "  %s %s (%d dependencies)\n", l, uri, len(f.DependenciesFor(l)))
	}

	return b.String()
}

func renderSync(report synccontroller.Report) string {
	var b strings.Builder

	fmt.Fprintf(&b, "synced %s\n", report.Root)

	for _, note := range report.Notes {
		fmt.Fprintf(&b, "  note: %s\n", note)
	}

	for _, path := range report.Written {
		fmt.Fprintf(&b, "  wrote %s\n", relative(report.Root, path))
	}

	for _, path := range report.Ignored {
		fmt.Fprintf(&b, "  ignored in %s\n", relative(report.Root, path))
	}

	for _, what := range report.Locked {
		fmt.Fprintf(&b, "  ran %s\n", what)
	}

	for _, what := range report.Unlocked {
		fmt.Fprintf(&b, "  could not run %s, which a build will need\n", what)
	}

	return b.String()
}

func renderStatus(report statuscontroller.Report) string {
	var b strings.Builder

	fmt.Fprintf(&b, "factory %s\n", report.Root)

	if report.Offline {
		fmt.Fprintf(&b, "  freshness skipped (--offline): measuring it needs a fetch\n")
	}

	for _, repo := range report.Repos {
		fmt.Fprintf(&b, "  %s %s\n", repo.Name, describeRepo(repo))
	}

	for _, name := range report.Unknown {
		fmt.Fprintf(&b, "  %s is a repo the factory does not declare\n", name)
	}

	return b.String()
}

func describeRepo(repo statuscontroller.RepoStatus) string {
	switch {
	case !repo.Present:
		return "is missing"
	case !repo.Cloned:
		return "is a directory and not a git repo"
	}

	out := short(repo.Head)
	if repo.Dirty {
		out += " dirty"
	}

	switch repo.Freshness {
	case statuscontroller.Ahead:
		out += fmt.Sprintf(" (%d ahead of origin/main)", repo.Ahead)
	case statuscontroller.Behind:
		out += fmt.Sprintf(" (%d behind origin/main - pull it)", repo.Behind)
	case statuscontroller.Diverged:
		out += fmt.Sprintf(" (diverged: %d ahead, %d behind origin/main - rebase or push before building on it)",
			repo.Ahead, repo.Behind)
	}

	return out
}

func renderCheckout(result revisioncontroller.Result) string {
	var b strings.Builder

	fmt.Fprintf(&b, "revision %s\n", result.Revision)

	names := make([]string, 0, len(result.Repos))
	for name := range result.Repos {
		names = append(names, name)
	}

	sort.Strings(names)

	for _, name := range names {
		fmt.Fprintf(&b, "  %s %s\n", name, short(result.Repos[name]))
	}

	return b.String()
}

func relative(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return path
	}

	return rel
}

func short(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}

	return sha
}

func Usage() string {
	return `forge-factory - one factory file, every workspace file generated from it

Usage:
  forge-factory <command> [args...]

Workspace:
  clone                        Fetch every member the factory names, then sync
  add <name> <url> [language...]
                               Clone a repository, declare it in the root
                               forge-factory.yaml and in its source, then sync
  sync                         Regenerate every workspace file and manifest;
                               resolve versions; provision the toolchain
  take <file>                  Give a hand edited rendered file back to the
                               factory: copy it to <file>.bak, then sync
  status                       Members, versions, pins and freshness at a glance
  security-scan                Look for known security problems in the built
                               programs of every member
  validate                     Describe what the factory file declares

Versions:
  bump <eco>:<pkg> <version>   Move a verbatim-pinned version
  checkout <revision>          Pin the workspace to a proven revision

Run:
  run <target> [-- args...]    Materialise the target's context and run it
  bootstrap <factory-url>      Stand up a workspace from nothing

Cache:
  cache clean                  Remove the derived run cache; the next run rebuilds it

Common flags:
  --config <path>   The factory file (default forge-factory.yaml)
  --root <dir>      The workspace root (default the file's directory)
  --offline         Resolve without the network
  --register-head   Resolve from the register checkout as it stands
`
}
