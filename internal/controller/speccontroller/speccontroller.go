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

package speccontroller

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/alexandremahdhaoui/forge-factory/internal/util/address"
	"github.com/alexandremahdhaoui/forge-factory/pkg/config"
)

var (
	ErrNotFound  = errors.New("no dependency by that name is declared")
	ErrAmbiguous = errors.New("more than one language declares that dependency")
	ErrExists    = errors.New("a repo by that name is already a member")
	ErrURLExists = errors.New("a repo with that url is already a member")
	ErrNoRepos   = errors.New("the factory declares no repos list to append to")
)

type Edit struct {
	Line int
	Was  string
	Now  string
}

var depLine = regexp.MustCompile(`^(\s+)("?)([^"\s][^:]*?)("?):\s*(.*?)\s*$`)

func Bump(raw []byte, dep, version string) ([]byte, Edit, error) {
	language, name := split(dep)

	lines := strings.Split(string(raw), "\n")

	var (
		matches []int
		inDeps  bool
		current string
	)

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)

		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}

		if !strings.HasPrefix(line, " ") {
			inDeps = trimmed == "dependencies:"
			current = ""

			continue
		}

		if !inDeps {
			continue
		}

		m := depLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}

		if len(m[1]) <= 2 {
			current = m[3]

			continue
		}

		if m[3] != name {
			continue
		}

		if language != "" && current != language {
			continue
		}

		matches = append(matches, i)
	}

	switch len(matches) {
	case 0:
		return nil, Edit{}, fmt.Errorf("bumping %q: %w", dep, ErrNotFound)
	case 1:
	default:
		return nil, Edit{}, fmt.Errorf("bumping %q: %w", dep, ErrAmbiguous)
	}

	at := matches[0]
	m := depLine.FindStringSubmatch(lines[at])
	was := lines[at]
	now := fmt.Sprintf("%s%s%s%s: %s", m[1], m[2], m[3], m[4], quote(version))

	lines[at] = now

	out := []byte(strings.Join(lines, "\n"))

	if _, err := config.Parse(out); err != nil {
		return nil, Edit{}, fmt.Errorf("bumping %q: %w", dep, err)
	}

	return out, Edit{Line: at + 1, Was: was, Now: now}, nil
}

func PrunePins(raw []byte, deps []string) ([]byte, []Edit, error) {
	f, err := config.Parse(raw)
	if err != nil {
		return nil, nil, err
	}

	lines := strings.Split(string(raw), "\n")
	edits := []Edit{}

	for _, dep := range deps {
		language, name := split(dep)

		d, ok := f.Dependencies[language][name]
		if !ok {
			d, ok = f.Dev[language][name]
		}

		if !ok {
			return nil, nil, fmt.Errorf("pruning %q: %w", dep, ErrNotFound)
		}

		d.Pin, d.Mode, d.Reason, d.Expires = "", "", "", ""

		val, err := json.Marshal(d)
		if err != nil {
			return nil, nil, fmt.Errorf("pruning %q: %w", dep, err)
		}

		at := findDep(lines, language, name)
		if at < 0 {
			return nil, nil, fmt.Errorf("pruning %q: %w", dep, ErrNotFound)
		}

		m := depLine.FindStringSubmatch(lines[at])
		was := lines[at]
		now := fmt.Sprintf("%s%s%s%s: %s", m[1], m[2], m[3], m[4], string(val))
		lines[at] = now

		edits = append(edits, Edit{Line: at + 1, Was: was, Now: now})
	}

	out := []byte(strings.Join(lines, "\n"))

	if _, err := config.Parse(out); err != nil {
		return nil, nil, fmt.Errorf("pruning pins: %w", err)
	}

	return out, edits, nil
}

func findDep(lines []string, language, name string) int {
	var (
		inDeps  bool
		current string
	)

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)

		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}

		if !strings.HasPrefix(line, " ") {
			inDeps = trimmed == "dependencies:" || trimmed == "devDependencies:"
			current = ""

			continue
		}

		if !inDeps {
			continue
		}

		m := depLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}

		if len(m[1]) <= 2 {
			current = m[3]

			continue
		}

		if m[3] == name && current == language {
			return i
		}
	}

	return -1
}

func Add(raw []byte, repo config.Repo) ([]byte, Edit, error) {
	f, err := config.Parse(raw)
	if err != nil {
		return nil, Edit{}, err
	}

	for _, r := range f.Repos {
		if r.Name == repo.Name {
			return nil, Edit{}, fmt.Errorf("adding %q: %w", repo.Name, ErrExists)
		}

		if SameRepository(r.URL, repo.URL) {
			return nil, Edit{}, fmt.Errorf("adding %q: %w: %s is the url of %q", repo.Name, ErrURLExists, address.Remote(r.URL), r.Name)
		}
	}

	lines := strings.Split(string(raw), "\n")

	at := lastRepoLine(lines)
	if at < 0 {
		return nil, Edit{}, fmt.Errorf("adding %q: %w", repo.Name, ErrNoRepos)
	}

	merged := append([]string{}, lines[:at+1]...)
	merged = append(merged, linesOf(repo, repo.URL)...)
	merged = append(merged, lines[at+1:]...)

	out := []byte(strings.Join(merged, "\n"))

	if _, err := config.Parse(out); err != nil {
		return nil, Edit{}, fmt.Errorf("adding %q: %w", repo.Name, err)
	}

	shown := linesOf(repo, address.WithoutLogin(repo.URL))

	return out, Edit{Line: at + 2, Now: strings.Join(shown, "\n")}, nil
}

func linesOf(repo config.Repo, url string) []string {
	lines := []string{"  - name: " + repo.Name, "    url: " + quote(url)}

	if len(repo.Languages) > 0 {
		lines = append(lines, fmt.Sprintf("    languages: [%s]", strings.Join(repo.Languages, ", ")))
	}

	return lines
}

func SameRepository(a, b string) bool {
	return hostAndPath(a) == hostAndPath(b)
}

func hostAndPath(url string) string {
	url = strings.TrimSuffix(strings.TrimRight(url, "/"), ".git")

	if _, rest, found := strings.Cut(url, "://"); found {
		url = rest
	} else if host, path, found := strings.Cut(url, ":"); found && !strings.Contains(host, "/") {
		url = host + "/" + strings.TrimPrefix(path, "/")
	}

	if user, rest, found := strings.Cut(url, "@"); found && !strings.Contains(user, "/") {
		url = rest
	}

	return url
}

func lastRepoLine(lines []string) int {
	start := -1

	for i, line := range lines {
		if strings.TrimSpace(line) == "repos:" && !strings.HasPrefix(line, " ") {
			start = i

			break
		}
	}

	if start < 0 {
		return -1
	}

	last := start

	for i := start + 1; i < len(lines); i++ {
		line := lines[i]

		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}

		if !strings.HasPrefix(line, " ") {
			break
		}

		last = i
	}

	return last
}

func Dependencies(f config.Factory) []string {
	out := []string{}

	for language, deps := range f.Dependencies {
		for name := range deps {
			out = append(out, language+":"+name)
		}
	}

	sort.Strings(out)

	return out
}

func split(dep string) (language, name string) {
	if i := strings.Index(dep, ":"); i > 0 {
		return dep[:i], dep[i+1:]
	}

	return "", dep
}

func quote(v string) string {
	if v == "" {
		return `""`
	}

	if strings.ContainsAny(v, `"'`) {
		return v
	}

	if strings.IndexFunc(v, func(r rune) bool { return r < '0' || r > '9' }) < 0 {
		return `"` + v + `"`
	}

	if strings.Count(v, ".") == 1 && strings.IndexFunc(v, func(r rune) bool {
		return r != '.' && (r < '0' || r > '9')
	}) < 0 {
		return `"` + v + `"`
	}

	return v
}
