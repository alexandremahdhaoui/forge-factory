#!/bin/sh

# Copyright 2026 Alexandre Mahdhaoui
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

set -eu

TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

cp go.mod go.sum "$TMP/"

if ! GOWORK=off GOFLAGS= go build ./... >"$TMP/build.log" 2>&1; then
    echo "this repo does not build as a lone checkout" >&2
    echo "forge-factory is what materialises go.work, so it is the one repo that must" >&2
    echo "build without one. Everything else is built from a synced workspace." >&2
    head -10 "$TMP/build.log" >&2
    exit 1
fi

GOWORK=off go mod tidy >/dev/null 2>&1

if ! cmp -s go.mod "$TMP/go.mod" || ! cmp -s go.sum "$TMP/go.sum"; then
    diff -u "$TMP/go.mod" go.mod >&2 || true
    diff -u "$TMP/go.sum" go.sum >&2 || true
    cp "$TMP/go.mod" go.mod
    cp "$TMP/go.sum" go.sum
    echo "go.mod or go.sum is not tidy. run: GOWORK=off go mod tidy" >&2
    exit 1
fi

echo "builds and resolves as a lone checkout, and go.mod and go.sum are tidy"
