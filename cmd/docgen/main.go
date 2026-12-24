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

package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/fsadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/docscontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/types/docstypes"
	"sigs.k8s.io/yaml"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "docgen: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	fs := fsadapter.New()

	var concepts docstypes.Concepts

	if err := read(fs, "docs/concepts.yaml", &concepts); err != nil {
		return err
	}

	var decisions docstypes.Decisions

	if err := read(fs, "docs/decisions.yaml", &decisions); err != nil {
		return err
	}

	conceptsFile, err := docscontroller.RenderConcepts(concepts)
	if err != nil {
		return err
	}

	decisionsFile, err := docscontroller.RenderDecisions(decisions)
	if err != nil {
		return err
	}

	files := []docstypes.File{conceptsFile, decisionsFile}

	engineFiles, err := engineDocs(fs)
	if err != nil {
		return err
	}

	files = append(files, engineFiles...)

	for _, f := range files {
		if err := fs.WriteFile(f.Path, []byte(f.Content)); err != nil {
			return err
		}

		fmt.Printf("docgen: wrote %s\n", f.Path)
	}

	return nil
}

func read(fs fsadapter.FS, path string, into any) error {
	raw, err := fs.ReadFile(path)
	if err != nil {
		return err
	}

	if err := yaml.UnmarshalStrict(raw, into); err != nil {
		return fmt.Errorf("reading %s: %w", path, err)
	}

	return nil
}

// engineDocs renders the usage page for every engine from its forge-dev.yaml.
// forge-dev owns schema.md, generated from the same OpenAPI document, so this
// does not write one.
func engineDocs(fs fsadapter.FS) ([]docstypes.File, error) {
	// Every factory-* engine, whatever axis it serves: the language
	// renderers and the runtime provisioning engines document the same way.
	dirs, err := filepath.Glob(filepath.Join("cmd", "factory-*"))
	if err != nil {
		return nil, fmt.Errorf("looking for engines: %w", err)
	}

	if len(dirs) == 0 {
		return nil, fmt.Errorf("no engine found under cmd/factory-*")
	}

	var out []docstypes.File

	for _, dir := range dirs {
		var engine docstypes.Engine

		if err := read(fs, filepath.Join(dir, "forge-dev.yaml"), &engine); err != nil {
			return nil, err
		}

		usage, err := docscontroller.RenderUsage(dir, engine)
		if err != nil {
			return nil, err
		}

		out = append(out, usage)
	}

	return out, nil
}
