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
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type ending struct {
	stdout string
	stderr string
	code   int
}

func endingOf(t *testing.T, directory string, environment []string, words ...string) ending {
	t.Helper()

	var stdout, stderr strings.Builder

	command := exec.Command(filepath.Join(binDir, "forge-factory"), words...)
	command.Dir = directory
	command.Env = append(os.Environ(), environment...)
	command.Stdout, command.Stderr = &stdout, &stderr

	if err := command.Run(); err != nil {
		var ended *exec.ExitError
		require.ErrorAs(t, err, &ended)
	}

	return ending{stdout: stdout.String(), stderr: stderr.String(), code: command.ProcessState.ExitCode()}
}

func onlyTheFactoryFile(t *testing.T) string {
	t.Helper()

	root := t.TempDir()
	write(t, filepath.Join(root, "forge-factory.yaml"), factory)

	return root
}

func TestACommandWithWrongArgumentsPrintsTheHelpAndEndsWithTheExitCodeTwo(t *testing.T) {
	root := onlyTheFactoryFile(t)

	for name, words := range map[string][]string{
		"no command":                          {},
		"an unknown command":                  {"build"},
		"an unknown flag":                     {"validate", "--colour"},
		"add without the address":             {"add", "sample-two"},
		"bump without the version":            {"bump", "go:sigs.k8s.io/yaml"},
		"bump with a flag behind the version": {"bump", "go:sigs.k8s.io/yaml", "v1.5.0", "--offline"},
		"take without a file":                 {"take"},
		"take with two files":                 {"take", "go.work", "Cargo.toml"},
		"checkout without a revision":         {"checkout"},
		"run without a target":                {"run"},
		"run with three words":                {"run", "one", "two", "three"},
		"bootstrap without an address":        {"bootstrap"},
		"cache without its verb":              {"cache"},
		"cache clean with a further word":     {"cache", "clean", "all"},
		"a security scan without the network": {"security-scan", "--offline"},
	} {
		t.Run(name, func(t *testing.T) {
			ended := endingOf(t, root, nil, words...)
			assert.Equal(t, 2, ended.code, "%+v", ended)
			assert.Contains(t, ended.stderr, "forge-factory <command> [args...]")
		})
	}
}

func TestACommandWithoutItsFactoryFileNamesTheFileAndEndsWithTheExitCodeOne(t *testing.T) {
	for _, command := range []string{"validate", "clone", "sync", "lock", "status", "security-scan"} {
		ended := endingOf(t, t.TempDir(), nil, command, "--config", "other.yaml")
		assert.Equal(t, 1, ended.code, "%s: %+v", command, ended)
		assert.Contains(t, ended.stderr, "other.yaml", command)
		assert.Empty(t, ended.stdout, command)
	}
}

func TestStatusPrintsItsWholeReportAndEndsWithTheExitCodeOneWhenAMemberIsMissing(t *testing.T) {
	ended := endingOf(t, onlyTheFactoryFile(t), nil, "status", "--offline")

	assert.Equal(t, 1, ended.code)
	assert.Contains(t, ended.stdout, "  sample-go is missing\n  sample-rust is missing\n  sample-web is missing\n")
	assert.Contains(t, ended.stderr, "the workspace disagrees with the factory")
}

func TestCacheCleanDeletesOnlyTheNamedDirectory(t *testing.T) {
	root := t.TempDir()
	cache, neighbour := filepath.Join(root, "cache"), filepath.Join(root, "neighbour")

	for _, directory := range []string{cache, neighbour} {
		require.NoError(t, os.MkdirAll(directory, 0o755))
		write(t, filepath.Join(directory, "file"), "content")
	}

	first := endingOf(t, root, nil, "cache", "clean", "--cache", cache)
	assert.Equal(t, 0, first.code, "%+v", first)
	assert.Contains(t, first.stdout, "cache: removed "+cache)
	assert.NoDirExists(t, cache)
	assert.FileExists(t, filepath.Join(neighbour, "file"))

	second := endingOf(t, root, nil, "cache", "clean", "--cache", cache)
	assert.Equal(t, 0, second.code, "%+v", second)
	assert.Contains(t, second.stdout, "cache: nothing at "+cache)
}

func TestTakeKeepsTheChangeOfAPersonBesideTheNewFile(t *testing.T) {
	root := workspace(t)
	mustRun(t, root, "sync")

	changed := filepath.Join(root, "pnpm-workspace.yaml")
	rendered := read(t, changed)
	write(t, changed, "packages: []\n")

	refused := endingOf(t, root, nil, "sync")
	assert.Equal(t, 1, refused.code, "%+v", refused)
	assert.Contains(t, refused.stderr, "pnpm-workspace.yaml")
	assert.Equal(t, "packages: []\n", read(t, changed))

	taken := endingOf(t, root, nil, "take", "pnpm-workspace.yaml")
	require.Equal(t, 0, taken.code, "%+v", taken)
	assert.Contains(t, taken.stdout, "took pnpm-workspace.yaml\n")
	assert.Equal(t, rendered, read(t, changed))
	assert.Equal(t, "packages: []\n", read(t, changed+".bak"))

	foreign := endingOf(t, root, nil, "take", "sample-go/main.go")
	assert.Equal(t, 1, foreign.code)
	assert.Contains(t, foreign.stderr, "sample-go/main.go is not one it rendered")
}

func TestRunHandsTheWordsOnAndEndsWithTheExitCodeOfTheStartedProgram(t *testing.T) {
	root := workspace(t)
	member := filepath.Join(root, "sample-go")
	write(t, filepath.Join(member, "forge.yaml"),
		"name: sample-go\nfactory:\n  module: example.com/sample\n  goVersion: \"1.26\"\nrun:\n  - name: hello\n    src: ./cmd/hello\n")

	programs := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(programs, "forge"),
		[]byte("#!/bin/sh\necho \"$FORGE_RUN_MATERIALIZED $*\"\nexit 3\n"), 0o755))

	environment := []string{"PATH=" + programs + string(os.PathListSeparator) + os.Getenv("PATH")}

	ended := endingOf(t, member, environment, "run", "hello", "--", "--quiet", "a b")
	assert.Equal(t, 3, ended.code, "%+v", ended)
	assert.Equal(t, "1 run hello -- --quiet a b\n", ended.stdout)
	assert.Contains(t, ended.stderr, "claims this repo")

	quiet := endingOf(t, member, environment, "run", "--quiet", "hello")
	assert.Equal(t, 3, quiet.code)
	assert.Empty(t, quiet.stderr)

	missing := endingOf(t, member, environment, "run", "other")
	assert.Equal(t, 1, missing.code)
	assert.Contains(t, missing.stderr, "other")
}
