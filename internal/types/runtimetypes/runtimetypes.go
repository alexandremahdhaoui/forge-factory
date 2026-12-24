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

package runtimetypes

type Input struct {
	Runtime string
	Version string
	OS      string
	Arch    string
	Params  map[string]string
	Targets []string
}

type Pick struct {
	From string
	At   string
}

type Artifact struct {
	URL    string
	SHA256 string
	Unpack string
	Strip  int
	Picks  []Pick
}

type Prerequisite struct {
	Name   string
	Reason string
	Verify string
}

type Description struct {
	Runtime       string
	Version       string
	Artifacts     []Artifact
	Bins          []string
	Env           map[string]string
	Prerequisites []Prerequisite
	Provides      []string
}
