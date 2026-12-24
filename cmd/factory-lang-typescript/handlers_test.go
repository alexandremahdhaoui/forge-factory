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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTheTypeScriptEngineLockWritesTheLockfileAndInstallsNothing(t *testing.T) {
	t.Parallel()

	out, err := NewHandlers().Render(t.Context(), RenderInput{
		Root:  "/w",
		Repos: []Repo{{Name: "member", Path: "/w/member", Languages: []string{"typescript"}}},
	})
	require.NoError(t, err)

	require.Len(t, out.DependencyLock, 1)
	assert.Equal(t, "/w", out.DependencyLock[0].Dir)
	assert.Equal(t, "pnpm", out.DependencyLock[0].Command)
	assert.Equal(t, []string{"install", "--lockfile-only"}, out.DependencyLock[0].Args)
}
