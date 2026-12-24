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

package engineadapter_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/engineadapter"
	"github.com/stretchr/testify/require"
)

func notOnPath(string) (string, error) { return "", errors.New("not found") }

func TestAnInstalledBinaryWins(t *testing.T) {
	r := engineadapter.NewResolver("", "")
	r.LookPath = func(name string) (string, error) {
		require.Equal(t, "ci-compute-local", name)

		return "/usr/local/bin/ci-compute-local", nil
	}

	cmd, err := r.Resolve("forge://github.com/x/forge-factory/cmd/ci-compute-local@v0.1.0")
	require.NoError(t, err)
	require.Equal(t, "/usr/local/bin/ci-compute-local", cmd.Path)
	require.Empty(t, cmd.Args)
}

func TestTheSourceTreeIsUsedWhenNothingIsInstalled(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "cmd", "ci-state-git"), 0o750))

	r := engineadapter.NewResolver(dir, "")
	r.LookPath = notOnPath

	cmd, err := r.Resolve("forge://github.com/x/forge-factory/cmd/ci-state-git@v0.1.0")
	require.NoError(t, err)
	require.Equal(t, "go", cmd.Path)
	require.Equal(t, []string{"run", "./cmd/ci-state-git"}, cmd.Args)
}

// The source tree outranks an installed binary: a dev naming a source dir
// means it, and a stale install must not shadow it.
func TestTheSourceTreeWinsOverAnInstalledBinary(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "cmd", "ci-state-git"), 0o750))

	r := engineadapter.NewResolver(dir, "")
	r.LookPath = func(string) (string, error) { return "/usr/local/bin/ci-state-git", nil }

	cmd, err := r.Resolve("forge://github.com/x/forge-factory/cmd/ci-state-git@v0.1.0")
	require.NoError(t, err)
	require.Equal(t, "go", cmd.Path)
	require.Equal(t, []string{"run", "./cmd/ci-state-git"}, cmd.Args)
}

func TestAModuleFallsBackToGoRun(t *testing.T) {
	r := engineadapter.NewResolver("", "")
	r.LookPath = notOnPath

	cmd, err := r.Resolve("forge://github.com/x/forge-factory/cmd/ci-gate-manual@v0.2.0")
	require.NoError(t, err)
	require.Equal(t, "go", cmd.Path)
	require.Equal(t, []string{"run", "github.com/x/forge-factory/cmd/ci-gate-manual@v0.2.0"}, cmd.Args)
}

// A bare name without a version pins to the running binary's own version,
// so every engine matches the CLI that spawned it.
func TestAShortNameResolvesToOurOwnModuleAtOurOwnVersion(t *testing.T) {
	r := engineadapter.NewResolver("", "v0.2.0")
	r.LookPath = notOnPath

	cmd, err := r.Resolve("forge://ci-promotion-all")
	require.NoError(t, err)
	require.Equal(t,
		[]string{"run", "github.com/alexandremahdhaoui/forge-factory/cmd/ci-promotion-all@v0.2.0"},
		cmd.Args)
}

// Latest is never a fallback: a dev build off PATH fails loud and names the
// fix instead of floating to whatever the proxy serves.
func TestAMissingVersionOnADevBuildFailsLoud(t *testing.T) {
	for _, version := range []string{"", "dev"} {
		r := engineadapter.NewResolver("", version)
		r.LookPath = notOnPath

		_, err := r.Resolve("forge://github.com/x/y/cmd/z")
		require.ErrorIs(t, err, engineadapter.ErrNoVersion, version)
		require.NotContains(t, err.Error(), "latest")
	}
}

// A dirty own version still pins: the suffix is stripped for go run.
func TestADirtyOwnVersionIsStrippedForGoRun(t *testing.T) {
	r := engineadapter.NewResolver("", "v0.2.0-dirty")
	r.LookPath = notOnPath

	cmd, err := r.Resolve("forge://ci-state-git")
	require.NoError(t, err)
	require.Equal(t,
		[]string{"run", "github.com/alexandremahdhaoui/forge-factory/cmd/ci-state-git@v0.2.0"},
		cmd.Args)
}

func TestAliasMustBeResolvedFirst(t *testing.T) {
	_, err := engineadapter.NewResolver("", "").Resolve("alias://my-engine")
	require.ErrorIs(t, err, engineadapter.ErrAlias)
}

func TestOtherSchemesAreRefused(t *testing.T) {
	for _, uri := range []string{"https://example.com/x", "ci-compute-local", "forge://", ""} {
		_, err := engineadapter.NewResolver("", "").Resolve(uri)
		require.ErrorIs(t, err, engineadapter.ErrScheme, uri)
	}
}

func TestASourceDirWithoutTheCommandFallsThrough(t *testing.T) {
	r := engineadapter.NewResolver(t.TempDir(), "")
	r.LookPath = notOnPath

	cmd, err := r.Resolve("forge://github.com/x/y/cmd/missing@v1")
	require.NoError(t, err)
	require.Equal(t, []string{"run", "github.com/x/y/cmd/missing@v1"}, cmd.Args)
}

func TestANilLookPathIsSkipped(t *testing.T) {
	r := engineadapter.NewResolver("", "")
	r.LookPath = nil

	cmd, err := r.Resolve("forge://github.com/x/y/cmd/z@v1")
	require.NoError(t, err)
	require.Equal(t, "go", cmd.Path)
}
