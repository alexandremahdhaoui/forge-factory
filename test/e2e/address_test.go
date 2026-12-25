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
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNoCommandShowsTheLoginOfAnAddress(t *testing.T) {
	refusing := httptest.NewServer(http.HandlerFunc(func(answer http.ResponseWriter, _ *http.Request) {
		http.Error(answer, "the login S3CR.T is wrong", http.StatusForbidden)
	}))
	t.Cleanup(refusing.Close)

	host := strings.TrimPrefix(refusing.URL, "http://")
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	t.Setenv("GIT_SSH_COMMAND", "sh -c 'echo cannot reach \"$@\" >&2; exit 1' ssh")

	for number, login := range []string{
		"http://user:S3CR.T@" + host + "/a/b.git",
		"http://S3CR.T@" + host + "/a/b.git",
		"http://" + host + "/a/b.git?token=S3CR.T",
		"http://" + host + "/a/b.git#S3CR.T",
		"S3CR.T@evil.example:a/b.git",
	} {
		for name, args := range map[string][]string{
			"bootstrap":    {"bootstrap", "--cache", "CACHE", login, "here"},
			"run":          {"run", "--cache", "CACHE", "S3CR.T@evil.example/a/b"},
			"run factory":  {"run", "--cache", "CACHE", "--factory", login, "tool"},
			"run factory=": {"run", "--cache", "CACHE", "--factory=" + login, "tool"},
			"add":          {"add", "sample-two", login},
			"tooling":      {"tooling", login},
		} {
			t.Run(fmt.Sprintf("%s with address %d", name, number), func(t *testing.T) {
				ws := newAddWorkspace(t)
				write(t, filepath.Join(ws.root, "forge.yaml"), "name: small\nrun:\n  - name: tool\n    src: ./cmd/tool\n")

				for i, arg := range args {
					args[i] = strings.ReplaceAll(arg, "CACHE", filepath.Join(t.TempDir(), "cache"))
				}

				out, err := run(t, ws.root, args...)
				require.Error(t, err, out)
				assert.NotContains(t, out, "S3CR.T")
				assert.NotContains(t, out, "S3CR-T")
			})
		}

		t.Run(fmt.Sprintf("clone with address %d", number), func(t *testing.T) {
			ws := newAddWorkspace(t)
			ws.declare(t, "sample-two", login)

			out, err := run(t, ws.root, "clone")
			require.Error(t, err, out)
			assert.Contains(t, out, "sample-two")
			assert.NotContains(t, out, "S3CR.T")
		})
	}
}

func TestForgeTestsTheSameTableOfAddresses(t *testing.T) {
	forge := filepath.Join(repoRoot(), "..", "forge")
	if _, err := os.Stat(forge); errors.Is(err, fs.ErrNotExist) {
		t.Skip("no forge stands beside this repository")
	}

	theirs := filepath.Join(forge, "internal", "allowlist", "testdata", "addresses.yaml")
	assert.Equal(t, read(t, theirs), read(t, filepath.Join(repoRoot(), "internal", "util", "address", "testdata", "addresses.yaml")))
}
