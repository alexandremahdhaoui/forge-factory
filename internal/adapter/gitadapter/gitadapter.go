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

package gitadapter

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/execadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/util/address"
)

type Git interface {
	Init(ctx context.Context, dir string) error
	Clone(ctx context.Context, url, dir string) error
	IsRepo(ctx context.Context, dir string) (bool, error)
	OriginURL(ctx context.Context, dir string) (string, error)
	Add(ctx context.Context, dir, path string) error
	Commit(ctx context.Context, dir, message string) error
	HeadSHA(ctx context.Context, dir string) (string, error)
	RemoteSHA(ctx context.Context, url, ref string) (string, error)
	Dirty(ctx context.Context, dir string) (bool, error)
	Checkout(ctx context.Context, dir, sha string) error
	ChangedFiles(ctx context.Context, dir string) ([]string, error)
	StagedFiles(ctx context.Context, dir string) ([]string, error)
	AddedFiles(ctx context.Context, dir, sha string) ([]string, error)
	UntrackedFiles(ctx context.Context, dir, path string) ([]string, error)
	AnyCommitNames(ctx context.Context, dir, path string) (bool, error)
	AnyCommitHolds(ctx context.Context, dir, path, file string) (bool, error)
	HoldsCommit(ctx context.Context, dir, sha string) (bool, error)
	CommitOnNoBranch(ctx context.Context, dir string) (string, error)
	LatestTag(ctx context.Context, dir string) (string, error)
	Fetch(ctx context.Context, dir string) error
	WorktreeHash(ctx context.Context, dir string) (string, error)
	Show(ctx context.Context, dir, rev, path string) (string, bool, error)
	ResolveRev(ctx context.Context, dir, rev string) (string, error)
	WorktreeAdd(ctx context.Context, dir, sha, dest string) error
	WorktreePrune(ctx context.Context, dir string) error
	LsTree(ctx context.Context, dir, rev, path string) ([]string, error)
	AheadBehind(ctx context.Context, dir, ref string) (int, int, error)
}

type CLI struct {
	runner execadapter.Runner
}

var _ Git = (*CLI)(nil)

func New(runner execadapter.Runner) *CLI {
	return &CLI{runner: runner}
}

func (g *CLI) run(ctx context.Context, dir, what string, args ...string) (execadapter.Result, error) {
	return g.runWithRemotes(ctx, dir, what, nil, args...)
}

func (g *CLI) runWithRemotes(
	ctx context.Context,
	dir, what string,
	remotes []string,
	args ...string,
) (execadapter.Result, error) {
	res, err := g.runner.Run(ctx, dir, "git", args...)
	if err != nil {
		return res, fmt.Errorf("%s: %w", what, err)
	}

	if res.ExitCode != 0 {
		answer := strings.TrimSpace(res.Stderr)
		for _, remote := range remotes {
			answer = address.TextWithoutLogin(answer, remote)
		}

		return res, fmt.Errorf("%s: git exited %d: %s", what, res.ExitCode, answer)
	}

	return res, nil
}

func (g *CLI) remotesOf(ctx context.Context, dir string) ([]string, error) {
	const noRemote = 1

	what := "reading the remotes of " + dir

	res, err := g.runner.Run(ctx, dir, "git", "config", "--get-regexp", `^remote\..*\.(push)?url$`)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}

	if res.ExitCode > noRemote {
		return nil, fmt.Errorf("%s: git exited %d", what, res.ExitCode)
	}

	var remotes []string

	for line := range strings.Lines(res.Stdout) {
		_, remote, _ := strings.Cut(strings.TrimSpace(line), " ")
		remotes = append(remotes, remote)
	}

	return remotes, nil
}

func (g *CLI) Init(ctx context.Context, dir string) error {
	_, err := g.run(ctx, dir, "initialising "+dir, "init", "-b", "main")

	return err
}

func (g *CLI) Clone(ctx context.Context, url, dir string) error {
	_, err := g.runWithRemotes(ctx, "", "cloning "+address.WithoutLogin(url), []string{url}, "clone", url, dir)

	return err
}

func (g *CLI) IsRepo(ctx context.Context, dir string) (bool, error) {
	res, err := g.runner.Run(ctx, dir, "git", "rev-parse", "--git-dir")
	if err != nil {
		return false, fmt.Errorf("inspecting %s: %w", dir, err)
	}

	return res.ExitCode == 0, nil
}

func (g *CLI) OriginURL(ctx context.Context, dir string) (string, error) {
	res, err := g.run(ctx, dir, "reading the origin of "+dir, "config", "--default", "", "--get", "remote.origin.url")
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(res.Stdout), nil
}

func (g *CLI) Add(ctx context.Context, dir, path string) error {
	_, err := g.run(ctx, dir, "staging "+path, "add", path)

	return err
}

func (g *CLI) Commit(ctx context.Context, dir, message string) error {
	_, err := g.run(ctx, dir, "committing in "+dir, "commit", "-m", message)

	return err
}

func (g *CLI) HeadSHA(ctx context.Context, dir string) (string, error) {
	res, err := g.run(ctx, dir, "reading HEAD of "+dir, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(res.Stdout), nil
}

func (g *CLI) RemoteSHA(ctx context.Context, url, ref string) (string, error) {
	if ref == "" {
		ref = "main"
	}

	what := "reading " + ref + " of " + address.WithoutLogin(url)

	res, err := g.runWithRemotes(ctx, "", what, []string{url}, "ls-remote", url, "refs/heads/"+ref)
	if err != nil {
		return "", err
	}

	fields := strings.Fields(res.Stdout)
	if len(fields) == 0 {
		return "", fmt.Errorf("%s: no such ref", what)
	}

	return fields[0], nil
}

func (g *CLI) WorktreeHash(ctx context.Context, dir string) (string, error) {
	status, err := g.run(ctx, dir, "reading status of "+dir, "status", "--porcelain")
	if err != nil {
		return "", err
	}

	if strings.TrimSpace(status.Stdout) == "" {
		return "", nil
	}

	diff, err := g.run(ctx, dir, "reading uncommitted changes in "+dir, "diff", "HEAD")
	if err != nil {
		return "", err
	}

	sum := sha256.Sum256([]byte(status.Stdout + "\n" + diff.Stdout))

	return hex.EncodeToString(sum[:])[:12], nil
}

func (g *CLI) Dirty(ctx context.Context, dir string) (bool, error) {
	res, err := g.run(ctx, dir, "reading status of "+dir, "status", "--porcelain")
	if err != nil {
		return false, err
	}

	return strings.TrimSpace(res.Stdout) != "", nil
}

func (g *CLI) Checkout(ctx context.Context, dir, sha string) error {
	dirty, err := g.Dirty(ctx, dir)
	if err != nil {
		return err
	}

	if dirty {
		return fmt.Errorf("checking out %s in %s: the worktree has uncommitted changes", sha, dir)
	}

	_, err = g.run(ctx, dir, "checking out "+sha, "checkout", "--no-overwrite-ignore", "--detach", sha)

	return err
}

func (g *CLI) ChangedFiles(ctx context.Context, dir string) ([]string, error) {
	status, err := g.run(ctx, dir, "reading status of "+dir,
		"status", "--porcelain", "-z", "--untracked-files=all", "--no-renames")
	if err != nil {
		return nil, err
	}

	const widthOfTheMark = len("?? ")

	var files []string

	for line := range strings.SplitSeq(status.Stdout, "\x00") {
		if len(line) > widthOfTheMark {
			files = append(files, line[widthOfTheMark:])
		}
	}

	return files, nil
}

func (g *CLI) StagedFiles(ctx context.Context, dir string) ([]string, error) {
	return g.names(ctx, dir, "reading the index of "+dir, "diff", "--cached", "--name-only", "-z", "--no-renames")
}

func (g *CLI) AddedFiles(ctx context.Context, dir, sha string) ([]string, error) {
	return g.names(ctx, dir, "comparing "+dir+" with "+sha,
		"diff", "--name-only", "-z", "--no-renames", "--diff-filter=A", "HEAD", sha)
}

func (g *CLI) UntrackedFiles(ctx context.Context, dir, path string) ([]string, error) {
	return g.names(ctx, dir, "listing the untracked files of "+path,
		"--literal-pathspecs", "ls-files", "--others", "-z", "--", path)
}

func (g *CLI) AnyCommitNames(ctx context.Context, dir, path string) (bool, error) {
	commit, err := g.run(ctx, dir, "looking for a commit of "+dir+" with "+path,
		"log", "--all", "--max-count=1", "--format=%H", "--", path)
	if err != nil {
		return false, err
	}

	return strings.TrimSpace(commit.Stdout) != "", nil
}

func (g *CLI) names(ctx context.Context, dir, what string, args ...string) ([]string, error) {
	res, err := g.run(ctx, dir, what, args...)
	if err != nil {
		return nil, err
	}

	return strings.FieldsFunc(res.Stdout, func(r rune) bool { return r == 0 }), nil
}

func (g *CLI) AnyCommitHolds(ctx context.Context, dir, path, file string) (bool, error) {
	absolute, err := filepath.Abs(file)
	if err != nil {
		return false, fmt.Errorf("resolving %s: %w", file, err)
	}

	digest, err := g.run(ctx, dir, "reading the digest of "+file, "hash-object", "--no-filters", absolute)
	if err != nil {
		return false, err
	}

	commit, err := g.run(ctx, dir, "looking for a commit of "+dir+" that holds "+file,
		"log", "--all", "--max-count=1", "--format=%H", "--find-object="+strings.TrimSpace(digest.Stdout), "--", path)
	if err != nil {
		return false, err
	}

	return strings.TrimSpace(commit.Stdout) != "", nil
}

func (g *CLI) HoldsCommit(ctx context.Context, dir, sha string) (bool, error) {
	res, err := g.runner.Run(ctx, dir, "git", "cat-file", "-e", sha+"^{commit}")
	if err != nil {
		return false, fmt.Errorf("looking for the commit %s in %s: %w", sha, dir, err)
	}

	return res.ExitCode == 0, nil
}

func (g *CLI) CommitOnNoBranch(ctx context.Context, dir string) (string, error) {
	holders, err := g.run(ctx, dir, "looking for a branch that holds the commit of "+dir,
		"for-each-ref", "--count=1", "--contains", "HEAD", "refs/heads", "refs/remotes", "refs/tags")
	if err != nil || strings.TrimSpace(holders.Stdout) != "" {
		return "", err
	}

	return g.HeadSHA(ctx, dir)
}

func (g *CLI) Fetch(ctx context.Context, dir string) error {
	remotes, err := g.remotesOf(ctx, dir)
	if err != nil {
		return fmt.Errorf("fetching: %w", err)
	}

	_, err = g.runWithRemotes(ctx, dir, "fetching", remotes, "fetch", "--all", "--tags", "--quiet")

	return err
}

func (g *CLI) Show(ctx context.Context, dir, rev, path string) (string, bool, error) {
	res, err := g.runner.Run(ctx, dir, "git", "show", rev+":"+path)
	if err != nil {
		return "", false, fmt.Errorf("reading %s at %s: %w", path, rev, err)
	}

	if res.ExitCode != 0 {
		stderr := strings.ToLower(res.Stderr)
		if strings.Contains(stderr, "does not exist") ||
			strings.Contains(stderr, "exists on disk, but not in") ||
			strings.Contains(stderr, "invalid object name 'head'") {
			return "", false, nil
		}

		return "", false, fmt.Errorf("reading %s at %s: git exited %d: %s",
			path, rev, res.ExitCode, strings.TrimSpace(res.Stderr))
	}

	return res.Stdout, true, nil
}

func (g *CLI) LsTree(ctx context.Context, dir, rev, path string) ([]string, error) {
	res, err := g.runner.Run(ctx, dir, "git", "ls-tree", "--name-only", rev, path+"/")
	if err != nil {
		return nil, fmt.Errorf("listing %s at %s: %w", path, rev, err)
	}

	if res.ExitCode != 0 {
		return nil, fmt.Errorf("listing %s at %s: git exited %d: %s",
			path, rev, res.ExitCode, strings.TrimSpace(res.Stderr))
	}

	var names []string

	for _, line := range strings.Split(res.Stdout, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		if i := strings.LastIndex(line, "/"); i >= 0 {
			line = line[i+1:]
		}

		names = append(names, line)
	}

	return names, nil
}

func (g *CLI) ResolveRev(ctx context.Context, dir, rev string) (string, error) {
	res, err := g.run(ctx, dir, "resolving "+rev, "rev-parse", rev+"^{commit}")
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(res.Stdout), nil
}

func (g *CLI) WorktreeAdd(ctx context.Context, dir, sha, dest string) error {
	_, err := g.run(ctx, dir, "adding worktree "+dest, "worktree", "add", "--detach", dest, sha)

	return err
}

func (g *CLI) WorktreePrune(ctx context.Context, dir string) error {
	_, err := g.run(ctx, dir, "pruning worktrees of "+dir, "worktree", "prune")

	return err
}

func (g *CLI) AheadBehind(ctx context.Context, dir, ref string) (int, int, error) {
	res, err := g.run(ctx, dir, "counting divergence",
		"rev-list", "--left-right", "--count", "HEAD..."+ref)
	if err != nil {
		return 0, 0, err
	}

	fields := strings.Fields(res.Stdout)
	if len(fields) != 2 {
		return 0, 0, fmt.Errorf("counting divergence against %s: unexpected output %q", ref, res.Stdout)
	}

	ahead, err := strconv.Atoi(fields[0])
	if err != nil {
		return 0, 0, fmt.Errorf("counting divergence against %s: %w", ref, err)
	}

	behind, err := strconv.Atoi(fields[1])
	if err != nil {
		return 0, 0, fmt.Errorf("counting divergence against %s: %w", ref, err)
	}

	return ahead, behind, nil
}

func (g *CLI) LatestTag(ctx context.Context, dir string) (string, error) {
	res, err := g.run(ctx, dir, "listing tags", "tag", "--sort=-v:refname")
	if err != nil {
		return "", err
	}

	for _, line := range strings.Split(res.Stdout, "\n") {
		if tag := strings.TrimSpace(line); tag != "" {
			return tag, nil
		}
	}

	return "", nil
}
