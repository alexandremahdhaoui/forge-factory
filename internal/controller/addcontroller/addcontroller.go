package addcontroller

import (
	"context"
	"fmt"

	"github.com/alexandremahdhaoui/forge-factory/internal/controller/clonecontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/copiescontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/speccontroller"
	"github.com/alexandremahdhaoui/forge-factory/pkg/config"
)

type Report struct {
	Cloned bool
	Copies copiescontroller.Copies
	Edit   speccontroller.Edit
}

type Adder interface {
	Add(ctx context.Context, f config.Factory, path, root string, repo config.Repo) (Report, error)
}

type Controller struct {
	clone  clonecontroller.Cloner
	copies copiescontroller.Keeper
}

var _ Adder = (*Controller)(nil)

func New(clone clonecontroller.Cloner, copies copiescontroller.Keeper) *Controller {
	return &Controller{clone: clone, copies: copies}
}

func (c *Controller) Add(
	ctx context.Context,
	f config.Factory,
	path, root string,
	repo config.Repo,
) (Report, error) {
	copies, err := c.copies.Read(f, path, root)
	if err != nil {
		return Report{}, fmt.Errorf("adding %q: %w", repo.Name, err)
	}

	next, edit, err := speccontroller.Add(copies.Content, repo)
	if err != nil {
		return Report{}, err
	}

	cloned, err := c.clone.Clone(ctx, config.Factory{Repos: []config.Repo{repo}}, root)
	if err != nil {
		return Report{}, fmt.Errorf("adding %q changed no file: %w", repo.Name, err)
	}

	if err := c.copies.Write(copies, next); err != nil {
		return Report{}, fmt.Errorf("adding %q: %w", repo.Name, err)
	}

	return Report{Cloned: len(cloned.Cloned) > 0, Copies: copies, Edit: edit}, nil
}
