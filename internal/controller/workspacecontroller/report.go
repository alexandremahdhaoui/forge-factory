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
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/alexandremahdhaoui/forge-factory/internal/controller/addcontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/clonecontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/copiescontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/revisioncontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/runtimecontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/speccontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/statuscontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/synccontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/toolingcontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/util/address"
	"github.com/alexandremahdhaoui/forge-factory/pkg/config"
)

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

func renderTake(report synccontroller.TakeReport) string {
	return fmt.Sprintf("took %s\n  the file on disk is kept at %s\n", report.Path, report.Backup)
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
	return "toolchain binaries\n" + renderInstalled(report.Installed, report.Reused)
}

func renderTooling(report toolingcontroller.Report) string {
	text := fmt.Sprintf("tooling %s (%s)\n", report.Revision, report.Platform) + renderInstalled(report.Installed, report.Reused)
	if report.BinDir != "" {
		text += fmt.Sprintf("  linked %s\n", report.BinDir)
	}

	return text
}

func renderInstalled(installed, reused []string) string {
	var b strings.Builder

	for _, name := range installed {
		fmt.Fprintf(&b, "  installed %s\n", name)
	}

	for _, name := range reused {
		fmt.Fprintf(&b, "  reused %s\n", name)
	}

	return b.String()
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

	for _, name := range slices.Sorted(maps.Keys(result.Repos)) {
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
