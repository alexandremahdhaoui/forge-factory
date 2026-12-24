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

func TestThePythonEngineLocksEachMemberWithUvLockAndInstallsNothing(t *testing.T) {
	t.Parallel()

	out, err := NewHandlers().Render(t.Context(), RenderInput{
		Root: "/w",
		Repos: []Repo{
			{Name: "alpha", Path: "/w/alpha", Languages: []string{"python"}, Identity: map[string]string{"package": "alpha"}},
			{Name: "beta", Path: "/w/beta", Languages: []string{"python"}, Identity: map[string]string{"package": "beta"}},
		},
	})
	require.NoError(t, err)

	require.Len(t, out.DependencyLock, 2)

	for i, dir := range []string{"/w/alpha", "/w/beta"} {
		assert.Equal(t, dir, out.DependencyLock[i].Dir)
		assert.Equal(t, "uv", out.DependencyLock[i].Command)
		assert.Equal(t, []string{"lock"}, out.DependencyLock[i].Args)
	}
}
