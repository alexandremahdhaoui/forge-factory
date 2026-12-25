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

package clonecontroller

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/fsadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/gitadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/speccontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/util/address"
	"github.com/alexandremahdhaoui/forge-factory/pkg/config"
)

var (
	ErrNotARepo    = errors.New("the directory already exists and is not a git repository")
	ErrOtherOrigin = errors.New("the directory already exists and has a different origin")
)

type Report struct {
	Root    string   `json:"root"`
	Cloned  []string `json:"cloned"`
	Present []string `json:"present"`
}

type Cloner interface {
	Clone(ctx context.Context, f config.Factory, root string) (Report, error)
}

type Controller struct {
	fs  fsadapter.FS
	git gitadapter.Git
}

var _ Cloner = (*Controller)(nil)

func New(fs fsadapter.FS, git gitadapter.Git) *Controller {
	return &Controller{fs: fs, git: git}
}

func (c *Controller) Clone(ctx context.Context, f config.Factory, root string) (Report, error) {
	report := Report{Root: root, Cloned: []string{}, Present: []string{}}

	var (
		absent  []config.Repo
		refused []error
	)

	for _, repo := range f.Repos {
		present, err := c.isCloned(ctx, repo, filepath.Join(root, repo.Name))

		switch {
		case err != nil:
			refused = append(refused, err)
		case present:
			report.Present = append(report.Present, repo.Name)
		default:
			absent = append(absent, repo)
		}
	}

	if len(refused) > 0 {
		return Report{}, errors.Join(refused...)
	}

	for _, repo := range absent {
		if err := c.git.Clone(ctx, repo.URL, filepath.Join(root, repo.Name)); err != nil {
			return Report{}, fmt.Errorf("cloning %s: %w", repo.Name, err)
		}

		report.Cloned = append(report.Cloned, repo.Name)
	}

	return report, nil
}

func (c *Controller) isCloned(ctx context.Context, repo config.Repo, dir string) (bool, error) {
	exists, err := c.fs.Exists(dir)
	if err != nil {
		return false, fmt.Errorf("inspecting the directory of %s: %w", repo.Name, err)
	}

	if !exists {
		return false, nil
	}

	isRepo, err := c.fs.Exists(filepath.Join(dir, ".git"))
	if err != nil {
		return false, fmt.Errorf("inspecting the directory of %s: %w", repo.Name, err)
	}

	if !isRepo {
		return false, fmt.Errorf("cloning %s: %w: %s. Move the directory away, then run the same command again",
			repo.Name, ErrNotARepo, dir)
	}

	origin, err := c.git.OriginURL(ctx, dir)
	if err != nil {
		return false, fmt.Errorf("comparing the origin of %s: %w", repo.Name, err)
	}

	if !speccontroller.SameRepository(origin, repo.URL) {
		return false, fmt.Errorf(
			"cloning %s: %w: %s has the origin %q and the url of the member is %q. "+
				"Correct the url or move the directory away, then run the same command again",
			repo.Name, ErrOtherOrigin, dir, address.Remote(origin), address.Remote(repo.URL))
	}

	return true, nil
}
