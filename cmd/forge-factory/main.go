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

package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/distadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/engineadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/execadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/fsadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/gitadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/lockadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/repoadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/vulnadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/addcontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/clonecontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/copiescontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/resolvecontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/revisioncontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/runcontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/runtimecontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/scancontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/statuscontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/synccontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/toolingcontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/workspacecontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/driver/clidriver"
	"github.com/alexandremahdhaoui/forge-factory/internal/util/address"
	"github.com/alexandremahdhaoui/forge/pkg/engineregistry"
	"github.com/alexandremahdhaoui/forge/pkg/engineversion"
)

var version = "dev"

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		if errors.Is(err, clidriver.ErrUsage) {
			fmt.Fprint(os.Stderr, clidriver.Usage())
			os.Exit(2)
		}

		_, _ = fmt.Fprintf(address.Printer{To: os.Stderr}, "forge-factory: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if wd, err := os.Getwd(); err == nil {
		ensureWorkspaceBin(wd)
	}

	fs := fsadapter.New()
	git := gitadapter.New(execadapter.New())
	caller := engineadapter.NewMCPCaller(engineversion.GetEffectiveVersion(version), os.Stderr)

	resolver := resolvecontroller.New(fs, git, time.Now,
		resolvecontroller.WithReachability(resolvecontroller.RunVulncheckEngine))
	sync := synccontroller.New(caller, fs, repoadapter.New(fs), execadapter.New(), git, resolver)

	clone := clonecontroller.New(fs, git)
	copies := copiescontroller.New(fs)

	workspace := workspacecontroller.New(workspacecontroller.Parts{
		Files:    fs,
		Clone:    clone,
		Add:      addcontroller.New(clone, copies),
		Copies:   copies,
		Sync:     sync,
		Revise:   revisioncontroller.New(caller, fs, git),
		State:    statuscontroller.New(fs, git),
		Run:      runcontroller.New(fs, git, execadapter.New(), sync, lockadapter.New(), address.Printer{To: os.Stderr}),
		Tooling:  toolingcontroller.New(fs, execadapter.New(), lockadapter.New(), engineregistry.PublicKeys),
		Runtimes: runtimecontroller.New(caller, fs, lockadapter.New()),
		Scan: scancontroller.New(fs, vulnadapter.New(execadapter.New(), time.Sleep, log.Printf), resolver, time.Now,
			runtime.GOOS+"/"+runtime.GOARCH),
		Distribution: func(from string) toolingcontroller.Fetcher { return distadapter.New(from) },
	})

	return clidriver.New(address.Printer{To: os.Stdout}, workspace, os.Exit).Run(ctx, args)
}

func ensureWorkspaceBin(wd string) {
	dir := wd

	for {
		factory := filepath.Join(dir, "forge-factory.yaml")
		bin := filepath.Join(dir, ".forge", "bin")

		if info, err := os.Stat(factory); err == nil && !info.IsDir() {
			if binInfo, err := os.Stat(bin); err == nil && binInfo.IsDir() {
				current := os.Getenv("PATH")

				for _, entry := range filepath.SplitList(current) {
					if entry == bin {
						return
					}
				}

				_ = os.Setenv("PATH", bin+string(os.PathListSeparator)+current)

				return
			}
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			return
		}

		dir = parent
	}
}
