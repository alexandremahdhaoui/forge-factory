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

package scancontroller

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/vulnadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/resolvecontroller"
	"github.com/alexandremahdhaoui/forge-factory/pkg/config"
)

const languageOfThePrograms = "go"

type exception struct {
	config.Acknowledgement

	program  string
	library  string
	version  string
	language string
	name     string
	entry    config.DependencySpec
	needed   bool
}

func (c *Controller) exceptionsOf(ctx context.Context, f config.Factory, root string) ([]*exception, error) {
	var out []*exception

	add := func(e exception, acks []config.Acknowledgement) error {
		if len(acks) == 0 {
			return nil
		}

		if e.language != "" {
			version, err := c.resolve(ctx, f, root, e, acks)
			if err != nil {
				return fmt.Errorf("resolving the version of the exceptions for %s: %w", e.owner(), err)
			}

			e.version = version
		}

		for _, ack := range acks {
			next := e
			next.Acknowledgement = ack
			out = append(out, &next)
		}

		return nil
	}

	if f.Toolchain != nil {
		for _, b := range f.Toolchain.Binaries {
			language, name, _ := strings.Cut(b.Track, ":")

			e := exception{program: b.Module, version: b.Version, language: language, name: name}
			if err := add(e, b.Acknowledge); err != nil {
				return nil, err
			}
		}
	}

	for name, d := range f.DependenciesFor(languageOfThePrograms) {
		d.Wraps = ""

		e := exception{library: name, language: languageOfThePrograms, name: name, entry: d}
		if err := add(e, d.Acknowledge); err != nil {
			return nil, err
		}
	}

	slices.SortStableFunc(out, func(a, b *exception) int { return strings.Compare(a.owner(), b.owner()) })

	return out, nil
}

func (c *Controller) resolve(
	ctx context.Context, f config.Factory, root string, e exception, acks []config.Acknowledgement,
) (string, error) {
	d := e.entry
	d.Acknowledge = acks

	versions, _, err := c.resolver.Resolve(ctx, f, root, e.language, map[string]config.DependencySpec{e.name: d})

	return versions[e.name], err
}

func (e exception) owner() string {
	return e.program + e.library
}

func (e exception) covers(program vulnadapter.Program, finding vulnadapter.Finding) (id, version bool) {
	if e.ID != finding.ID {
		return false, false
	}

	if e.program != "" {
		return e.program == program.Package, e.version == program.Version
	}

	return e.library == finding.Module, e.version == finding.Version
}

func judge(
	exceptions []*exception, program vulnadapter.Program, finding vulnadapter.Finding, now time.Time,
) (accepted *exception, why string) {
	for _, e := range exceptions {
		id, version := e.covers(program, finding)
		if !id {
			continue
		}

		e.needed = true

		refusal := e.Refusal(now)

		switch {
		case !version:
			why = fmt.Sprintf("the exception counts for %s %s only", e.owner(), e.version)
		case refusal != "":
			why = "the exception ended, " + refusal
		default:
			return e, ""
		}
	}

	return nil, why
}

func (c *Controller) outdated(
	ctx context.Context, f config.Factory, root string, exceptions []*exception,
) ([]string, error) {
	var out []string

	for _, e := range exceptions {
		if e.needed {
			continue
		}

		if e.language != "" {
			others := []config.Acknowledgement{}

			for _, other := range exceptions {
				if other.owner() == e.owner() && other.ID != e.ID {
					others = append(others, other.Acknowledgement)
				}
			}

			_, err := c.resolve(ctx, f, root, *e, others)
			if errors.Is(err, resolvecontroller.ErrAdvisory) {
				continue
			}

			if err != nil {
				return nil, fmt.Errorf("looking whether sync needs the exception %s for %s: %w", e.ID, e.owner(), err)
			}
		}

		out = append(out, fmt.Sprintf("the exception %s for %s", e.ID, e.owner()))
	}

	return out, nil
}
