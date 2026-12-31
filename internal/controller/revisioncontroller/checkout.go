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

package revisioncontroller

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/alexandremahdhaoui/forge-factory/internal/controller/synccontroller"
	"github.com/alexandremahdhaoui/forge-factory/pkg/config"
)

const sourceDirectory = "workspace"

var (
	ErrWorkOfAPerson = errors.New("checkout would lose the work of a person")
	ErrNoCommit      = errors.New("checkout does not find the revision")
	ErrNoSource      = errors.New("the revision is older than a file at the root")
)

var filesAtTheRoot = []string{"forge-ci.yaml", "forge-factory.yaml"}

type copyAtTheRoot struct {
	name    string
	content string
}

type rootFiles struct {
	copies        []copyAtTheRoot
	ofAPerson     []string
	withoutSource []string
}

func (c *Controller) Checkout(ctx context.Context, f config.Factory, root, id string) (Result, error) {
	rev, err := c.Get(ctx, f, id)
	if err != nil {
		return Result{}, err
	}

	result := Result{Revision: rev.ID, Repos: map[string]string{}}

	for _, repo := range f.Repos {
		sha, named := rev.Repos[repo.Name]
		if !named {
			continue
		}

		isRepo, err := c.git.IsRepo(ctx, filepath.Join(root, repo.Name))
		if err != nil {
			return Result{}, err
		}

		if !isRepo {
			return Result{}, fmt.Errorf("%w: %s", ErrMissing, repo.Name)
		}

		result.Repos[repo.Name] = sha
	}

	recorded, err := c.recordedFiles(root)
	if err != nil {
		return Result{}, err
	}

	copies, err := c.refuseTheWorkOfAPerson(ctx, root, recorded, result.Repos)
	if err != nil {
		return Result{}, err
	}

	for _, member := range slices.Sorted(maps.Keys(result.Repos)) {
		if err := c.putBackTheContentOfGit(ctx, root, member, recorded); err != nil {
			return Result{}, err
		}

		if err := c.git.Checkout(ctx, filepath.Join(root, member), result.Repos[member]); err != nil {
			return Result{}, err
		}
	}

	result.Copies, err = c.writeTheCopies(root, copies)

	return result, err
}

func (c *Controller) recordedFiles(root string) (synccontroller.Record, error) {
	recorded, err := synccontroller.ReadRecord(c.fs, root)
	if err != nil {
		return nil, err
	}

	locks, err := synccontroller.ReadLocks(c.fs, root)
	if err != nil {
		return nil, err
	}

	maps.Copy(recorded, locks)

	return recorded, nil
}

func (c *Controller) refuseTheWorkOfAPerson(
	ctx context.Context, root string, recorded synccontroller.Record, members map[string]string,
) ([]copyAtTheRoot, error) {
	var files []string

	for _, file := range slices.Sorted(maps.Keys(recorded)) {
		holder, _, inMember := strings.Cut(file, "/")
		if _, changes := members[holder]; inMember && !changes {
			continue
		}

		known, err := synccontroller.OriginIsKnown(ctx, c.fs, c.git, root, file, recorded[file])
		if err != nil {
			return nil, err
		}

		if !known {
			files = append(files, file)
		}
	}

	var staged, commits, lost []string

	for _, member := range slices.Sorted(maps.Keys(members)) {
		dir := filepath.Join(root, member)

		changed, err := c.git.ChangedFiles(ctx, dir)
		if err != nil {
			return nil, err
		}

		for _, file := range changed {
			if _, isGenerated := recorded[member+"/"+file]; !isGenerated {
				files = append(files, member+"/"+file)
			}
		}

		inTheIndex, err := c.git.StagedFiles(ctx, dir)
		if err != nil {
			return nil, err
		}

		for _, file := range inTheIndex {
			if _, isGenerated := recorded[member+"/"+file]; isGenerated {
				staged = append(staged, member+"/"+file)
			}
		}

		commit, err := c.git.CommitOnNoBranch(ctx, dir)
		if err != nil {
			return nil, err
		}

		if commit != "" {
			commits = append(commits, member+" "+commit)
		}

		held, err := c.git.HoldsCommit(ctx, dir, members[member])
		if err != nil {
			return nil, err
		}

		if !held {
			lost = append(lost, member+" "+members[member])

			continue
		}

		inTheWay, err := c.filesInTheWay(ctx, root, member, members[member], recorded)
		if err != nil {
			return nil, err
		}

		files = append(files, inTheWay...)
	}

	var atTheRoot rootFiles

	if len(lost) == 0 {
		var err error
		if atTheRoot, err = c.compareTheRoot(ctx, root, members); err != nil {
			return nil, err
		}
	}

	files = append(files, atTheRoot.ofAPerson...)
	slices.Sort(files)

	return atTheRoot.copies, errors.Join(
		refusal(ErrWorkOfAPerson, "these files hold uncommitted changes that forge-factory did not write", slices.Compact(files),
			"commit each file, move it out of the member, or put the content of git back"),
		refusal(ErrNoSource, "no member of the revision holds the source of these files in its directory "+sourceDirectory, atTheRoot.withoutSource,
			"take a newer revision"),
		refusal(ErrWorkOfAPerson, "somebody staged these files, and no commit holds them", staged,
			"commit each file, or run in its member: git restore --staged <file>"),
		refusal(ErrWorkOfAPerson, "no branch holds these commits", commits,
			"run in each of these members: git switch -c <name of a new branch>"),
		refusal(ErrNoCommit, "git does not hold these commits of the revision", lost,
			"run in each of these members: git fetch origin"),
	)
}

func (c *Controller) filesInTheWay(
	ctx context.Context, root, member, sha string, recorded synccontroller.Record,
) ([]string, error) {
	added, err := c.git.AddedFiles(ctx, filepath.Join(root, member), sha)
	if err != nil {
		return nil, err
	}

	var inTheWay []string

	for _, file := range added {
		found, isDirectory, err := c.whatStandsAt(root, member, file)
		if err != nil {
			return nil, fmt.Errorf("comparing %s/%s with the revision: %w", member, file, err)
		}

		if found == "" {
			continue
		}

		untracked, err := c.untrackedAt(ctx, filepath.Join(root, member), found, isDirectory)
		if err != nil {
			return nil, fmt.Errorf("comparing %s/%s with the revision: %w", member, found, err)
		}

		for _, name := range untracked {
			if _, isGenerated := recorded[member+"/"+name]; !isGenerated {
				inTheWay = append(inTheWay, member+"/"+name)
			}
		}
	}

	return inTheWay, nil
}

func (c *Controller) untrackedAt(ctx context.Context, dir, path string, isDirectory bool) ([]string, error) {
	if isDirectory {
		return c.git.UntrackedFiles(ctx, dir, path)
	}

	_, inGit, err := c.git.Show(ctx, dir, "HEAD", path)
	if err != nil || inGit {
		return nil, err
	}

	return []string{path}, nil
}

func (c *Controller) whatStandsAt(root, member, file string) (path string, isDirectory bool, err error) {
	for part := range strings.SplitSeq(file, "/") {
		path = strings.TrimPrefix(path+"/"+part, "/")
		target := filepath.Join(root, member, filepath.FromSlash(path))

		isLink, err := c.fs.IsLink(target)
		if err != nil || isLink {
			return path, false, err
		}

		exists, err := c.fs.Exists(target)
		if err != nil || !exists {
			return "", false, err
		}

		isDirectory, err = c.fs.IsDir(target)
		if err != nil || !isDirectory {
			return path, false, err
		}
	}

	return path, true, nil
}

func refusal(kind error, what string, names []string, wayOut string) error {
	if len(names) == 0 {
		return nil
	}

	return fmt.Errorf("%w, so no member moved. %s:\n  %s\n%s", kind, what, strings.Join(names, "\n  "), wayOut)
}

func (c *Controller) compareTheRoot(ctx context.Context, root string, members map[string]string) (rootFiles, error) {
	var compared rootFiles

	for _, name := range filesAtTheRoot {
		exists, err := c.fs.Exists(filepath.Join(root, name))
		if err != nil {
			return rootFiles{}, fmt.Errorf("comparing %s with git: %w", name, err)
		}

		if !exists {
			continue
		}

		source, err := c.findTheSource(ctx, root, name, members)
		if err != nil {
			return rootFiles{}, fmt.Errorf("comparing %s with git: %w", name, err)
		}

		switch {
		case !source.everExisted:
		case !source.holdsTheDisk:
			compared.ofAPerson = append(compared.ofAPerson, name)
		case !source.inTheRevision:
			compared.withoutSource = append(compared.withoutSource, name)
		default:
			compared.copies = append(compared.copies, copyAtTheRoot{name: name, content: source.content})
		}
	}

	return compared, nil
}

type sourceOfACopy struct {
	content       string
	inTheRevision bool
	everExisted   bool
	holdsTheDisk  bool
}

func (c *Controller) findTheSource(
	ctx context.Context, root, name string, members map[string]string,
) (sourceOfACopy, error) {
	var source sourceOfACopy

	onDisk, err := c.fs.ReadFile(filepath.Join(root, name))
	if err != nil {
		return source, err
	}

	path := sourceDirectory + "/" + name

	for _, member := range slices.Sorted(maps.Keys(members)) {
		dir := filepath.Join(root, member)

		named, err := c.git.AnyCommitNames(ctx, dir, path)
		if err != nil {
			return source, err
		}

		if !named {
			continue
		}

		source.everExisted = true

		if !source.inTheRevision {
			if source.content, source.inTheRevision, err = c.git.Show(ctx, dir, members[member], path); err != nil {
				return source, err
			}
		}

		atHead, inGit, err := c.git.Show(ctx, dir, "HEAD", path)
		if err != nil {
			return source, err
		}

		held := inGit && atHead == string(onDisk)
		if !held {
			if held, err = c.git.AnyCommitHolds(ctx, dir, path, filepath.Join(root, name)); err != nil {
				return source, err
			}
		}

		source.holdsTheDisk = source.holdsTheDisk || held
	}

	return source, nil
}

func (c *Controller) writeTheCopies(root string, copies []copyAtTheRoot) ([]string, error) {
	var written []string

	for _, one := range copies {
		if err := c.fs.WriteFile(filepath.Join(root, one.name), []byte(one.content)); err != nil {
			return nil, fmt.Errorf("copying %s of the revision to the root: %w", one.name, err)
		}

		written = append(written, one.name)
	}

	return written, nil
}

func (c *Controller) putBackTheContentOfGit(
	ctx context.Context, root, member string, recorded synccontroller.Record,
) error {
	for _, path := range slices.Sorted(maps.Keys(recorded)) {
		file, inMember := strings.CutPrefix(path, member+"/")
		if !inMember {
			continue
		}

		target := filepath.Join(root, filepath.FromSlash(path))

		committed, inGit, err := c.git.Show(ctx, filepath.Join(root, member), "HEAD", file)
		if err != nil {
			return fmt.Errorf("putting back %s: %w", path, err)
		}

		if !inGit {
			err = c.fs.Remove(target)
		} else if err = c.fs.MkdirAll(filepath.Dir(target)); err == nil {
			err = c.fs.WriteFile(target, []byte(committed))
		}

		if err != nil {
			return fmt.Errorf("putting back %s: %w", path, err)
		}
	}

	return nil
}
