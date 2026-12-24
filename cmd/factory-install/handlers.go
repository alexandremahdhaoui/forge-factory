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

package main

import (
	"context"

	"github.com/alexandremahdhaoui/forge-factory/internal/controller/installcontroller"
	"github.com/alexandremahdhaoui/forge-factory/internal/types/runtimetypes"
)

// NewHandlers wires the installer into the generated tool surface.
func NewHandlers() Handlers {
	ctrl := installcontroller.New()

	return Handlers{
		Install: func(_ context.Context, in InstallInput) (*InstallOutput, error) {
			archives := make([]installcontroller.Fetched, 0, len(in.Archives))
			for _, a := range in.Archives {
				archives = append(archives, installcontroller.Fetched{
					Artifact: toArtifact(a.Artifact),
					Path:     a.Path,
				})
			}

			installed, err := ctrl.Install(archives, in.Prefix)
			if err != nil {
				return nil, err
			}

			return &InstallOutput{Installed: installed}, nil
		},
	}
}

func toArtifact(a RuntimeArtifact) runtimetypes.Artifact {
	picks := make([]runtimetypes.Pick, 0, len(a.Picks))
	for _, p := range a.Picks {
		picks = append(picks, runtimetypes.Pick{From: p.From, At: p.At})
	}

	return runtimetypes.Artifact{
		URL: a.Url, SHA256: a.Sha256, Unpack: a.Unpack, Strip: a.Strip, Picks: picks,
	}
}
