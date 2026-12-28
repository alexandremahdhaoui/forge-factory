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

package toolingcontroller

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"go/version"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/execadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/fsadapter"
	"github.com/alexandremahdhaoui/forge-factory/internal/adapter/lockadapter"
	"github.com/alexandremahdhaoui/forge/pkg/engineregistry"
	"github.com/alexandremahdhaoui/forge/pkg/registrytypes"
)

type Fetcher interface {
	Fetch(name string) ([]byte, error)
}

type Request struct {
	Root       string
	StoreDir   string
	Source     Fetcher
	SourceName string
	Platform   string
}

type Report struct {
	Revision  string
	Platform  string
	Installed []string
	Reused    []string
	BinDir    string
}

type Applier interface {
	Apply(req Request) (Report, error)
	ProvisionBinaries(ctx context.Context, root, storeDir string, binaries []Binary) (BinaryReport, error)
}

type Controller struct {
	fs     fsadapter.FS
	runner execadapter.Runner
	lock   lockadapter.Locker
	keys   PublicKeys
}

type PublicKeys func() (engineregistry.Keys, error)

var _ Applier = (*Controller)(nil)

func New(fs fsadapter.FS, runner execadapter.Runner, lock lockadapter.Locker, keys PublicKeys) *Controller {
	return &Controller{fs: fs, runner: runner, lock: lock, keys: keys}
}

func (c *Controller) Apply(req Request) (Report, error) {
	index, err := c.readIndex(req.Source)
	if err != nil {
		return Report{}, err
	}

	platform := req.Platform
	if platform == "" {
		platform = runtime.GOOS + "/" + runtime.GOARCH
	}

	req.Platform = platform

	store, err := resolveStoreDir(req.StoreDir)
	if err != nil {
		return Report{}, err
	}

	report := Report{
		Revision:  index.Revision,
		Platform:  platform,
		Installed: []string{},
		Reused:    []string{},
	}

	viewBin := filepath.Join(store, "rev", index.Revision, platformDir(platform), "bin")

	provided := index
	provided.Tools = toolsFor(index, platform)

	if len(provided.Tools) == 0 {
		return Report{}, fmt.Errorf("the distribution %s carries no binary for %s", index.Revision, platform)
	}

	for _, tool := range provided.Tools {
		entry := tool.Platforms[platform]

		hexDigest, err := parseDigest(tool.Name, entry.Digest)
		if err != nil {
			return Report{}, err
		}

		blob := filepath.Join(store, "blobs", "sha256", hexDigest)

		if ok, _ := c.fs.Exists(blob); ok {
			report.Reused = append(report.Reused, tool.Name)
		} else {
			if err := c.installBlob(store, req.Source, blob, tool.Name, entry, hexDigest); err != nil {
				return Report{}, err
			}

			report.Installed = append(report.Installed, tool.Name)
		}

		relBlob := filepath.Join("..", "..", "..", "..", "blobs", "sha256", hexDigest)
		if err := c.fs.Symlink(relBlob, filepath.Join(viewBin, tool.Name)); err != nil {
			return Report{}, fmt.Errorf("materialising the %s view: %w", index.Revision, err)
		}
	}

	raw, err := json.MarshalIndent(index, "", "  ")
	if err != nil {
		return Report{}, fmt.Errorf("re-encoding the index: %w", err)
	}

	indexPath := filepath.Join(store, "rev", index.Revision, "index.json")
	if err := c.fs.WriteFile(indexPath, append(raw, '\n')); err != nil {
		return Report{}, err
	}

	if req.Root != "" {
		binDir, err := c.linkWorkspace(req, provided, viewBin)
		if err != nil {
			return Report{}, err
		}

		report.BinDir = binDir
	}

	return report, nil
}

func toolsFor(index registrytypes.Index, platform string) []registrytypes.Tool {
	var tools []registrytypes.Tool

	for _, tool := range index.Tools {
		if _, released := tool.Platforms[platform]; released {
			tools = append(tools, tool)
		}
	}

	return tools
}

func (c *Controller) readIndex(source Fetcher) (registrytypes.Index, error) {
	if source == nil {
		return registrytypes.Index{}, fmt.Errorf("no distribution source given")
	}

	raw, err := source.Fetch("index.json")
	if err != nil {
		return registrytypes.Index{}, fmt.Errorf("fetching the distribution index: %w", err)
	}

	signature, err := source.Fetch(engineregistry.SignatureFile)
	if err != nil {
		return registrytypes.Index{}, fmt.Errorf("fetching the signature %s of the distribution: %w", engineregistry.SignatureFile, err)
	}

	known, err := c.keys()
	if err != nil {
		return registrytypes.Index{}, fmt.Errorf("checking the signature of the distribution: %w", err)
	}

	index, err := engineregistry.Open(raw, signature, known)
	if err != nil {
		return registrytypes.Index{}, fmt.Errorf("reading the distribution index: %w", err)
	}

	if index.Revision == "" {
		return registrytypes.Index{}, fmt.Errorf("the distribution index names no revision")
	}

	if strings.HasSuffix(index.Revision, "-dirty") {
		return registrytypes.Index{}, fmt.Errorf(
			"the distribution index names dirty revision %s; a distribution is built from clean, minted revisions only",
			index.Revision)
	}

	if len(index.Tools) == 0 {
		return registrytypes.Index{}, fmt.Errorf("the distribution index names no tools")
	}

	return index, nil
}

func (c *Controller) installBlob(
	store string, source Fetcher, blob, name string, entry registrytypes.Platform, hexDigest string,
) error {
	if entry.Asset == "" {
		return fmt.Errorf("tool %s names no asset to fetch", name)
	}

	data, err := source.Fetch(entry.Asset)
	if err != nil {
		return fmt.Errorf("fetching %s for %s: %w", entry.Asset, name, err)
	}

	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != hexDigest {
		return fmt.Errorf(
			"tool %s: asset %s digests to sha256:%s, the index pins sha256:%s; refusing a binary the pipeline did not prove",
			name, entry.Asset, got, hexDigest)
	}

	if entry.Size > 0 && entry.Size != int64(len(data)) {
		return fmt.Errorf("tool %s: asset %s is %d bytes, the index says %d", name, entry.Asset, len(data), entry.Size)
	}

	staging := filepath.Join(store, "tmp", hexDigest)
	if err := c.fs.WriteExecutable(staging, data); err != nil {
		return err
	}

	return c.fs.Rename(staging, blob)
}

func (c *Controller) linkWorkspace(req Request, index registrytypes.Index, viewBin string) (string, error) {
	root, err := filepath.Abs(req.Root)
	if err != nil {
		return "", fmt.Errorf("resolving the workspace root: %w", err)
	}

	absView, err := filepath.Abs(viewBin)
	if err != nil {
		return "", fmt.Errorf("resolving the store view: %w", err)
	}

	binDir := filepath.Join(root, ".forge", "bin")
	if err := c.fs.MkdirAll(binDir); err != nil {
		return "", fmt.Errorf("linking the workspace tooling: %w", err)
	}

	for _, tool := range index.Tools {
		if err := c.fs.Symlink(filepath.Join(absView, tool.Name), filepath.Join(binDir, tool.Name)); err != nil {
			return "", fmt.Errorf("linking the workspace tooling: %w", err)
		}
	}

	pin := map[string]string{
		"revision": index.Revision,
		"platform": req.Platform,
		"source":   req.SourceName,
	}

	raw, err := json.MarshalIndent(pin, "", "  ")
	if err != nil {
		return "", fmt.Errorf("encoding the tooling pin: %w", err)
	}

	if err := c.fs.WriteFile(filepath.Join(root, ".forge", "tooling.json"), append(raw, '\n')); err != nil {
		return "", err
	}

	return binDir, nil
}

type Binary struct {
	Name    string
	Module  string
	Version string
}

type BinaryReport struct {
	Installed []string
	Reused    []string
}

func (c *Controller) ProvisionBinaries(
	ctx context.Context, root, storeDir string, binaries []Binary,
) (BinaryReport, error) {
	report := BinaryReport{Installed: []string{}, Reused: []string{}}

	if len(binaries) == 0 {
		return report, nil
	}

	store, err := resolveStoreDir(storeDir)
	if err != nil {
		return BinaryReport{}, err
	}

	absRoot, err := filepath.Abs(root)
	if err != nil {
		return BinaryReport{}, fmt.Errorf("resolving the workspace root: %w", err)
	}

	binDir := filepath.Join(absRoot, ".forge", "bin")
	if err := c.fs.MkdirAll(binDir); err != nil {
		return BinaryReport{}, fmt.Errorf("provisioning the toolchain: %w", err)
	}

	builder, err := c.goOfTheWorkspace(ctx, absRoot)
	if err != nil {
		return BinaryReport{}, fmt.Errorf("provisioning the toolchain: %w", err)
	}

	for _, binary := range binaries {
		built, reused, err := c.buildBinary(ctx, store, builder, binary)
		if err != nil {
			return BinaryReport{}, err
		}

		if err := c.fs.Symlink(built, filepath.Join(binDir, binary.Name)); err != nil {
			return BinaryReport{}, fmt.Errorf("linking %s: %w", binary.Name, err)
		}

		if reused {
			report.Reused = append(report.Reused, binary.Name)
		} else {
			report.Installed = append(report.Installed, binary.Name)
		}
	}

	return report, nil
}

type workspaceGo struct {
	version   string
	toolchain string
}

func (c *Controller) goOfTheWorkspace(ctx context.Context, root string) (workspaceGo, error) {
	res, err := c.runner.RunEnv(ctx, root, map[string]string{"GOWORK": ""}, "go", "env", "GOVERSION", "GOTOOLCHAIN")
	if err != nil {
		return workspaceGo{}, fmt.Errorf("asking go for the version of the workspace %s: %w", root, err)
	}

	if res.ExitCode != 0 {
		return workspaceGo{}, fmt.Errorf("asking go for the version of the workspace %s: go env exited %d: %s",
			root, res.ExitCode, strings.TrimSpace(res.Stderr))
	}

	found, setting, _ := strings.Cut(strings.TrimSpace(res.Stdout), "\n")
	if found == "" {
		return workspaceGo{}, fmt.Errorf("asking go for the version of the workspace %s: the answer names no version", root)
	}

	source := setting[strings.LastIndex(setting, "+")+1:]
	if version.IsValid(found) && (source == "auto" || source == "path") {
		return workspaceGo{version: found, toolchain: found + "+" + source}, nil
	}

	return workspaceGo{version: found}, nil
}

func (c *Controller) buildBinary(
	ctx context.Context, store string, builder workspaceGo, binary Binary,
) (string, bool, error) {
	if binary.Version == "" || binary.Version == "latest" {
		return "", false, fmt.Errorf(
			"toolchain binary %s: nothing pins a version; latest is never a fallback", binary.Name)
	}

	source := sanitize(binary.Module) + "@" + sanitize(binary.Version)
	builtFor := runtime.GOOS + "-" + runtime.GOARCH + "-" + sanitize(builder.version)
	entry := filepath.Join(store, "tools", source, builtFor)

	absEntry, err := filepath.Abs(entry)
	if err != nil {
		return "", false, fmt.Errorf("resolving the store: %w", err)
	}

	absTool := filepath.Join(absEntry, binary.Name)

	if ok, _ := c.fs.Exists(absTool); ok {
		return absTool, true, nil
	}

	if err := c.fs.MkdirAll(filepath.Dir(absEntry)); err != nil {
		return "", false, fmt.Errorf("preparing the store for %s: %w", binary.Name, err)
	}

	release, err := c.lock.Lock(absEntry)
	if err != nil {
		return "", false, fmt.Errorf("locking the store for %s: %w", binary.Name, err)
	}

	defer release()

	if ok, _ := c.fs.Exists(absTool); ok {
		return absTool, true, nil
	}

	staging := filepath.Join(store, "tmp", fmt.Sprintf("gobin-%s-%s-%d", source, builtFor, os.Getpid()))

	absStaging, err := filepath.Abs(staging)
	if err != nil {
		return "", false, fmt.Errorf("resolving the staging dir: %w", err)
	}

	if err := c.fs.Remove(absStaging); err != nil {
		return "", false, err
	}

	if err := c.fs.MkdirAll(absStaging); err != nil {
		return "", false, err
	}

	env := map[string]string{"GOBIN": absStaging, "GOWORK": "off", "GOFLAGS": ""}
	if builder.toolchain != "" {
		env["GOTOOLCHAIN"] = builder.toolchain
	}

	res, err := c.runner.RunEnv(ctx, "", env, "go", "install", binary.Module+"@"+binary.Version)
	if err != nil {
		return "", false, fmt.Errorf("building %s: %w", binary.Name, err)
	}

	if res.ExitCode != 0 {
		return "", false, fmt.Errorf("building %s: go install %s@%s exited %d: %s",
			binary.Name, binary.Module, binary.Version, res.ExitCode, strings.TrimSpace(res.Stderr))
	}

	built, err := c.fs.List(absStaging)
	if err != nil {
		return "", false, fmt.Errorf("reading what go install built for %s: %w", binary.Name, err)
	}

	if len(built) != 1 {
		return "", false, fmt.Errorf(
			"building %s: go install left %d files in the staging GOBIN, want exactly the binary", binary.Name, len(built))
	}

	data, err := c.fs.ReadFile(filepath.Join(absStaging, built[0]))
	if err != nil {
		return "", false, fmt.Errorf("reading what go install built for %s: %w", binary.Name, err)
	}

	defer func() { _ = c.fs.Remove(absStaging) }()

	sum := sha256.Sum256(data)
	blob := filepath.Join(store, "blobs", "sha256", hex.EncodeToString(sum[:]))

	if ok, _ := c.fs.Exists(blob); !ok {
		stagedBlob := filepath.Join(store, "tmp",
			fmt.Sprintf("%s-%d", hex.EncodeToString(sum[:]), os.Getpid()))
		if err := c.fs.WriteExecutable(stagedBlob, data); err != nil {
			return "", false, err
		}

		if err := c.fs.Rename(stagedBlob, blob); err != nil {
			return "", false, err
		}
	}

	absBlob, err := filepath.Abs(blob)
	if err != nil {
		return "", false, fmt.Errorf("resolving the store: %w", err)
	}

	if err := c.fs.Symlink(absBlob, absTool); err != nil {
		return "", false, err
	}

	return absTool, false, nil
}

func sanitize(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '/', ':', '@', '~':
			return '-'
		default:
			return r
		}
	}, s)
}

func resolveStoreDir(override string) (string, error) {
	if override != "" {
		return override, nil
	}

	if env := os.Getenv("FORGE_STORE_DIR"); env != "" {
		return env, nil
	}

	cache, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("resolving the store dir: %w", err)
	}

	return filepath.Join(cache, "forge", "store"), nil
}

func platformDir(platform string) string {
	return strings.ReplaceAll(platform, "/", "-")
}

func parseDigest(name, digest string) (string, error) {
	hexDigest, ok := strings.CutPrefix(digest, "sha256:")
	if !ok || len(hexDigest) != sha256.Size*2 {
		return "", fmt.Errorf("tool %s carries digest %q; a distribution digest is sha256:<64 hex>", name, digest)
	}

	if _, err := hex.DecodeString(hexDigest); err != nil {
		return "", fmt.Errorf("tool %s carries digest %q; a distribution digest is sha256:<64 hex>", name, digest)
	}

	return hexDigest, nil
}
