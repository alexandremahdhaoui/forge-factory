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

package synccontroller

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/fsadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/gitadapter"
	"github.com/alexandremahdhaoui/forge-factory/pkg/config"
)

var ErrNoRecordedDigest = errors.New("a file differs from its render, and nothing says who wrote it")

type origin struct {
	known     bool
	gitSHA256 string
}

func MembersThatABuildReads(f config.Factory) []string {
	var state string

	if f.State != nil {
		path, _ := f.State.Spec["path"].(string)
		state = filepath.Clean(path)
	}

	members := map[string]bool{}

	for _, repo := range f.Repos {
		if repo.Name != state {
			members[repo.Name] = true
		}
	}

	return sortedKeys(members)
}

func ReadLocks(fs fsadapter.FS, root string) (Record, error) {
	target := filepath.Join(root, filepath.FromSlash(LockManifestPath))

	exists, err := fs.Exists(target)
	if err != nil {
		return nil, fmt.Errorf("reading the lock record at %s: %w", target, err)
	}

	if !exists {
		return Record{}, nil
	}

	raw, err := fs.ReadFile(target)
	if err != nil {
		return nil, fmt.Errorf("reading the lock record at %s: %w", target, err)
	}

	var manifest lockManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return nil, fmt.Errorf("reading the lock record at %s: %w", target, err)
	}

	locks := make(Record, len(manifest.Locks))
	for _, lock := range manifest.Locks {
		locks[lock.Path] = lock
	}

	return locks, nil
}

func OriginIsKnown(
	ctx context.Context, fs fsadapter.FS, git gitadapter.Git, root, rel string, recorded RenderedFile,
) (bool, error) {
	found, err := originIn(ctx, fs, git, root, rel, recorded)

	return found.known, err
}

func originIn(
	ctx context.Context, fs fsadapter.FS, git gitadapter.Git, root, rel string, recorded RenderedFile,
) (origin, error) {
	committed, err := DigestInGit(ctx, git, root, rel)
	if err != nil {
		return origin{}, err
	}

	content, exists, err := beforeRendering(fs, filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return origin{}, err
	}

	onDisk := Digest(content)
	isTheContentOfGit := committed != "" && onDisk == committed
	isTheLastContentOfTheFactory := onDisk == recorded.SHA256 && committed == recorded.GitSHA256

	return origin{
		known:     !exists || isTheContentOfGit || isTheLastContentOfTheFactory,
		gitSHA256: committed,
	}, nil
}

func (c *Controller) originOf(ctx context.Context, root, path string, recorded RenderedFile) (origin, error) {
	return originIn(ctx, c.fs, c.git, root, relative(root, path), recorded)
}

func (c *Controller) originOfARender(ctx context.Context, root, path string) (origin, error) {
	committed, err := DigestInGit(ctx, c.git, root, relative(root, path))

	return origin{known: true, gitSHA256: committed}, err
}

func DigestInGit(ctx context.Context, git gitadapter.Git, root, rel string) (string, error) {
	member, file, inMember := strings.Cut(rel, "/")
	if !inMember {
		return "", nil
	}

	content, inGit, err := git.Show(ctx, filepath.Join(root, member), "HEAD", file)
	if err != nil {
		return "", fmt.Errorf("comparing %s with git: %w", rel, err)
	}

	if !inGit {
		return "", nil
	}

	return Digest([]byte(content)), nil
}

func (c *Controller) mayHoldAChangeOfAPerson(ctx context.Context, root, path string, render []byte, recorded RenderedFile) (bool, error) {
	if recorded.SHA256 != "" {
		return false, nil
	}

	existing, found, err := beforeRendering(c.fs, path)
	if err != nil || !found || bytes.Equal(existing, render) {
		return false, err
	}

	committed, err := DigestInGit(ctx, c.git, root, relative(root, path))
	if err != nil || Digest(existing) == committed {
		return false, err
	}

	saved, err := c.hasBackup(path, existing)

	return !saved, err
}

func (c *Controller) refuseUnrecorded(root string, paths []string) error {
	if len(paths) == 0 {
		return nil
	}

	names, command, err := MoveToBackups(c.fs, root, paths)
	if err != nil {
		return err
	}

	return fmt.Errorf(
		"%w: %s\n"+
			"The record %s holds no digest of each file above, so forge-factory does not know whether a person changed the file or whether the file is only an older render. Each file above stays as it is.\n"+
			"Two ways forward.\n"+
			"  Keep a change of a person. Move it into the factory repo, under workspace/, then take the render.\n"+
			"  Take the render, and keep each file on disk as a backup. In the directory %s run: %sforge-factory sync",
		ErrNoRecordedDigest, names, GeneratedManifestPath, root, command)
}

func MoveToBackups(fs fsadapter.FS, root string, paths []string) (names, command string, err error) {
	var relatives []string

	for _, path := range slices.Compact(slices.Sorted(slices.Values(paths))) {
		backup, err := freeBackup(fs, path)
		if err != nil {
			return "", "", err
		}

		relatives = append(relatives, relative(root, path))
		command += fmt.Sprintf("mv %s %s && ", relative(root, path), relative(root, backup))
	}

	return strings.Join(relatives, ", "), command, nil
}

func (c *Controller) hasBackup(path string, content []byte) (bool, error) {
	for n := 1; ; n++ {
		backup, found, err := beforeRendering(c.fs, backupName(path, n))
		if err != nil || !found {
			return false, err
		}

		if bytes.Equal(backup, content) {
			return true, nil
		}
	}
}

func (r rendering) entry(path string, content []byte) RenderedFile {
	if !r.origins[path].known {
		return RenderedFile{}
	}

	return RenderedFile{SHA256: Digest(content), GitSHA256: r.origins[path].gitSHA256}
}

func (r rendering) notesOnUnknownFiles(root string) []string {
	var notes []string

	for _, path := range sortedKeys(r.origins) {
		if !r.origins[path].known {
			notes = append(notes, relative(root, path)+" holds a content that git does not hold and that forge-factory did not write. "+
				"Commit the file, or put the content of git back. "+
				"When git does not hold the file at all, delete it and run: forge-factory sync")
		}
	}

	return notes
}
