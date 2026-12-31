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

package synccontroller

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/engineadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/execadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/fsadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/gitadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/repoadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/rendercontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/resolvecontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/runtimecontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/controller/toolingcontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/util/gomod"
	"github.com/alexandremahdhaoui/forge-factory/pkg/config"
	"github.com/alexandremahdhaoui/forge/pkg/engineregistry"
	"github.com/alexandremahdhaoui/forge/pkg/registrytypes"
)

const (
	ToolLanguage = "language"
	ToolRender   = "render"

	gitignoreHeader = "# forge-factory materialises these. A version is written in forge-factory.yaml."
)

var (
	ErrNotCloned = errors.New("a declared member is not cloned")
	ErrLanguage  = errors.New("an engine speaks a different language than its alias claims")
	ErrCommand   = errors.New("a command an engine asked for failed")

	ErrDiffersFromLastRender = errors.New("a rendered file differs from the last render")
	ErrNotRendered           = errors.New("forge-factory renders no such file")
	ErrNothingToTake         = errors.New("the file is not on disk")
)

func tail(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 400 {
		return "..." + s[len(s)-400:]
	}

	return s
}

type Report struct {
	Root      string                     `json:"root"`
	Written   []string                   `json:"written"`
	Ignored   []string                   `json:"ignored"`
	Locked    []string                   `json:"locked"`
	Unlocked  []string                   `json:"unlocked"`
	Notes     []string                   `json:"notes,omitempty"`
	Toolchain []toolingcontroller.Binary `json:"toolchain,omitempty"`
	Runtimes  []runtimecontroller.Pin    `json:"runtimes,omitempty"`
	Image     string                     `json:"image,omitempty"`
}

type repoWire struct {
	Name      string            `json:"name"`
	Path      string            `json:"path"`
	Languages []string          `json:"languages"`
	Identity  map[string]string `json:"identity,omitempty"`
}

type renderInput struct {
	Root         string            `json:"root"`
	Repos        []repoWire        `json:"repos"`
	Dependencies map[string]string `json:"dependencies"`
	Dev          map[string]string `json:"devDependencies"`
}

type fileWire struct {
	Path       string   `json:"path"`
	Content    string   `json:"content"`
	Gitignore  string   `json:"gitignore,omitempty"`
	AlsoIgnore []string `json:"alsoIgnore,omitempty"`
	Merged     bool     `json:"merged,omitempty"`
}

type commandWire struct {
	Dir      string            `json:"dir"`
	Command  string            `json:"command"`
	Args     []string          `json:"args,omitempty"`
	Env      map[string]string `json:"env,omitempty"`
	Optional bool              `json:"optional,omitempty"`
}

type renderOutput struct {
	Files          []fileWire    `json:"files"`
	DependencyLock []commandWire `json:"dependencyLock,omitempty"`
	Lockfiles      []string      `json:"lockfiles,omitempty"`
}

type languageOutput struct {
	Language string `json:"language"`
}

type Syncer interface {
	Sync(ctx context.Context, f config.Factory, root, only string) (Report, error)
	Lock(ctx context.Context, f config.Factory, root, only string) (Report, error)
	Take(root, file string) (TakeReport, error)
}

type TakeReport struct {
	Path   string `json:"path"`
	Backup string `json:"backup"`
}

type Controller struct {
	caller   engineadapter.Caller
	fs       fsadapter.FS
	repos    repoadapter.Reader
	runner   execadapter.Runner
	git      gitadapter.Git
	resolver resolvecontroller.Resolver
}

var _ Syncer = (*Controller)(nil)

func New(
	caller engineadapter.Caller,
	fs fsadapter.FS,
	repos repoadapter.Reader,
	runner execadapter.Runner,
	git gitadapter.Git,
	resolver resolvecontroller.Resolver,
) *Controller {
	return &Controller{caller: caller, fs: fs, repos: repos, runner: runner, git: git, resolver: resolver}
}

func (c *Controller) Sync(ctx context.Context, f config.Factory, root, only string) (Report, error) {
	members := f.Repos
	named := MembersThatABuildReads(f)
	f = restrictTo(f, only)

	if err := c.requireClones(f, root); err != nil {
		return Report{}, err
	}

	engines, err := c.enginesOf(members, root)
	if err != nil {
		return Report{}, err
	}

	report := Report{
		Root:     root,
		Written:  []string{},
		Ignored:  []string{},
		Locked:   []string{},
		Unlocked: []string{},
	}

	ignores := map[string][]string{}

	if err := c.ensureEnvrcs(f, root, &report); err != nil {
		return Report{}, err
	}

	for _, r := range f.Repos {
		ignores[r.Name] = append(ignores[r.Name], ".envrc")
	}

	var missing unregistered

	if err := c.resolveToolchain(ctx, f, root, &report, &missing); err != nil {
		return Report{}, err
	}

	rendered, err := c.renderMembers(ctx, f, root, only, &report, true, ignores, &missing)
	if err != nil {
		return Report{}, err
	}

	lockErr := c.lock(ctx, rendered.settling, &report)

	settled, err := c.recordOnDisk(root, rendered.readBack(), rendered)
	if err != nil {
		return Report{}, err
	}

	report.Notes = append(report.Notes, rendered.settledNotes(root, settled)...)

	maps.Copy(rendered.digests, settled)

	if err := c.recordGenerated(root, named, rendered.recorded(), rendered.digests, &report); err != nil {
		return Report{}, err
	}

	if len(rendered.lockfiles)+len(rendered.locksBefore) > 0 {
		if err := c.recordLockfiles(root, only, rendered, &report); err != nil {
			return Report{}, err
		}
	}

	if len(f.Engines) > 0 || len(engines) > 0 {
		changed, err := c.writeIfChanged(
			filepath.Join(root, filepath.FromSlash(EnginesPath)),
			RenderEngines(f.Engines, rendered.modules, engines))
		if err != nil {
			return Report{}, fmt.Errorf("persisting the engine registry: %w", err)
		}

		if changed {
			report.Written = append(report.Written, EnginesPath)
		}
	}

	sort.Strings(report.Written)

	for _, repo := range sortedKeys(ignores) {
		path := filepath.Join(root, repo, ".gitignore")

		changed, err := c.ensureIgnored(path, ignores[repo])
		if err != nil {
			return Report{}, err
		}

		if changed {
			report.Ignored = append(report.Ignored, path)
		}
	}

	if lockErr != nil {
		return Report{}, lockErr
	}

	if err := missing.err(); err != nil {
		return Report{}, err
	}

	return report, nil
}

func (c *Controller) requireClones(f config.Factory, root string) error {
	var absent []string

	for _, repo := range f.Repos {
		cloned, err := c.fs.Exists(filepath.Join(root, repo.Name, ".git"))
		if err != nil {
			return fmt.Errorf("inspecting the directory of %s: %w", repo.Name, err)
		}

		if !cloned {
			absent = append(absent, repo.Name)
		}
	}

	if len(absent) == 0 {
		return nil
	}

	return fmt.Errorf("%w. sync changed no file in %s. Members without a clone: %s. Run: forge-factory clone",
		ErrNotCloned, root, strings.Join(absent, ", "))
}

type unregistered []error

func (u *unregistered) absorb(err error) error {
	if !errors.Is(err, resolvecontroller.ErrUnregistered) {
		return err
	}

	*u = append(*u, err)

	return nil
}

func (u unregistered) err() error {
	if len(u) == 0 {
		return nil
	}

	return fmt.Errorf("resolving every register entry the factory names:\n%w", errors.Join(u...))
}

func (c *Controller) resolveToolchain(ctx context.Context, f config.Factory, root string, report *Report, missing *unregistered) error {
	if f.Toolchain == nil {
		return nil
	}

	for _, name := range sortedKeys(f.Toolchain.Runtimes) {
		r := f.Toolchain.Runtimes[name]

		version, err := c.trackedVersion(ctx, f, root, r.Version, r.Track, report)
		if err != nil {
			if err := missing.absorb(fmt.Errorf("resolving runtime %s: %w", name, err)); err != nil {
				return err
			}

			continue
		}

		report.Runtimes = append(report.Runtimes, runtimecontroller.Pin{
			Name: name, Version: version, Params: r.Params, Targets: r.Targets,
		})
	}

	for _, b := range f.Toolchain.Binaries {
		version, err := c.trackedVersion(ctx, f, root, b.Version, b.Track, report)
		if err != nil {
			if err := missing.absorb(fmt.Errorf("resolving toolchain binary %s: %w", b.Name, err)); err != nil {
				return err
			}

			continue
		}

		report.Toolchain = append(report.Toolchain, toolingcontroller.Binary{
			Name: b.Name, Module: b.Module, Version: version,
		})
	}

	img := f.Toolchain.Image
	if img == nil {
		return nil
	}

	version, err := c.trackedVersion(ctx, f, root, img.Version, img.Track, report)
	if err != nil {
		return missing.absorb(fmt.Errorf("resolving the toolchain image: %w", err))
	}

	report.Image = img.Ref + ":" + version

	changed, err := c.writeIfChanged(
		filepath.Join(root, filepath.FromSlash(ToolchainImagePath)),
		[]byte(report.Image+"\n"))
	if err != nil {
		return fmt.Errorf("persisting the toolchain image: %w", err)
	}

	if changed {
		report.Written = append(report.Written, ToolchainImagePath)
	}

	return nil
}

func (c *Controller) trackedVersion(ctx context.Context, f config.Factory, root, version, track string, report *Report) (string, error) {
	if track == "" {
		return version, nil
	}

	resolved, notes, err := c.resolver.ResolveTool(ctx, f, root, track)
	report.Notes = append(report.Notes, notes...)

	return resolved, err
}

func (c *Controller) Lock(ctx context.Context, f config.Factory, root, only string) (Report, error) {
	named := MembersThatABuildReads(f)
	f = restrictTo(f, only)

	report := Report{
		Root:     root,
		Written:  []string{},
		Ignored:  []string{},
		Locked:   []string{},
		Unlocked: []string{},
	}

	var missing unregistered

	rendered, err := c.renderMembers(ctx, f, root, only, &report, false, nil, &missing)
	if err != nil {
		return Report{}, err
	}

	if err := missing.err(); err != nil {
		return Report{}, err
	}

	if err := c.guardRendered(ctx, root, rendered); err != nil {
		return Report{}, err
	}

	lockErr := c.lock(ctx, rendered.commands, &report)

	entries, err := c.recordOnDisk(root, rendered.generated, rendered)
	if err != nil {
		return Report{}, err
	}

	if err := c.recordGenerated(root, named, rendered.recorded(), entries, &report); err != nil {
		return Report{}, err
	}

	if err := c.recordLockfiles(root, only, rendered, &report); err != nil {
		return Report{}, err
	}

	if lockErr != nil {
		return Report{}, lockErr
	}

	return report, nil
}

const LockManifestPath = ".forge/dependency-locks.json"

const ToolchainImagePath = ".forge/toolchain-image"

const EnginesPath = ".forge/engines.yaml"

type Module struct {
	Module  string
	Version string
}

func (c *Controller) enginesOf(members []config.Repo, root string) ([]registrytypes.Engine, error) {
	names := make([]string, 0, len(members))
	for _, member := range members {
		names = append(names, member.Name)
	}

	return engineregistry.EnginesOfMembers(names, func(name string) ([]byte, error) {
		return c.fs.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
	})
}

func RenderEngines(engines []config.Engine, modules []Module, members []registrytypes.Engine) []byte {
	var b bytes.Buffer

	b.WriteString("# Generated by forge-factory sync. DO NOT EDIT.\n")
	b.WriteString("# The factory's engines by alias: the outer ring of every member's engine\n")
	b.WriteString("# registry. A member's own forge.yaml entry wins over one here.\n")
	b.WriteString("engines:\n")

	for _, e := range engines {
		fmt.Fprintf(&b, "  - alias: %s\n    engine: %s\n", e.Alias, e.Engine)
	}

	if len(modules) > 0 {
		b.WriteString("modules:\n")
	}

	for _, m := range modules {
		fmt.Fprintf(&b, "  - module: %s\n    version: %s\n", m.Module, m.Version)
	}

	if len(members) > 0 {
		b.WriteString("members:\n")
	}

	for _, m := range members {
		fmt.Fprintf(&b, "  - name: %s\n    address: %s\n    kind: %s\n    directory: %s\n", m.Name, m.Address, m.Kind, m.Directory)
	}

	return b.Bytes()
}

func pinnedModules(declared []config.Repo, resolved []repoWire) ([]Module, error) {
	var out []Module

	for i, r := range declared {
		if r.Version == "" {
			continue
		}

		module := strings.TrimSpace(resolved[i].Identity["module"])
		if module == "" {
			return nil, fmt.Errorf("pinning %s at %s: %w: %s needs factory.module in its forge.yaml",
				r.Name, r.Version, rendercontroller.ErrIdentity, r.Name)
		}

		out = append(out, Module{Module: module, Version: r.Version})
	}

	return out, nil
}

const GeneratedManifestPath = ".forge/factory-generated.json"

func (c *Controller) writeIfChanged(target string, data []byte) (bool, error) {
	return writeIfChanged(c.fs, target, data)
}

func writeIfChanged(fs fsadapter.FS, target string, data []byte) (bool, error) {
	if existing, err := fs.ReadFile(target); err == nil && bytes.Equal(existing, data) {
		return false, nil
	}

	if err := fs.MkdirAll(filepath.Dir(target)); err != nil {
		return false, err
	}

	if err := fs.WriteFile(target, data); err != nil {
		return false, err
	}

	return true, nil
}

type lockManifest struct {
	Version int            `json:"version"`
	Locks   []RenderedFile `json:"locks"`
}

type generatedManifest struct {
	Version int            `json:"version"`
	Members []string       `json:"members,omitempty"`
	Files   []RenderedFile `json:"files"`
}

type RenderedFile struct {
	Path      string            `json:"path"`
	SHA256    string            `json:"sha256,omitempty"`
	GitSHA256 string            `json:"gitSha256,omitempty"`
	Versions  map[string]string `json:"versions,omitempty"`
}

func (f *RenderedFile) UnmarshalJSON(raw []byte) error {
	var path string
	if err := json.Unmarshal(raw, &path); err == nil {
		f.Path = path

		return nil
	}

	type plain RenderedFile

	var entry plain
	if err := json.Unmarshal(raw, &entry); err != nil {
		return fmt.Errorf("reading a rendered file entry: %w", err)
	}

	*f = RenderedFile(entry)

	return nil
}

type Record map[string]RenderedFile

func Digest(data []byte) string {
	sum := sha256.Sum256(data)

	return hex.EncodeToString(sum[:])
}

func readManifest(fs fsadapter.FS, root string) (generatedManifest, error) {
	target := filepath.Join(root, filepath.FromSlash(GeneratedManifestPath))

	exists, err := fs.Exists(target)
	if err != nil {
		return generatedManifest{}, fmt.Errorf("reading the render record at %s: %w", target, err)
	}

	if !exists {
		return generatedManifest{}, nil
	}

	raw, err := fs.ReadFile(target)
	if err != nil {
		return generatedManifest{}, fmt.Errorf("reading the render record at %s: %w", target, err)
	}

	var manifest generatedManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return generatedManifest{}, fmt.Errorf("reading the render record at %s: %w", target, err)
	}

	return manifest, nil
}

func ReadRecord(fs fsadapter.FS, root string) (Record, error) {
	manifest, err := readManifest(fs, root)
	if err != nil {
		return nil, err
	}

	out := make(Record, len(manifest.Files))
	for _, entry := range manifest.Files {
		out[entry.Path] = entry
	}

	return out, nil
}

func WriteRendered(fs fsadapter.FS, root, path string, data []byte, record Record) (string, error) {
	if _, err := guard(fs, root, path, record, nil); err != nil {
		return "", err
	}

	if err := fs.WriteFile(path, data); err != nil {
		return "", fmt.Errorf("writing %s: %w", path, err)
	}

	return Digest(data), nil
}

func (c *Controller) guard(ctx context.Context, root, path string, record Record, declared map[string]map[string]string) error {
	content, refusal := guard(c.fs, root, path, record, declared)
	if !errors.Is(refusal, ErrDiffersFromLastRender) {
		return refusal
	}

	committed, err := DigestInGit(ctx, c.git, root, relative(root, path))
	if err != nil {
		return err
	}

	if Digest(content) == committed {
		return nil
	}

	return refusal
}

func guard(fs fsadapter.FS, root, path string, record Record, declared map[string]map[string]string) ([]byte, error) {
	recorded := record[relative(root, path)]

	if modules, merged := declared[path]; merged {
		return guardDeclaredVersions(fs, root, path, recorded.Versions, modules)
	}

	return guardWholeFile(fs, root, path, recorded.SHA256)
}

func guardWholeFile(fs fsadapter.FS, root, path, recorded string) ([]byte, error) {
	if recorded == "" {
		return nil, nil
	}

	existing, found, err := beforeRendering(fs, path)
	if err != nil || !found || Digest(existing) == recorded {
		return existing, err
	}

	return existing, handEditedError(root, path)
}

func guardDeclaredVersions(fs fsadapter.FS, root, path string, recorded, declared map[string]string) ([]byte, error) {
	if len(recorded) == 0 {
		return nil, nil
	}

	existing, onDisk, err := requiresBeforeRendering(fs, path)
	if err != nil {
		return nil, err
	}

	var older, newer []string

	for _, module := range sortedKeys(recorded) {
		if !differsFromRecordAndDeclaration(module, onDisk, recorded, declared) {
			continue
		}

		line := fmt.Sprintf("  %s: the record holds %s, the copy on disk requires %s, forge-factory.yaml declares %s",
			module, recorded[module], onDisk[module], declared[module])

		if resolvecontroller.CompareVersions(onDisk[module], declared[module]) < 0 {
			older = append(older, line)
		} else {
			newer = append(newer, line)
		}
	}

	rel := relative(root, path)

	switch {
	case len(older) > 0:
		return existing, declaredVersionMovedError(rel, older,
			"Put the declared version of each module above into "+rel+". A lower declaration would change every member.")
	case len(newer) > 0:
		return existing, declaredVersionMovedError(rel, newer,
			"Raise the declaration of each module above in forge-factory.yaml to the version the copy on disk requires.")
	default:
		return existing, nil
	}
}

func differsFromRecordAndDeclaration(module string, onDisk, recorded, declared map[string]string) bool {
	version, required := onDisk[module]
	now, stillDeclared := declared[module]

	return stillDeclared && required && version != recorded[module] && version != now
}

func requiresBeforeRendering(fs fsadapter.FS, path string) ([]byte, map[string]string, error) {
	existing, found, err := beforeRendering(fs, path)
	if err != nil || !found {
		return nil, nil, err
	}

	onDisk, err := gomod.Requires(string(existing))
	if err != nil {
		return nil, nil, fmt.Errorf("reading the declared versions of %s before rendering over it: %w", path, err)
	}

	return existing, onDisk, nil
}

func (r rendering) settledNotes(root string, settled Record) []string {
	var notes []string

	for _, path := range sortedKeys(r.before) {
		rel := relative(root, path)

		for _, module := range sortedKeys(r.declared[path]) {
			declared := r.declared[path][module]
			before, wasRequired := r.before[path][module]
			after, isRequired := settled[rel].Versions[module]

			switch {
			case !isRequired:
			case after != declared:
				notes = append(notes, fmt.Sprintf(
					"%s: the declared version of %s is stale. forge-factory.yaml declares %s and the tidy that settles %s raised it to %s. Set %s to %s in forge-factory.yaml.",
					rel, module, declared, filepath.Base(path), after, module, after))
			case wasRequired && before != after:
				notes = append(notes, fmt.Sprintf("%s: the sync moved %s from %s on disk to %s, the version forge-factory declares",
					rel, module, before, after))
			}
		}
	}

	return notes
}

func beforeRendering(fs fsadapter.FS, path string) ([]byte, bool, error) {
	exists, err := fs.Exists(path)
	if err != nil {
		return nil, false, fmt.Errorf("inspecting %s before rendering over it: %w", path, err)
	}

	if !exists {
		return nil, false, nil
	}

	existing, err := fs.ReadFile(path)
	if err != nil {
		return nil, false, fmt.Errorf("reading %s before rendering over it: %w", path, err)
	}

	return existing, true, nil
}

func declaredVersionMovedError(rel string, differing []string, advice string) error {
	return fmt.Errorf(
		"%w: %s\n"+
			"forge-factory declares the version of each module below. The copy on disk requires a version that is neither the recorded one nor the declared one.\n"+
			"%s\n"+
			"Nothing was written.\n"+
			"%s\n"+
			"Then run: forge-factory sync",
		ErrDiffersFromLastRender, rel, strings.Join(differing, "\n"), advice)
}

func handEditedError(root, path string) error {
	rel := relative(root, path)

	return fmt.Errorf(
		"%w: %s\n"+
			"forge-factory renders this file, and the copy on disk is not the one it last wrote.\n"+
			"Somebody edited it by hand. Writing the render would lose that edit, so nothing was written.\n"+
			"Two ways forward.\n"+
			"  Keep the edit. Move it into the factory repo, under workspace/, then sync again.\n"+
			"  Take the render, and keep the file on disk as %s.bak. Run: forge-factory take %s",
		ErrDiffersFromLastRender, rel, rel, rel)
}

func WriteRecord(fs fsadapter.FS, root string, paths []string, entries Record) (string, bool, error) {
	before, err := readManifest(fs, root)
	if err != nil {
		return "", false, err
	}

	return writeRecord(fs, root, before.Members, paths, entries)
}

func writeRecord(fs fsadapter.FS, root string, members, paths []string, entries Record) (string, bool, error) {
	previous, err := ReadRecord(fs, root)
	if err != nil {
		return "", false, err
	}

	seen := map[string]bool{}
	manifest := generatedManifest{Version: 1, Members: members, Files: []RenderedFile{}}

	for _, path := range paths {
		rel := relative(root, path)
		if rel == "" || seen[rel] {
			continue
		}

		seen[rel] = true

		entry, known := entries[rel]
		if !known {
			entry = previous[rel]
		}

		entry.Path = rel
		manifest.Files = append(manifest.Files, entry)
	}

	sort.Slice(manifest.Files, func(i, j int) bool {
		return manifest.Files[i].Path < manifest.Files[j].Path
	})

	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return "", false, fmt.Errorf("recording the render of %s: %w", root, err)
	}

	target := filepath.Join(root, filepath.FromSlash(GeneratedManifestPath))
	data := append(raw, '\n')

	if existing, err := fs.ReadFile(target); err == nil && bytes.Equal(existing, data) {
		return target, false, nil
	}

	if err := fs.WriteFile(target, data); err != nil {
		return "", false, fmt.Errorf("recording the render of %s: %w", root, err)
	}

	return target, true, nil
}

func (c *Controller) guardRendered(ctx context.Context, root string, rendered rendering) error {
	record, err := ReadRecord(c.fs, root)
	if err != nil {
		return err
	}

	for _, path := range rendered.generated {
		if err := c.guard(ctx, root, path, record, rendered.declared); err != nil {
			return err
		}
	}

	return nil
}

func (c *Controller) recordOnDisk(root string, paths []string, rendered rendering) (Record, error) {
	out := Record{}

	for _, path := range paths {
		exists, err := c.fs.Exists(path)
		if err != nil {
			return nil, fmt.Errorf("inspecting %s as the lock left it: %w", path, err)
		}

		if !exists {
			continue
		}

		raw, err := c.fs.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("reading %s as the lock left it: %w", path, err)
		}

		entry, err := rendered.entryOf(path, raw)
		if err != nil {
			return nil, err
		}

		out[relative(root, path)] = entry
	}

	return out, nil
}

func (r rendering) entryOf(path string, raw []byte) (RenderedFile, error) {
	modules, merged := r.declared[path]
	if !merged {
		return r.entry(path, raw), nil
	}

	requires, err := gomod.Requires(string(raw))
	if err != nil {
		return RenderedFile{}, fmt.Errorf("reading the declared versions of %s as the lock left it: %w", path, err)
	}

	versions := map[string]string{}

	for module := range modules {
		if version, required := requires[module]; required {
			versions[module] = version
		}
	}

	return RenderedFile{Versions: versions}, nil
}

func (c *Controller) recordGenerated(root string, members, paths []string, entries Record, report *Report) error {
	target, changed, err := writeRecord(c.fs, root, members, paths, entries)
	if err != nil {
		return err
	}

	if changed {
		report.Written = append(report.Written, target)
	}

	return nil
}

func (c *Controller) recordLockfiles(root, only string, rendered rendering, report *Report) error {
	locks := Record{}

	partial := only != "" || len(rendered.carried) > 0

	for path, lock := range rendered.locksBefore {
		if partial && !slices.Contains(rendered.lockfiles, filepath.Join(root, filepath.FromSlash(path))) {
			locks[path] = lock
		}
	}

	report.Notes = append(report.Notes, rendered.notesOnUnknownFiles(root)...)

	for _, path := range rendered.lockfiles {
		exists, err := c.fs.Exists(path)
		if err != nil {
			return fmt.Errorf("recording lockfile %s: %w", path, err)
		}

		if !exists {
			report.Notes = append(report.Notes,
				fmt.Sprintf("no lockfile at %s; it is not recorded", relative(root, path)))

			continue
		}

		raw, err := c.fs.ReadFile(path)
		if err != nil {
			return fmt.Errorf("recording lockfile %s: %w", path, err)
		}

		locks[relative(root, path)] = rendered.entry(path, raw)
	}

	changed, err := WriteLocks(c.fs, root, locks)
	if err != nil {
		return err
	}

	if changed {
		report.Written = append(report.Written, filepath.Join(root, filepath.FromSlash(LockManifestPath)))
	}

	return nil
}

func WriteLocks(fs fsadapter.FS, root string, locks Record) (bool, error) {
	manifest := lockManifest{Version: 1, Locks: []RenderedFile{}}

	for _, path := range sortedKeys(locks) {
		lock := locks[path]
		lock.Path = path
		manifest.Locks = append(manifest.Locks, lock)
	}

	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return false, fmt.Errorf("recording lockfiles: %w", err)
	}

	changed, err := writeIfChanged(fs, filepath.Join(root, filepath.FromSlash(LockManifestPath)), append(raw, '\n'))
	if err != nil {
		return false, fmt.Errorf("recording lockfiles: %w", err)
	}

	return changed, nil
}

func (c *Controller) Take(root, file string) (TakeReport, error) {
	path := file
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, filepath.FromSlash(file))
	}

	rel := relative(root, path)

	record, err := ReadRecord(c.fs, root)
	if err != nil {
		return TakeReport{}, err
	}

	if _, known := record[rel]; !known {
		return TakeReport{}, fmt.Errorf(
			"%w: %s\n"+
				"take gives a rendered file back to forge-factory, and %s is not one it rendered.\n"+
				"Every file it rendered is listed in %s",
			ErrNotRendered, rel, rel, GeneratedManifestPath)
	}

	exists, err := c.fs.Exists(path)
	if err != nil {
		return TakeReport{}, fmt.Errorf("inspecting %s before taking it: %w", rel, err)
	}

	if !exists {
		return TakeReport{}, fmt.Errorf(
			"%w: %s\n"+
				"take backs a file up before the render replaces it, and there is nothing there to back up.\n"+
				"Run: forge-factory sync",
			ErrNothingToTake, rel)
	}

	existing, err := c.fs.ReadFile(path)
	if err != nil {
		return TakeReport{}, fmt.Errorf("reading %s before taking it: %w", rel, err)
	}

	backup, err := freeBackup(c.fs, path)
	if err != nil {
		return TakeReport{}, err
	}

	if err := c.fs.WriteFile(backup, existing); err != nil {
		return TakeReport{}, fmt.Errorf("backing %s up to %s: %w", rel, relative(root, backup), err)
	}

	delete(record, rel)

	paths := make([]string, 0, len(record))
	for name := range record {
		paths = append(paths, name)
	}

	if _, _, err := WriteRecord(c.fs, root, paths, record); err != nil {
		return TakeReport{}, err
	}

	return TakeReport{Path: rel, Backup: relative(root, backup)}, nil
}

func freeBackup(fs fsadapter.FS, path string) (string, error) {
	for n := 1; ; n++ {
		candidate := backupName(path, n)

		taken, err := fs.Exists(candidate)
		if err != nil {
			return "", fmt.Errorf("looking for a free backup name beside %s: %w", path, err)
		}

		if !taken {
			return candidate, nil
		}
	}
}

func backupName(path string, n int) string {
	if n == 1 {
		return path + ".bak"
	}

	return fmt.Sprintf("%s.bak.%d", path, n)
}

func relative(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return path
	}

	return filepath.ToSlash(rel)
}

func (c *Controller) renderMembers(
	ctx context.Context,
	f config.Factory,
	root, only string,
	report *Report,
	write bool,
	ignores map[string][]string,
	missing *unregistered,
) (rendering, error) {
	resolved, err := c.resolve(f, root)
	if err != nil {
		return rendering{}, err
	}

	modules, err := pinnedModules(f.Repos, resolved)
	if err != nil {
		return rendering{}, err
	}

	record, err := ReadRecord(c.fs, root)
	if err != nil {
		return rendering{}, err
	}

	locksBefore, err := ReadLocks(c.fs, root)
	if err != nil {
		return rendering{}, err
	}

	out := rendering{
		modules:  modules,
		digests:  Record{},
		declared: map[string]map[string]string{},
		before:   map[string]map[string]string{},

		locksBefore: locksBefore,
		origins:     map[string]origin{},
	}

	if only != "" {
		out.carried = recordedPaths(root, record)
	}

	var (
		unrecorded []string
		accepted   []fileWire
	)

	for _, language := range f.Languages() {
		uri, ok := f.EngineFor(language)
		if !ok {
			return rendering{}, fmt.Errorf("no engine is registered for %q", language)
		}

		if err := c.checkLanguage(ctx, uri, language, resolved); err != nil {
			return rendering{}, err
		}

		known := len(*missing)

		deps, depNotes, err := c.resolver.Resolve(ctx, f, root, language, f.DependenciesFor(language))
		if err != nil {
			if err := missing.absorb(fmt.Errorf("resolving %s dependencies: %w", language, err)); err != nil {
				return rendering{}, err
			}
		}

		dev, devNotes, err := c.resolver.Resolve(ctx, f, root, language, f.DevFor(language))
		if err != nil {
			if err := missing.absorb(fmt.Errorf("resolving %s devDependencies: %w", language, err)); err != nil {
				return rendering{}, err
			}
		}

		if len(*missing) > known {
			report.Notes = append(report.Notes, depNotes...)
			report.Notes = append(report.Notes, devNotes...)
			out.carried = recordedPaths(root, record)

			continue
		}

		members, err := c.resolver.ResolveMembers(ctx, f, root, language)
		if err != nil {
			return rendering{}, fmt.Errorf("resolving %s member modules: %w", language, err)
		}

		required, err := c.internalRequires(resolved, language)
		if err != nil {
			return rendering{}, err
		}

		for name, version := range members {
			if _, declared := deps[name]; declared {
				continue
			}

			if !required[name] {
				continue
			}

			deps[name] = version
			report.Notes = append(report.Notes, fmt.Sprintf(
				"%s:%s pinned to %s by the register's internal track", language, name, version))
		}

		report.Notes = append(report.Notes, depNotes...)
		report.Notes = append(report.Notes, devNotes...)

		in := renderInput{
			Root:         root,
			Repos:        resolved,
			Dependencies: deps,
			Dev:          dev,
		}

		var engine renderOutput

		if err := c.caller.Call(ctx, uri, ToolRender, in, &engine); err != nil {
			return rendering{}, fmt.Errorf("rendering %s: %w", language, err)
		}

		for _, file := range engine.Files {
			if only != "" && !underMemberOrRoot(root, only, file.Path) {
				continue
			}

			out.generated = append(out.generated, file.Path)

			if file.Merged {
				out.declared[file.Path] = deps

				continue
			}

			if write {
				out.origins[file.Path], err = c.originOfARender(ctx, root, file.Path)
			} else {
				out.origins[file.Path], err = c.originOf(ctx, root, file.Path, record[relative(root, file.Path)])
			}

			if err != nil {
				return rendering{}, err
			}
		}

		for _, lf := range engine.Lockfiles {
			if only != "" && !underMemberOrRoot(root, only, lf) {
				continue
			}

			if out.origins[lf], err = c.originOf(ctx, root, lf, locksBefore[relative(root, lf)]); err != nil {
				return rendering{}, err
			}

			out.lockfiles = append(out.lockfiles, lf)
		}

		changed := map[string]bool{}

		if write {
			for _, file := range engine.Files {
				if only != "" && !underMemberOrRoot(root, only, file.Path) {
					continue
				}

				data := []byte(file.Content)

				if dir, ok := deepestHolder(engine.DependencyLock, file.Path); ok && c.differsOnDisk(file.Path, data) {
					changed[dir] = true
				}

				if file.Merged {
					_, onDisk, err := requiresBeforeRendering(c.fs, file.Path)
					if err != nil {
						return rendering{}, err
					}

					out.before[file.Path] = onDisk
				}

				if err := c.guard(ctx, root, file.Path, record, out.declared); err != nil && c.differsOnDisk(file.Path, data) {
					return rendering{}, err
				}

				if !file.Merged {
					keep, err := c.mayHoldAChangeOfAPerson(ctx, root, file.Path, data, record[relative(root, file.Path)])
					if err != nil {
						return rendering{}, err
					}

					if keep {
						unrecorded = append(unrecorded, file.Path)
					}
				}

				accepted = append(accepted, file)
			}
		}

		for _, cmd := range engine.DependencyLock {
			if only != "" && cmd.Dir != filepath.Join(root, only) && cmd.Dir != root {
				continue
			}

			out.commands = append(out.commands, cmd)

			if changed[cmd.Dir] {
				out.settling = append(out.settling, cmd)
			}
		}
	}

	if err := c.refuseUnrecorded(root, unrecorded); err != nil {
		return rendering{}, err
	}

	return out, c.writeFiles(root, accepted, out, report, ignores)
}

func (c *Controller) writeFiles(root string, files []fileWire, out rendering, report *Report, ignores map[string][]string) error {
	for _, file := range files {
		data := []byte(file.Content)

		if err := c.fs.WriteFile(file.Path, data); err != nil {
			return fmt.Errorf("writing %s: %w", file.Path, err)
		}

		if !file.Merged {
			out.digests[relative(root, file.Path)] = out.entry(file.Path, data)
		}

		report.Written = append(report.Written, file.Path)

		if file.Gitignore != "" {
			ignores[file.Gitignore] = append(
				ignores[file.Gitignore],
				append([]string{filepath.Base(file.Path)}, file.AlsoIgnore...)...)
		}
	}

	return nil
}

type rendering struct {
	modules   []Module
	commands  []commandWire
	settling  []commandWire
	lockfiles []string
	generated []string
	carried   []string
	digests   Record
	declared  map[string]map[string]string
	before    map[string]map[string]string

	locksBefore Record
	origins     map[string]origin
}

func (r rendering) recorded() []string {
	return slices.Concat(r.generated, r.lockfiles, r.carried)
}

func (r rendering) readBack() []string {
	out := []string{}

	for _, path := range r.generated {
		_, merged := r.declared[path]

		if merged || slices.ContainsFunc(r.settling, func(cmd commandWire) bool { return under(cmd.Dir, path) }) {
			out = append(out, path)
		}
	}

	return out
}

func deepestHolder(commands []commandWire, path string) (string, bool) {
	deepest := ""

	for _, cmd := range commands {
		if under(cmd.Dir, path) && len(cmd.Dir) > len(deepest) {
			deepest = cmd.Dir
		}
	}

	return deepest, deepest != ""
}

func under(dir, path string) bool {
	return strings.HasPrefix(path, dir+string(filepath.Separator))
}

func (c *Controller) differsOnDisk(path string, data []byte) bool {
	existing, err := c.fs.ReadFile(path)

	return err != nil || !bytes.Equal(existing, data)
}

func recordedPaths(root string, record Record) []string {
	out := make([]string, 0, len(record))
	for rel := range record {
		out = append(out, filepath.Join(root, filepath.FromSlash(rel)))
	}

	return out
}

func underMemberOrRoot(root, only, path string) bool {
	if under(filepath.Join(root, only), path) {
		return true
	}

	return filepath.Dir(path) == filepath.Clean(root)
}

func (c *Controller) internalRequires(repos []repoWire, language string) (map[string]bool, error) {
	out := map[string]bool{}

	if language != "go" {
		return out, nil
	}

	for _, r := range repos {
		if !slices.Contains(r.Languages, language) {
			continue
		}

		path := filepath.Join(r.Path, "go.mod")

		raw, err := c.fs.ReadFile(path)
		if err != nil {
			continue
		}

		requires, err := gomod.Requires(string(raw))
		if err != nil {
			return nil, fmt.Errorf("reading the requires of %s: %w", path, err)
		}

		for module := range requires {
			out[module] = true
		}
	}

	return out, nil
}

const (
	envrcBegin = "# BEGIN forge-factory"
	envrcEnd   = "# END forge-factory"
)

func (c *Controller) ensureEnvrcs(f config.Factory, root string, report *Report) error {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return fmt.Errorf("resolving the workspace root: %w", err)
	}

	envFile := filepath.Join(absRoot, filepath.FromSlash(runtimecontroller.EnvPath))
	block := fmt.Sprintf("%s\nexport PATH=\"%s:$PATH\"\nif [ -f %q ]; then . %q; fi\n%s\n",
		envrcBegin, filepath.Join(absRoot, ".forge", "bin"), envFile, envFile, envrcEnd)

	for _, r := range f.Repos {
		envrc := filepath.Join(root, r.Name, ".envrc")

		var content string

		if ok, _ := c.fs.Exists(envrc); ok {
			raw, err := c.fs.ReadFile(envrc)
			if err != nil {
				return fmt.Errorf("reading %s: %w", envrc, err)
			}

			content = string(raw)
		}

		next := withEnvrcBlock(content, block)
		if next == content {
			continue
		}

		if err := c.fs.WriteFile(envrc, []byte(next)); err != nil {
			return fmt.Errorf("writing %s: %w", envrc, err)
		}

		report.Written = append(report.Written, envrc)
	}

	return nil
}

func withEnvrcBlock(content, block string) string {
	begin := strings.Index(content, envrcBegin)
	if begin >= 0 {
		if end := strings.Index(content[begin:], envrcEnd); end >= 0 {
			tail := begin + end + len(envrcEnd)
			if strings.HasPrefix(content[tail:], "\n") {
				tail++
			}

			return content[:begin] + block + content[tail:]
		}
	}

	if content == "" {
		return block
	}

	if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}

	return block + content
}

func restrictTo(f config.Factory, only string) config.Factory {
	if only == "" {
		return f
	}

	repos := []config.Repo{}

	for _, r := range f.Repos {
		if r.Name == only {
			repos = append(repos, r)
		}
	}

	f.Repos = repos

	return f
}

func (c *Controller) lock(ctx context.Context, commands []commandWire, report *Report) error {
	for _, cmd := range commands {
		what := cmd.Command + " " + strings.Join(cmd.Args, " ") + " in " + cmd.Dir

		result, err := c.runner.RunEnv(
			ctx, cmd.Dir, cmd.Env, c.workspaceToolchainCommand(report.Root, cmd.Command), cmd.Args...)

		if err == nil && result.ExitCode != 0 {
			err = fmt.Errorf("%w: exit %d: %s", ErrCommand, result.ExitCode, tail(result.Stderr))
		}

		if err != nil {
			if !cmd.Optional {
				return fmt.Errorf("running %s: %w", what, err)
			}

			report.Unlocked = append(report.Unlocked, what+": "+err.Error())

			continue
		}

		report.Locked = append(report.Locked, what)
	}

	return nil
}

func (c *Controller) workspaceToolchainCommand(root, name string) string {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return name
	}

	provisioned := filepath.Join(absRoot, ".forge", "bin", name)
	if held, _ := c.fs.Exists(provisioned); !held {
		return name
	}

	return provisioned
}

func (c *Controller) checkLanguage(
	ctx context.Context,
	uri, alias string,
	repos []repoWire,
) error {
	var out languageOutput

	in := renderInput{
		Repos:        repos,
		Dependencies: map[string]string{},
		Dev:          map[string]string{},
	}

	if err := c.caller.Call(ctx, uri, ToolLanguage, in, &out); err != nil {
		return fmt.Errorf("asking %q what language it speaks: %w", alias, err)
	}

	if out.Language != alias {
		return fmt.Errorf("%w: %q is registered as %q but speaks %q",
			ErrLanguage, uri, alias, out.Language)
	}

	return nil
}

func (c *Controller) resolve(f config.Factory, root string) ([]repoWire, error) {
	out := make([]repoWire, 0, len(f.Repos))

	for _, r := range f.Repos {
		path := filepath.Join(root, r.Name)

		identity, err := c.repos.Identity(path)
		if err != nil {
			return nil, err
		}

		out = append(out, repoWire{
			Name:      r.Name,
			Path:      path,
			Languages: r.Languages,
			Identity:  identity,
		})
	}

	return out, nil
}

func (c *Controller) ensureIgnored(path string, names []string) (bool, error) {
	existing := ""

	exists, err := c.fs.Exists(path)
	if err != nil {
		return false, err
	}

	if exists {
		raw, err := c.fs.ReadFile(path)
		if err != nil {
			return false, err
		}

		existing = string(raw)
	}

	present := map[string]bool{}
	for _, line := range strings.Split(existing, "\n") {
		present[strings.TrimSpace(line)] = true
	}

	var missing []string

	for _, name := range names {
		entry := "/" + name

		if !present[entry] {
			missing = append(missing, entry)
			present[entry] = true
		}
	}

	if len(missing) == 0 {
		return false, nil
	}

	sort.Strings(missing)

	var b strings.Builder

	b.WriteString(existing)

	if existing != "" && !strings.HasSuffix(existing, "\n") {
		b.WriteString("\n")
	}

	if !strings.Contains(existing, gitignoreHeader) {
		b.WriteString("\n" + gitignoreHeader + "\n")
	}

	for _, entry := range missing {
		b.WriteString(entry + "\n")
	}

	if err := c.fs.WriteFile(path, []byte(b.String())); err != nil {
		return false, err
	}

	return true, nil
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}

	sort.Strings(out)

	return out
}
