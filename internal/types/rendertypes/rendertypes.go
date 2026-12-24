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

package rendertypes

type Repo struct {
	Name      string
	Path      string
	Languages []string
	Identity  map[string]string
}

type Input struct {
	Root         string
	Repos        []Repo
	Dependencies map[string]string
	Dev          map[string]string
}

type Command struct {
	Dir      string
	Command  string
	Args     []string
	Env      map[string]string
	Optional bool
}

type Output struct {
	Files          []File
	DependencyLock []Command
	Lockfiles      []string
}

type File struct {
	Path       string
	Content    string
	Gitignore  string
	AlsoIgnore []string
	Merged     bool
}

func (r Repo) Speaks(language string) bool {
	for _, l := range r.Languages {
		if l == language {
			return true
		}
	}

	return false
}
