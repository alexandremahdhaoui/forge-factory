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
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	sshThatServesThisMachine = `sh -c 'for command; do :; done; eval "$command"' ssh`
	sshThatRefuses           = `sh -c 'echo "$@: Permission denied" >&2; exit 255' ssh`

	forgeYAMLWithAFactory = "name: small\nrun:\n  - name: tool\n    src: ./cmd/tool\n    factory: "
)

func TestNoMessageAboutAnAddressOfAFileShowsItsLogin(t *testing.T) {
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	t.Setenv("GIT_SSH_COMMAND", sshThatServesThisMachine)

	loginTo := func(path string) string { return "S3CR.T@evil.example:" + path }

	small := func(t *testing.T, factory string) (directory, cache string) {
		t.Helper()

		directory = filepath.Join(t.TempDir(), "small")
		git(t, "", "init", "--quiet", directory)
		write(t, filepath.Join(directory, "forge.yaml"), forgeYAMLWithAFactory+factory+"\n")
		gitInit(t, directory)

		return directory, filepath.Join(t.TempDir(), "cache")
	}

	factoryWith := func(t *testing.T, ws addWorkspace, files map[string]string) string {
		t.Helper()

		return loginTo(ws.remote(t, "other-factory", files))
	}

	for name, test := range map[string]struct {
		want string
		run  func(t *testing.T, ws addWorkspace) (string, error)
	}{
		"run with a factory that refuses": {"evil.example", func(t *testing.T, ws addWorkspace) (string, error) {
			t.Setenv("GIT_SSH_COMMAND", sshThatRefuses)
			directory, cache := small(t, loginTo("a/b.git"))

			return run(t, directory, "run", "--cache", cache, "tool")
		}},
		"run with a factory without its file": {"carries no workspace/forge-factory.yaml", func(t *testing.T, ws addWorkspace) (string, error) {
			directory, cache := small(t, factoryWith(t, ws, map[string]string{"README.md": "a\n"}))

			return run(t, directory, "run", "--cache", cache, "tool")
		}},
		"run with a factory that is no YAML": {"reading the factory at", func(t *testing.T, ws addWorkspace) (string, error) {
			directory, cache := small(t, factoryWith(t, ws, map[string]string{"workspace/forge-factory.yaml": "a: b: c\n"}))

			return run(t, directory, "run", "--cache", cache, "tool")
		}},
		"run with a factory of other members": {"the trust boundary", func(t *testing.T, ws addWorkspace) (string, error) {
			directory, cache := small(t, loginTo(filepath.Join(ws.remotes, "sample-factory.git")))

			return run(t, directory, "run", "--cache", cache, "tool")
		}},
		"run of a repository with a factory of other members": {"resolve-factory", func(t *testing.T, ws addWorkspace) (string, error) {
			directory, cache := small(t, loginTo(filepath.Join(ws.remotes, "sample-factory.git")))

			return run(t, ws.root, "run", "--cache", cache, directory, "tool")
		}},
		"run of a repository with a factory without a register": {"names no register", func(t *testing.T, ws addWorkspace) (string, error) {
			content := strings.Replace(read(t, ws.source), "repos:\n", "repos:\n  - name: small\n    url: git@evil.example:small.git\n", 1)
			directory, cache := small(t, factoryWith(t, ws, map[string]string{"workspace/forge-factory.yaml": content}))

			return run(t, ws.root, "run", "--cache", cache, directory, "tool")
		}},
		"run with a cached factory that refuses later": {"refreshing the cached mirror", func(t *testing.T, ws addWorkspace) (string, error) {
			directory, cache := small(t, loginTo(filepath.Join(ws.remotes, "sample-factory.git")))
			first, err := run(t, directory, "run", "--cache", cache, "tool")
			require.Error(t, err)
			t.Setenv("GIT_SSH_COMMAND", sshThatRefuses)

			second, err := run(t, directory, "run", "--cache", cache, "tool")

			return first + second, err
		}},
		"add of a url that a member has": {"is the url of", func(t *testing.T, ws addWorkspace) (string, error) {
			remote := loginTo(ws.remote(t, "sample-two", map[string]string{"README.md": "a\n"}))
			first, err := run(t, ws.root, "add", "sample-two", remote)
			require.NoError(t, err, first)
			require.Contains(t, first, "cloned evil.example:")

			second, err := run(t, ws.root, "add", "sample-three", strings.Replace(remote, "S3CR.T", "0THER", 1))

			return first + second, err
		}},
		"clone beside a directory with another origin": {"has the origin", func(t *testing.T, ws addWorkspace) (string, error) {
			directory := filepath.Join(ws.root, "sample-two")
			git(t, "", "init", "--quiet", directory)
			git(t, directory, "remote", "add", "origin", loginTo("a/other.git"))
			ws.declare(t, "sample-two", loginTo("a/b.git"))

			return run(t, ws.root, "clone")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := test.run(t, newAddWorkspace(t))
			require.Error(t, err, out)
			assert.Contains(t, out, test.want)
			assert.Contains(t, out, "evil.example")
			assert.NotContains(t, out, "S3CR.T")
			assert.NotContains(t, out, "0THER")
		})
	}
}

func TestBootstrapShowsAFactoryWithoutItsLogin(t *testing.T) {
	t.Setenv("GIT_SSH_COMMAND", sshThatServesThisMachine)

	ws := newAddWorkspace(t)
	factory := "S3CR.T@evil.example:" + filepath.Join(ws.remotes, "sample-factory.git")

	out := mustRun(t, t.TempDir(), "bootstrap", "--cache", filepath.Join(t.TempDir(), "cache"), factory, "here")
	assert.Contains(t, out, "bootstrap: evil.example:")
	assert.NotContains(t, out, "S3CR.T")
}

func TestAScopedPackageIsNoAddressWithALogin(t *testing.T) {
	ws := newAddWorkspace(t)
	content := read(t, ws.source) + "\ndependencies:\n  typescript:\n    \"@types/node\": 23.0.0\n    \"@scope.example/tool\": 1.0.0\n"
	write(t, ws.source, content)
	write(t, ws.rootCopy, content)

	for _, dependency := range []string{"typescript:@types/node", "typescript:@scope.example/tool"} {
		out, _ := run(t, ws.root, "bump", "--offline", dependency, "24.0.0")
		assert.Contains(t, out, "bumped "+dependency+"\n")
	}

	out, err := run(t, ws.root, "bump", "--offline", "typescript:@types/absent", "24.0.0")
	require.Error(t, err)
	assert.Contains(t, out, "@types/absent")
	assert.Contains(t, out, "typescript:@types/node")
	assert.Contains(t, out, "typescript:@scope.example/tool")
	assert.NotContains(t, out, "***")
}
