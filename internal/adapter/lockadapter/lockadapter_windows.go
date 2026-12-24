//go:build windows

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

package lockadapter

// Flock is a no-op on windows: the cache race this guards against is a
// posix-runner concern, and the toolchain's distribution targets linux.
type Flock struct{}

var _ Locker = (*Flock)(nil)

func New() *Flock { return &Flock{} }

func (f *Flock) Lock(string) (func(), error) { return func() {}, nil }
