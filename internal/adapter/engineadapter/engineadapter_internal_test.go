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

package engineadapter

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexandremahdhaoui/forge/pkg/enginestart"
)

func callerOf(program string, stderr *bytes.Buffer) *MCPCaller {
	c := NewMCPCaller("v0.0.0-test", stderr)
	c.resolve = func(string, string) (enginestart.Program, error) { return enginestart.Program{Path: program}, nil }

	return c
}

func fakeEngine(t *testing.T) *MCPCaller {
	t.Helper()

	program := filepath.Join(t.TempDir(), "fakeengine")
	output, err := exec.Command("go", "build", "-o", program, "./testdata/fakeengine").CombinedOutput()
	require.NoError(t, err, "building the test engine: %s", output)

	return callerOf(program, &bytes.Buffer{})
}

func TestCallRoundTripsOverTheWire(t *testing.T) {
	var out struct {
		Word string `json:"word"`
	}

	require.NoError(t, fakeEngine(t).Call(context.Background(),
		"forge://fakeengine", "echo", map[string]any{"word": "hello"}, &out))
	require.Equal(t, "hello", out.Word)
}

func TestCallAcceptsAStructAsArguments(t *testing.T) {
	in := struct {
		Word string `json:"word"`
	}{Word: "typed"}

	var out map[string]any

	require.NoError(t, fakeEngine(t).Call(context.Background(),
		"forge://fakeengine", "echo", in, &out))
	require.Equal(t, "typed", out["word"])
}

func TestCallDiscardsTheResultWhenNobodyAsked(t *testing.T) {
	require.NoError(t, fakeEngine(t).Call(context.Background(),
		"forge://fakeengine", "say-nothing", nil, nil))
}

func TestCallSurfacesTheEnginesOwnReason(t *testing.T) {
	err := fakeEngine(t).Call(context.Background(),
		"forge://fakeengine", "refuse", nil, nil)
	require.ErrorContains(t, err, "the engine refused")
	require.ErrorContains(t, err, "calling refuse on forge://fakeengine")
}

func TestCallSaysSoWhenTheEngineGivesNoReason(t *testing.T) {
	err := fakeEngine(t).Call(context.Background(),
		"forge://fakeengine", "refuse-silently", nil, nil)
	require.ErrorContains(t, err, "engine reported an error with no message")
}

func TestCallRefusesAnEmptyAnswerWhenOneWasAsked(t *testing.T) {
	var out map[string]any

	err := fakeEngine(t).Call(context.Background(),
		"forge://fakeengine", "say-nothing", nil, &out)
	require.ErrorContains(t, err, "engine returned no structured content")
}

func TestCallNamesADecodeFailure(t *testing.T) {
	var out struct {
		Word string `json:"word"`
	}

	err := fakeEngine(t).Call(context.Background(),
		"forge://fakeengine", "wrong-shape", nil, &out)
	require.ErrorContains(t, err, "decoding result of wrong-shape on forge://fakeengine")
}

func TestCallReportsATransportFailure(t *testing.T) {
	err := fakeEngine(t).Call(context.Background(),
		"forge://fakeengine", "explode", nil, nil)
	require.ErrorContains(t, err, "calling explode on forge://fakeengine")
}

func TestCallReportsAnUnknownTool(t *testing.T) {
	err := fakeEngine(t).Call(context.Background(),
		"forge://fakeengine", "no-such-tool", nil, nil)
	require.ErrorContains(t, err, "no-such-tool")
}

func TestCallRefusesAnUnresolvableURI(t *testing.T) {
	err := NewMCPCaller("v0.0.0-test", nil).Call(context.Background(), "https://nope", "echo", nil, nil)
	require.ErrorIs(t, err, enginestart.ErrScheme)
}

func TestCallCannotConnectToSomethingThatIsNotAnEngine(t *testing.T) {
	err := callerOf("/bin/true", &bytes.Buffer{}).Call(context.Background(), "forge://nothing", "echo", nil, nil)
	require.ErrorContains(t, err, "connecting to engine forge://nothing")
}

func TestTheEnginesStderrReachesTheWriterItWasGiven(t *testing.T) {
	script := filepath.Join(t.TempDir(), "noisy")
	require.NoError(t, os.WriteFile(script,
		[]byte("#!/bin/sh\necho 'engine could not start' >&2\nexit 1\n"), 0o700))

	var seen bytes.Buffer

	err := callerOf(script, &seen).Call(context.Background(), "forge://noisy", "echo", nil, nil)
	require.Error(t, err)
	require.Contains(t, seen.String(), "engine could not start")
}

func TestNewMCPCallerNeverWritesToANilWriter(t *testing.T) {
	require.NotNil(t, NewMCPCaller("v", nil).stderr)
}

func TestToArgumentsCarriesEveryShapeACallerHas(t *testing.T) {
	got, err := toArguments(nil)
	require.NoError(t, err)
	require.Equal(t, map[string]any{}, got)

	got, err = toArguments(map[string]any{"n": 1})
	require.NoError(t, err)
	require.Equal(t, 1, got["n"], "a map keeps its integers")

	_, err = toArguments([]int{1})
	require.Error(t, err)

	_, err = toArguments(make(chan int))
	require.Error(t, err)
}
