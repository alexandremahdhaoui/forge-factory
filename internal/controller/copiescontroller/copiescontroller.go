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

package copiescontroller

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/fsadapter"
	"github.com/alexandremahdhaoui/forge-factory/pkg/config"
)

const (
	rootCopyName = "forge-factory.yaml"
	sourceName   = "workspace/forge-factory.yaml"
)

var (
	ErrNoSource     = errors.New("no member contains " + sourceName)
	ErrManySources  = errors.New("more than one member contains " + sourceName)
	ErrCopiesDiffer = errors.New("the factory file and its source differ")
	ErrNotRootCopy  = errors.New("only the root copy and its source can be edited, and no other factory file")
	ErrHalfWritten  = errors.New("the source is changed and the root copy is not")
)

type Copies struct {
	Source   string
	RootCopy string
	Content  []byte
}

type Keeper interface {
	Read(f config.Factory, path, root string) (Copies, error)
	Write(copies Copies, next []byte) error
}

type Controller struct {
	fs fsadapter.FS
}

var _ Keeper = (*Controller)(nil)

func New(fs fsadapter.FS) *Controller {
	return &Controller{fs: fs}
}

func (c *Controller) Read(f config.Factory, path, root string) (Copies, error) {
	rootCopy := filepath.Join(root, rootCopyName)

	if !samePath(path, rootCopy) {
		return Copies{}, fmt.Errorf("%w: --config names %s and the root copy is %s", ErrNotRootCopy, path, rootCopy)
	}

	source, err := c.findSource(f, root)
	if err != nil {
		return Copies{}, err
	}

	declared, err := c.fs.ReadFile(source)
	if err != nil {
		return Copies{}, fmt.Errorf("reading the source: %w", err)
	}

	placed, err := c.fs.ReadFile(rootCopy)
	if err != nil {
		return Copies{}, fmt.Errorf("reading the root copy: %w", err)
	}

	if !bytes.Equal(declared, placed) {
		return Copies{}, fmt.Errorf(
			"%w. The source is %s and the root copy is %s. Make both files equal, then run the same command again",
			ErrCopiesDiffer, source, rootCopy)
	}

	return Copies{Source: source, RootCopy: rootCopy, Content: declared}, nil
}

func (c *Controller) Write(copies Copies, next []byte) error {
	if err := c.fs.WriteFile(copies.Source, next); err != nil {
		return fmt.Errorf("writing the source: %w", err)
	}

	if err := c.fs.WriteFile(copies.RootCopy, next); err != nil {
		return fmt.Errorf("%w. Copy %s over %s, then run: forge-factory sync: %w",
			ErrHalfWritten, copies.Source, copies.RootCopy, err)
	}

	return nil
}

func (c *Controller) findSource(f config.Factory, root string) (string, error) {
	var holders, paths []string

	for _, member := range f.Repos {
		path := filepath.Join(root, member.Name, filepath.FromSlash(sourceName))

		exists, err := c.fs.Exists(path)
		if err != nil {
			return "", fmt.Errorf("looking for the source in %s: %w", member.Name, err)
		}

		if exists {
			holders = append(holders, member.Name)
			paths = append(paths, path)
		}
	}

	switch len(paths) {
	case 0:
		return "", fmt.Errorf(
			"%w. The factory repository must be a declared member and its directory must exist in %s. "+
				"Run forge-factory clone if the directory is missing. Declare the factory repository by hand if it is no member",
			ErrNoSource, root)
	case 1:
		return paths[0], nil
	default:
		return "", fmt.Errorf(
			"%w: %s. Only one member can hold the source of %s. "+
				"Remove the file or the declaration of every other member, then run the same command again",
			ErrManySources, strings.Join(holders, ", "), filepath.Join(root, rootCopyName))
	}
}

func samePath(a, b string) bool {
	absolute, err := filepath.Abs(a)

	return err == nil && absolute == b
}
