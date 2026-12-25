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

package describecontroller

import (
	"errors"
	"fmt"
	"strings"

	"github.com/alexandremahdhaoui/forge-factory/internal/types/runtimetypes"
)

var (
	ErrVersion  = errors.New("no artifact table for this version")
	ErrPlatform = errors.New("no artifact for this platform")
	ErrTarget   = errors.New("no standard library artifact for this target")
)

func refuse(err error, runtime, version, os, arch string) error {
	return fmt.Errorf(
		"describing %s %s for %s/%s: %w; add the version's published sha256 to the engine's table",
		runtime, version, os, arch, err)
}

func refuseTarget(runtime, version, target string) error {
	return fmt.Errorf(
		"describing %s %s for the target %s: %w; add the target's published sha256 to the engine's table",
		runtime, version, target, ErrTarget)
}

func platformKey(os, arch string) string { return os + "/" + arch }

type Go struct{}

func (Go) Language() string { return "go" }

var goArtifacts = map[string]map[string]runtimetypes.Artifact{
	"1.26.5": {
		"linux/amd64": {
			URL:    "https://proxy.golang.org/golang.org/toolchain/@v/v0.0.1-go1.26.5.linux-amd64.zip",
			SHA256: "fa1f92e41b70c6649bd78b1ab98b940f19adf3e71aeb0bcb5a177bcc25699df5",
			Unpack: "zip", Strip: 2,
		},
		"linux/arm64": {
			URL:    "https://proxy.golang.org/golang.org/toolchain/@v/v0.0.1-go1.26.5.linux-arm64.zip",
			SHA256: "3cfc9c4e6df7487d753692a704ac81e25fc07b0be4cd02d59c2f9884c1d114cf",
			Unpack: "zip", Strip: 2,
		},
	},
	"1.27.5": {
		"linux/amd64": {
			URL:    "https://proxy.golang.org/golang.org/toolchain/@v/v0.0.1-go1.27.5.linux-amd64.zip",
			SHA256: "4759eb3a2fe575e774414e1d470f4ba6306dabcd41721064d788ef09836a1476",
			Unpack: "zip", Strip: 2,
		},
		"linux/arm64": {
			URL:    "https://proxy.golang.org/golang.org/toolchain/@v/v0.0.1-go1.27.5.linux-arm64.zip",
			SHA256: "925e6c32e83fc4081e5728484cfb43feefb530e39d38ee355a9753dba7d0993e",
			Unpack: "zip", Strip: 2,
		},
	},
}

func (Go) Describe(in runtimetypes.Input) (runtimetypes.Description, error) {
	artifact, err := lookup(goArtifacts, in)
	if err != nil {
		return runtimetypes.Description{}, err
	}

	return runtimetypes.Description{
		Runtime:   in.Runtime,
		Version:   in.Version,
		Artifacts: []runtimetypes.Artifact{artifact},
		Bins:      []string{"bin/go", "bin/gofmt"},
		Prerequisites: []runtimetypes.Prerequisite{{
			Name: "c-compiler", Reason: "cgo (go test -race)", Verify: "cc",
		}},
	}, nil
}

type Rust struct{}

func (Rust) Language() string { return "rust" }

type rustBuild struct {
	url, sha, triple string
}

var rustArtifacts = map[string]map[string]rustBuild{
	"1.97.0": {
		"linux/amd64": {
			url:    "https://static.rust-lang.org/dist/2026-07-09/rust-1.97.0-x86_64-unknown-linux-gnu.tar.gz",
			sha:    "eb89b20287153391c49ebcdb7fd91b683a12438d129bfb92eadcc495545af3a7",
			triple: "x86_64-unknown-linux-gnu",
		},
		"linux/arm64": {
			url:    "https://static.rust-lang.org/dist/2026-07-09/rust-1.97.0-aarch64-unknown-linux-gnu.tar.gz",
			sha:    "70fb01b4894d56fad34c260ce63aee647589be57a26ab33730110d8228cbcf02",
			triple: "aarch64-unknown-linux-gnu",
		},
	},
	"1.99.1": {
		"linux/amd64": {
			url:    "https://static.rust-lang.org/dist/2026-10-15/rust-1.99.1-x86_64-unknown-linux-gnu.tar.gz",
			sha:    "aded4e6c1d580415e7b594a3080d8e23e9cbe06f159f97e300aa6875211f71bf",
			triple: "x86_64-unknown-linux-gnu",
		},
		"linux/arm64": {
			url:    "https://static.rust-lang.org/dist/2026-10-15/rust-1.99.1-aarch64-unknown-linux-gnu.tar.gz",
			sha:    "703b190f0d723ae68985797f3bb5f62f01b1723f138464c6f30f32b766eb0abf",
			triple: "aarch64-unknown-linux-gnu",
		},
	},
	"1.101.0": {
		"linux/amd64": {
			url:    "https://static.rust-lang.org/dist/2026-12-24/rust-1.101.0-x86_64-unknown-linux-gnu.tar.gz",
			sha:    "1b475e3379079ae73240afe6dac0bef2c2319a8d999cd5a8f7eea708b59168fd",
			triple: "x86_64-unknown-linux-gnu",
		},
		"linux/arm64": {
			url:    "https://static.rust-lang.org/dist/2026-12-24/rust-1.101.0-aarch64-unknown-linux-gnu.tar.gz",
			sha:    "d0f91aacd377d8f16d4b8eb6bb22e82bba763ac55764bcce113c94c10704e4f7",
			triple: "aarch64-unknown-linux-gnu",
		},
	},
}

var rustStdArtifacts = map[string]map[string]rustBuild{
	"1.97.0": {
		"x86_64-unknown-linux-gnu": {
			url:    "https://static.rust-lang.org/dist/2026-07-09/rust-std-1.97.0-x86_64-unknown-linux-gnu.tar.gz",
			sha:    "26abd06b9c4221811af1baec86dfb6de9535862fc853b85388dcc314c96cea6d",
			triple: "x86_64-unknown-linux-gnu",
		},
		"aarch64-unknown-linux-gnu": {
			url:    "https://static.rust-lang.org/dist/2026-07-09/rust-std-1.97.0-aarch64-unknown-linux-gnu.tar.gz",
			sha:    "ae6c76b70be4768ecf2f320f1e6fa28525730b7fd7d6cfc822a3a23e0c07fcc2",
			triple: "aarch64-unknown-linux-gnu",
		},
		"x86_64-pc-windows-gnu": {
			url:    "https://static.rust-lang.org/dist/2026-07-09/rust-std-1.97.0-x86_64-pc-windows-gnu.tar.gz",
			sha:    "7ef19232b379616509007c7a8db45c4ee7031c22d9614fa2b7f18b2a30ff85fa",
			triple: "x86_64-pc-windows-gnu",
		},
	},
	"1.99.1": {
		"x86_64-unknown-linux-gnu": {
			url:    "https://static.rust-lang.org/dist/2026-10-15/rust-std-1.99.1-x86_64-unknown-linux-gnu.tar.gz",
			sha:    "d1290c05994a59c029e562cb75be1bddc6fb11a4c501e1b7b0f61d119c6cbb12",
			triple: "x86_64-unknown-linux-gnu",
		},
		"aarch64-unknown-linux-gnu": {
			url:    "https://static.rust-lang.org/dist/2026-10-15/rust-std-1.99.1-aarch64-unknown-linux-gnu.tar.gz",
			sha:    "32d1ddb44cd49d6497ab6a24f440d4286a20b2667fdf928b876f59c66d13d722",
			triple: "aarch64-unknown-linux-gnu",
		},
		"x86_64-pc-windows-gnu": {
			url:    "https://static.rust-lang.org/dist/2026-10-15/rust-std-1.99.1-x86_64-pc-windows-gnu.tar.gz",
			sha:    "6546651238a3ac092b763511be524ca6eda6103e5d47342416923be1b3ce837c",
			triple: "x86_64-pc-windows-gnu",
		},
	},
	"1.101.0": {
		"x86_64-unknown-linux-gnu": {
			url:    "https://static.rust-lang.org/dist/2026-12-24/rust-std-1.101.0-x86_64-unknown-linux-gnu.tar.gz",
			sha:    "fe004d41e7f51c02ab140c5f1e0ce0fbed7a35d616a5161db7d412411ac8e639",
			triple: "x86_64-unknown-linux-gnu",
		},
		"aarch64-unknown-linux-gnu": {
			url:    "https://static.rust-lang.org/dist/2026-12-24/rust-std-1.101.0-aarch64-unknown-linux-gnu.tar.gz",
			sha:    "d6bdb326c46870974f3fdadc990a6ee6aeba72214a9c640d9a4b1025a5f8d9ee",
			triple: "aarch64-unknown-linux-gnu",
		},
		"x86_64-pc-windows-gnu": {
			url:    "https://static.rust-lang.org/dist/2026-12-24/rust-std-1.101.0-x86_64-pc-windows-gnu.tar.gz",
			sha:    "ad659fcd7efa25f0507ecc1c41333c515760a2231d4d81330dd682ecf3135e4e",
			triple: "x86_64-pc-windows-gnu",
		},
	},
}

func (Rust) Describe(in runtimetypes.Input) (runtimetypes.Description, error) {
	byPlatform, ok := rustArtifacts[in.Version]
	if !ok {
		return runtimetypes.Description{}, refuse(ErrVersion, in.Runtime, in.Version, in.OS, in.Arch)
	}

	build, ok := byPlatform[platformKey(in.OS, in.Arch)]
	if !ok {
		return runtimetypes.Description{}, refuse(ErrPlatform, in.Runtime, in.Version, in.OS, in.Arch)
	}

	artifacts := []runtimetypes.Artifact{{
		URL: build.url, SHA256: build.sha, Unpack: "tar-gz", Strip: 1,
		Picks: []runtimetypes.Pick{
			{From: "rustc"},
			{From: "cargo"},
			{From: "rust-std-" + build.triple},
			{From: "rustfmt-preview"},
			{From: "clippy-preview"},
		},
	}}

	for _, target := range in.Targets {
		if target == build.triple {
			continue
		}

		std, ok := rustStdArtifacts[in.Version][target]
		if !ok {
			return runtimetypes.Description{}, refuseTarget(in.Runtime, in.Version, target)
		}

		artifacts = append(artifacts, runtimetypes.Artifact{
			URL: std.url, SHA256: std.sha, Unpack: "tar-gz", Strip: 1,
			Picks: []runtimetypes.Pick{{From: "rust-std-" + std.triple}},
		})
	}

	return runtimetypes.Description{
		Runtime:   in.Runtime,
		Version:   in.Version,
		Artifacts: artifacts,
		Bins: []string{
			"bin/rustc", "bin/cargo", "bin/rustdoc",
			"bin/cargo-fmt", "bin/rustfmt",
			"bin/cargo-clippy", "bin/clippy-driver",
		},
		Prerequisites: []runtimetypes.Prerequisite{{
			Name: "c-compiler", Reason: "cc is the default linker driver", Verify: "cc",
		}},
	}, nil
}

type Python struct{}

func (Python) Language() string { return "python" }

var pythonArtifacts = map[string]map[string]runtimetypes.Artifact{
	"3.13.7": {
		"linux/amd64": {
			URL:    "https://github.com/astral-sh/python-build-standalone/releases/download/20250902/cpython-3.13.7%2B20250902-x86_64-unknown-linux-gnu-install_only_stripped.tar.gz",
			SHA256: "6a8280f4b08d75428eea83955678c51da00c585bb411562cd53f510680becf00",
			Unpack: "tar-gz", Strip: 1,
		},
		"linux/arm64": {
			URL:    "https://github.com/astral-sh/python-build-standalone/releases/download/20250902/cpython-3.13.7%2B20250902-aarch64-unknown-linux-gnu-install_only_stripped.tar.gz",
			SHA256: "e9dbfda219752abb36f9023d11fc7a4d66dda70a52962817f72db06b32b6bcbd",
			Unpack: "tar-gz", Strip: 1,
		},
	},
	"3.14.11": {
		"linux/amd64": {
			URL:    "https://github.com/astral-sh/python-build-standalone/releases/download/20261215/cpython-3.14.11%2B20261215-x86_64-unknown-linux-gnu-install_only_stripped.tar.gz",
			SHA256: "af8720bd1e0d71d84f3da6cbf0d8ac93fc1bc381e868f173c880a3f134bd0b19",
			Unpack: "tar-gz", Strip: 1,
		},
		"linux/arm64": {
			URL:    "https://github.com/astral-sh/python-build-standalone/releases/download/20261215/cpython-3.14.11%2B20261215-aarch64-unknown-linux-gnu-install_only_stripped.tar.gz",
			SHA256: "0d5e1d3b73331d78d11d2d8653f20fb6efb1ac2fac62845cd7fdd87dc2da2758",
			Unpack: "tar-gz", Strip: 1,
		},
	},
}

func (Python) Describe(in runtimetypes.Input) (runtimetypes.Description, error) {
	artifact, err := lookup(pythonArtifacts, in)
	if err != nil {
		return runtimetypes.Description{}, err
	}

	minor := in.Version[:strings.LastIndex(in.Version, ".")]

	return runtimetypes.Description{
		Runtime:   in.Runtime,
		Version:   in.Version,
		Artifacts: []runtimetypes.Artifact{artifact},
		Bins:      []string{"bin/python3", "bin/python" + minor, "bin/pip3"},
	}, nil
}

type TypeScript struct{}

func (TypeScript) Language() string { return "typescript" }

var nodeArtifacts = map[string]map[string]runtimetypes.Artifact{
	"22.22.2": {
		"linux/amd64": {
			URL:    "https://nodejs.org/dist/v22.22.2/node-v22.22.2-linux-x64.tar.gz",
			SHA256: "978978a635eef872fa68beae09f0aad0bbbae6757e444da80b570964a97e62a3",
			Unpack: "tar-gz", Strip: 1,
		},
		"linux/arm64": {
			URL:    "https://nodejs.org/dist/v22.22.2/node-v22.22.2-linux-arm64.tar.gz",
			SHA256: "b2f3a96f31486bfc365192ad65ced14833ad2a3c2e1bcefec4846902f264fa28",
			Unpack: "tar-gz", Strip: 1,
		},
	},
	"26.15.1": {
		"linux/amd64": {
			URL:    "https://nodejs.org/dist/v26.15.1/node-v26.15.1-linux-x64.tar.gz",
			SHA256: "1866b4e5a0116e006cdffd40c32980429760613406df18fa5e8900efd0a662cd",
			Unpack: "tar-gz", Strip: 1,
		},
		"linux/arm64": {
			URL:    "https://nodejs.org/dist/v26.15.1/node-v26.15.1-linux-arm64.tar.gz",
			SHA256: "445cbe20f8dd106dabd470c81bcb0f7758684dac81dc2b68dffcb8af6de927b5",
			Unpack: "tar-gz", Strip: 1,
		},
	},
}

func (TypeScript) Describe(in runtimetypes.Input) (runtimetypes.Description, error) {
	artifact, err := lookup(nodeArtifacts, in)
	if err != nil {
		return runtimetypes.Description{}, err
	}

	return runtimetypes.Description{
		Runtime:   in.Runtime,
		Version:   in.Version,
		Artifacts: []runtimetypes.Artifact{artifact},
		Bins:      []string{"bin/node"},
	}, nil
}

func lookup(table map[string]map[string]runtimetypes.Artifact, in runtimetypes.Input) (runtimetypes.Artifact, error) {
	byPlatform, ok := table[in.Version]
	if !ok {
		return runtimetypes.Artifact{}, refuse(ErrVersion, in.Runtime, in.Version, in.OS, in.Arch)
	}

	artifact, ok := byPlatform[platformKey(in.OS, in.Arch)]
	if !ok {
		return runtimetypes.Artifact{}, refuse(ErrPlatform, in.Runtime, in.Version, in.OS, in.Arch)
	}

	return artifact, nil
}
