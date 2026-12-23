package addcontroller

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/fsadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/gitadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/speccontroller"
	"github.com/alexandremahdhaoui/forge-factory/pkg/config"
)

const (
	RootCopy = "forge-factory.yaml"
	Source   = "workspace/forge-factory.yaml"
)

var (
	ErrNoSource     = errors.New("no member contains " + Source)
	ErrManySources  = errors.New("more than one member contains " + Source)
	ErrCopiesDiffer = errors.New("the factory file and its source differ")
	ErrNotARepo     = errors.New("the directory already exists and is not a git repository")
	ErrOtherOrigin  = errors.New("the directory already exists and has a different origin")
	ErrHalfDeclared = errors.New("the source declares the member and the root copy does not")
)

type Edit struct {
	Path string
	Line int
}

type Report struct {
	Cloned bool
	Edits  []Edit
	Entry  string
}

type Adder interface {
	Add(ctx context.Context, f config.Factory, root string, repo config.Repo) (Report, error)
}

type Controller struct {
	fs  fsadapter.FS
	git gitadapter.Git
}

var _ Adder = (*Controller)(nil)

func New(fs fsadapter.FS, git gitadapter.Git) *Controller {
	return &Controller{fs: fs, git: git}
}

func (c *Controller) Add(ctx context.Context, f config.Factory, root string, repo config.Repo) (Report, error) {
	rootCopy := filepath.Join(root, RootCopy)

	source, err := c.findSource(f, root)
	if err != nil {
		return Report{}, fmt.Errorf("adding %q: %w", repo.Name, err)
	}

	raw, err := c.readEqualCopies(source, rootCopy)
	if err != nil {
		return Report{}, fmt.Errorf("adding %q: %w", repo.Name, err)
	}

	next, edit, err := speccontroller.Add(raw, repo)
	if err != nil {
		return Report{}, err
	}

	cloned, err := c.ensureClone(ctx, repo, filepath.Join(root, repo.Name))
	if err != nil {
		return Report{}, fmt.Errorf("adding %q changed no file: %w", repo.Name, err)
	}

	if err := c.fs.WriteFile(source, next); err != nil {
		return Report{}, fmt.Errorf("adding %q to the source: %w", repo.Name, err)
	}

	if err := c.fs.WriteFile(rootCopy, next); err != nil {
		return Report{}, fmt.Errorf("adding %q: %w. Copy %s over %s, then run: forge-factory sync: %w",
			repo.Name, ErrHalfDeclared, source, rootCopy, err)
	}

	return Report{
		Cloned: cloned,
		Edits:  []Edit{{Path: source, Line: edit.Line}, {Path: rootCopy, Line: edit.Line}},
		Entry:  edit.Now,
	}, nil
}

func (c *Controller) findSource(f config.Factory, root string) (string, error) {
	var holders, paths []string

	for _, member := range f.Repos {
		path := filepath.Join(root, member.Name, filepath.FromSlash(Source))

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
				"Remove the file or the declaration of every other member, then run add again",
			ErrManySources, strings.Join(holders, ", "), filepath.Join(root, RootCopy))
	}
}

func (c *Controller) readEqualCopies(source, rootCopy string) ([]byte, error) {
	declared, err := c.fs.ReadFile(source)
	if err != nil {
		return nil, fmt.Errorf("reading the source: %w", err)
	}

	placed, err := c.fs.ReadFile(rootCopy)
	if err != nil {
		return nil, fmt.Errorf("reading the root copy: %w", err)
	}

	if !bytes.Equal(declared, placed) {
		return nil, fmt.Errorf("%w. The source is %s and the root copy is %s. Make both files equal, then run add again",
			ErrCopiesDiffer, source, rootCopy)
	}

	return declared, nil
}

func (c *Controller) ensureClone(ctx context.Context, repo config.Repo, dir string) (bool, error) {
	exists, err := c.fs.Exists(dir)
	if err != nil {
		return false, fmt.Errorf("inspecting the directory of %s: %w", repo.Name, err)
	}

	if !exists {
		if err := c.git.Clone(ctx, repo.URL, dir); err != nil {
			return false, fmt.Errorf("cloning %s: %w", repo.Name, err)
		}

		return true, nil
	}

	isRepo, err := c.fs.Exists(filepath.Join(dir, ".git"))
	if err != nil {
		return false, fmt.Errorf("inspecting the directory of %s: %w", repo.Name, err)
	}

	if !isRepo {
		return false, fmt.Errorf("%w: %s. Move the directory away, then run add again", ErrNotARepo, dir)
	}

	origin, err := c.git.OriginURL(ctx, dir)
	if err != nil {
		return false, fmt.Errorf("comparing the origin of %s: %w", repo.Name, err)
	}

	if !speccontroller.SameRepository(origin, repo.URL) {
		return false, fmt.Errorf("%w: %s has the origin %q and add received %q",
			ErrOtherOrigin, dir, origin, repo.URL)
	}

	return false, nil
}
