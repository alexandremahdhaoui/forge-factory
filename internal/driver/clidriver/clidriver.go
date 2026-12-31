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

	"github.com/alexandremahdhaoui/forge-factory/internal/controller/runcontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/workspacecontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/util/address"
	"github.com/alexandremahdhaoui/forge-factory/pkg/config"
)

var (
	ErrUsage = errors.New(
		"usage: forge-factory <clone|sync|lock|take|add|bump|checkout|status|security-scan|validate|run|bootstrap|cache> [args] " +
			"[--config path] [--root dir] [--offline] [--register-head]")

	errCacheVerb   = fmt.Errorf("cache takes one verb, clean: %w", ErrUsage)
	errScanOffline = fmt.Errorf("security-scan asks the public list of security problems, so it cannot run with --offline: %w", ErrUsage)
)

type Driver struct {
	out       io.Writer
	workspace workspacecontroller.Workspace
	exit      func(int)
}

func New(out io.Writer, workspace workspacecontroller.Workspace, exit func(int)) *Driver {
	return &Driver{out: out, workspace: workspace, exit: exit}
}

func (d *Driver) Run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return ErrUsage
	}

	switch args[0] {
	case "run":
		return d.runRun(ctx, args[1:])
	case "bootstrap":
		return d.runBootstrap(ctx, args[1:])
	case "cache":
		return d.runCache(ctx, args[1:])
	}

	input, words, err := d.read(args[0], args[1:])
	if err != nil {
		return err
	}

	switch args[0] {
	case "validate":
		return d.print(d.workspace.Validate(ctx, input))
	case "clone":
		return d.print(d.workspace.Clone(ctx, input))
	case "sync":
		return d.print(d.workspace.Sync(ctx, input))
	case "lock":
		return d.print(d.workspace.Lock(ctx, input))
	case "status":
		return d.print(d.workspace.Status(ctx, input))
	case "take":
		if len(words) != 1 {
			return fmt.Errorf("take names one rendered file: %w", ErrUsage)
		}

		return d.print(d.workspace.Take(ctx, input, words[0]))
	case "security-scan":
		if input.Offline {
			return errScanOffline
		}

		return d.print(d.workspace.SecurityScan(ctx, input))
	case "add":
		if len(words) < 2 {
			return fmt.Errorf("add takes a name, a url and any number of languages: %w", ErrUsage)
		}

		return d.print(d.workspace.Add(ctx, input, config.Repo{Name: words[0], URL: words[1], Languages: words[2:]}))
	case "bump":
		if len(words) != 2 {
			return fmt.Errorf("bump takes a dependency and a version: %w", ErrUsage)
		}

		return d.print(d.workspace.Bump(ctx, input, words[0], words[1]))
	case "checkout":
		if len(words) != 1 {
			return fmt.Errorf("checkout takes one revision id: %w", ErrUsage)
		}

		return d.print(d.workspace.Checkout(ctx, input, words[0]))
	default:
		return fmt.Errorf("unknown subcommand %q: %w", args[0], ErrUsage)
	}
}

func (d *Driver) print(text string, failure error) error {
	if _, err := io.WriteString(d.out, text); err != nil {
		return errors.Join(failure, fmt.Errorf("writing report: %w", err))
	}

	return failure
}

func (d *Driver) runCache(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] != "clean" {
		return errCacheVerb
	}

	fs := flag.NewFlagSet("cache", flag.ContinueOnError)
	fs.SetOutput(d.out)
	directory := fs.String("cache", "", "cache directory, defaults to the user cache")

	if err := parseFlags(fs, args[1:]); err != nil {
		return err
	}

	if len(fs.Args()) != 0 {
		return errCacheVerb
	}

	if *directory == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			return fmt.Errorf("finding the cache directory: %w", err)
		}

		*directory = filepath.Join(base, "forge-factory")
	}

	return d.print(d.workspace.CleanCache(ctx, *directory))
}

func (d *Driver) runRun(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(d.out)
	factory := fs.String("factory", "", "resolve through this factory url[@rev], overriding everything")
	force := fs.Bool("force", false, "refresh the run cache")
	quiet := fs.Bool("quiet", false, "silence the progress lines")
	cache := fs.String("cache", "", "cache directory, defaults to the user cache")

	if err := parseFlags(fs, args); err != nil {
		return err
	}

	request := runcontroller.Request{Factory: address.Remote(*factory), Force: *force, Quiet: *quiet, CacheDir: *cache}

	words := fs.Args()
	if at := slices.Index(words, "--"); at >= 0 {
		words, request.Args = words[:at], words[at+1:]
	}

	switch len(words) {
	case 1:
		request.Target = words[0]
	case 2:
		request.Target, request.Name = words[0], words[1]
	default:
		return fmt.Errorf("run takes a target and an optional runnable name: %w", ErrUsage)
	}

	directory, err := os.Getwd()
	if err != nil {
		return err
	}

	request.WorkDir = directory

	code, err := d.workspace.Run(ctx, request)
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

	words := fs.Args()
	if len(words) < 1 || len(words) > 2 {
		return fmt.Errorf("bootstrap takes a factory url[@rev] and an optional directory: %w", ErrUsage)
	}

	directory := "."
	if len(words) == 2 {
		directory = words[1]
	}

	return d.print(d.workspace.Bootstrap(ctx, workspacecontroller.Input{ToolingFrom: os.Getenv("FORGE_DIST_MIRROR")},
		runcontroller.BootstrapRequest{Factory: address.Remote(words[0]), Dir: directory, Quiet: *quiet, CacheDir: *cache}))
}

func parseFlags(fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("parsing flags: %w: %w", err, ErrUsage)
	}

	return nil
}

func (d *Driver) read(command string, args []string) (workspacecontroller.Input, []string, error) {
	var input workspacecontroller.Input

	fs := flag.NewFlagSet(command, flag.ContinueOnError)
	fs.SetOutput(d.out)
	fs.StringVar(&input.Config, "config", workspacecontroller.FactoryFile, "path to the factory file")
	fs.StringVar(&input.Root, "root", "", "directory holding the repos, defaults to the factory file's parent")
	fs.BoolVar(&input.Offline, "offline", false,
		"do not fail when a command that needs the network could not run")
	fs.BoolVar(&input.RegisterHead, "register-head", false,
		"resolve from the register checkout as it stands, ignoring the pinned revision")
	fs.BoolVar(&input.PrunePins, "prune-pins", false,
		"delete the soft pins the resolver names dead, then sync again")
	fs.StringVar(&input.ToolingFrom, "tooling-from", "",
		"consume a distribution (a directory or an http(s) base URL) into the store and link .forge/bin; FORGE_DIST_MIRROR is the environment form")

	if err := parseFlags(fs, args); err != nil {
		return workspacecontroller.Input{}, nil, err
	}

	if input.ToolingFrom == "" {
		input.ToolingFrom = os.Getenv("FORGE_DIST_MIRROR")
	}

	return input, fs.Args(), nil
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
