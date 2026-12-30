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
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/fsadapter"
)

func readLocks(fs fsadapter.FS, root string) (map[string]string, error) {
	target := filepath.Join(root, filepath.FromSlash(LockManifestPath))

	exists, err := fs.Exists(target)
	if err != nil {
		return nil, fmt.Errorf("reading the lock record at %s: %w", target, err)
	}

	if !exists {
		return map[string]string{}, nil
	}

	raw, err := fs.ReadFile(target)
	if err != nil {
		return nil, fmt.Errorf("reading the lock record at %s: %w", target, err)
	}

	var manifest lockManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return nil, fmt.Errorf("reading the lock record at %s: %w", target, err)
	}

	digests := make(map[string]string, len(manifest.Locks))
	for _, lock := range manifest.Locks {
		digests[lock.Path] = lock.SHA256
	}

	return digests, nil
}

func (c *Controller) changedByAPerson(ctx context.Context, root, path string, recorded map[string]string) (bool, error) {
	rel := relative(root, path)

	member, file, inMember := strings.Cut(rel, "/")
	if !inMember {
		return false, nil
	}

	exists, err := c.fs.Exists(path)
	if err != nil {
		return false, fmt.Errorf("inspecting %s before the render: %w", rel, err)
	}

	if !exists {
		return false, nil
	}

	content, err := c.fs.ReadFile(path)
	if err != nil {
		return false, fmt.Errorf("reading %s before the render: %w", rel, err)
	}

	if recorded[rel] == Digest(content) {
		return false, nil
	}

	committed, inGit, err := c.git.Show(ctx, filepath.Join(root, member), "HEAD", file)
	if err != nil {
		return false, fmt.Errorf("comparing %s with git: %w", rel, err)
	}

	return inGit && committed != string(content), nil
}
