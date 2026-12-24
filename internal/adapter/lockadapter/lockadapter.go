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

// Package lockadapter serializes cross-process access to shared cache
// state. One advisory file lock per key: two processes touching the same
// mirror or run root - this workspace's, a second workspace's, or an
// orphaned child's - wait on each other instead of racing on git refs.
package lockadapter

// Locker takes a blocking exclusive lock keyed by a path and answers the
// release. Declared here, in the package that implements it.
type Locker interface {
	Lock(path string) (func(), error)
}
