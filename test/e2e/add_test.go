//go:build e2e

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

package e2e_test

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const addFactory = `# What the sample workspace is made of.
version: "1"
name: sample

repos:
  # The repository that holds the source of this file.
  - name: sample-factory
    url: REMOTES/sample-factory.git

# Every language names its engine.
engines:
  - alias: go
    engine: forge://factory-lang-go
  - alias: rust
    engine: forge://factory-lang-rust
  - alias: typescript
    engine: forge://factory-lang-typescript
`

const sampleTwoForge = "name: sample-two\nfactory:\n  module: example.com/two\n  goVersion: \"1.26\"\n"

type addWorkspace struct {
	root     string
	remotes  string
	rootCopy string
	source   string
}

func newAddWorkspace(t *testing.T) addWorkspace {
	t.Helper()

	base := t.TempDir()
	ws := addWorkspace{
		root:     filepath.Join(base, "workspace"),
		remotes:  filepath.Join(base, "remotes"),
		rootCopy: filepath.Join(base, "workspace", "forge-factory.yaml"),
		source:   filepath.Join(base, "workspace", "sample-factory", "workspace", "forge-factory.yaml"),
	}

	content := strings.ReplaceAll(addFactory, "REMOTES", ws.remotes)

	require.NoError(t, os.MkdirAll(ws.root, 0o755))
	write(t, ws.rootCopy, content)

	remote := ws.remote(t, "sample-factory", map[string]string{"workspace/forge-factory.yaml": content})
	git(t, ws.root, "clone", "--quiet", remote, "sample-factory")

	return ws
}

func (ws addWorkspace) remote(t *testing.T, name string, files map[string]string) string {
	t.Helper()

	work := filepath.Join(t.TempDir(), name)

	for path, content := range files {
		target := filepath.Join(work, filepath.FromSlash(path))
		require.NoError(t, os.MkdirAll(filepath.Dir(target), 0o755))
		write(t, target, content)
	}

	gitInit(t, work)

	bare := filepath.Join(ws.remotes, name+".git")
	git(t, "", "clone", "--quiet", "--bare", work, bare)

	return bare
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()

	cmd := exec.Command("git", args...)
	cmd.Dir = dir

	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))

	return strings.TrimSpace(string(out))
}

func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()

	files := map[string]string{}

	require.NoError(t, filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if entry.IsDir() {
			files[path] = "directory"

			return nil
		}

		files[path] = read(t, path)

		return nil
	}))

	return files
}

func TestAddClonesARepositoryAndDeclaresItInTheSourceAndInTheRootCopy(t *testing.T) {
	ws := newAddWorkspace(t)
	remote := ws.remote(t, "sample-two", map[string]string{
		"forge.yaml": sampleTwoForge,
		"main.go":    "package main\n\nfunc main() {}\n",
	})

	out := mustRun(t, ws.root, "add", "sample-two", remote, "go")

	assert.Equal(t, remote, git(t, filepath.Join(ws.root, "sample-two"), "remote", "get-url", "origin"), out)
	assert.Contains(t, read(t, filepath.Join(ws.root, "sample-two", "main.go")), "package main")
	assert.Contains(t, read(t, ws.rootCopy), "name: sample-two")
	assert.Equal(t, read(t, ws.rootCopy), read(t, ws.source))
	assert.Contains(t, read(t, filepath.Join(ws.root, "go.work")), "./sample-two")
}

func TestAddKeepsEveryLineThatTheFactoryFileAlreadyHeld(t *testing.T) {
	ws := newAddWorkspace(t)
	before := read(t, ws.source)
	remote := ws.remote(t, "sample-state", map[string]string{"README.md": "state\n"})

	mustRun(t, ws.root, "add", "sample-state", remote)

	entry := "  - name: sample-state\n    url: " + remote + "\n"
	assert.Equal(t, before, strings.Replace(read(t, ws.source), entry, "", 1))
}

func TestAddAcceptsARepositoryWithoutALanguage(t *testing.T) {
	ws := newAddWorkspace(t)
	remote := ws.remote(t, "sample-state", map[string]string{"README.md": "state\n"})

	mustRun(t, ws.root, "add", "sample-state", remote)

	assert.Equal(t, "state\n", read(t, filepath.Join(ws.root, "sample-state", "README.md")))
	assert.Contains(t, read(t, ws.source), "name: sample-state")
	assert.NotContains(t, read(t, ws.source), "languages")
	assert.Contains(t, read(t, filepath.Join(ws.root, "sample-state", ".envrc")), "forge-factory")
}

func TestAddChangesNoFileWhenTheCloneFails(t *testing.T) {
	ws := newAddWorkspace(t)
	before := snapshot(t, ws.root)

	out, err := run(t, ws.root, "add", "sample-two", filepath.Join(ws.remotes, "missing.git"), "go")
	require.Error(t, err, out)
	assert.Contains(t, out, "sample-two")
	assert.Contains(t, out, "missing.git")
	assert.Equal(t, before, snapshot(t, ws.root))
}

func TestASecondAddOfTheSameNameIsRefusedAndChangesNoFile(t *testing.T) {
	ws := newAddWorkspace(t)
	remote := ws.remote(t, "sample-state", map[string]string{"README.md": "state\n"})
	other := ws.remote(t, "other", map[string]string{"README.md": "other\n"})

	mustRun(t, ws.root, "add", "sample-state", remote)
	before := snapshot(t, ws.root)

	out, err := run(t, ws.root, "add", "sample-state", other)
	require.Error(t, err, out)
	assert.Contains(t, out, "a repo by that name is already a member")
	assert.Equal(t, before, snapshot(t, ws.root))
}

func TestAddPutsANewMemberInEveryMembershipList(t *testing.T) {
	ws := newAddWorkspace(t)

	mustRun(t, ws.root, "sync")

	work := t.TempDir()
	writeRustPackage(t, work, "sample-two")

	remote := ws.remote(t, "sample-two", map[string]string{
		"forge.yaml": sampleTwoForge,
		"Cargo.toml": read(t, filepath.Join(work, "sample-two", "Cargo.toml")),
		"src/lib.rs": "",
	})

	mustRun(t, ws.root, "add", "sample-two", remote, "go", "rust", "typescript")

	assert.Contains(t, read(t, filepath.Join(ws.root, "go.work")), "./sample-two")
	assert.Contains(t, read(t, filepath.Join(ws.root, "Cargo.toml")), `"sample-two"`)
	assert.Contains(t, read(t, filepath.Join(ws.root, "pnpm-workspace.yaml")), `- "sample-two"`)
	assert.Contains(t, read(t, filepath.Join(ws.root, "sample-two", "go.mod")), "module example.com/two")
}
