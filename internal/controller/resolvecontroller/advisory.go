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

package resolvecontroller

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	spec "github.com/alexandremahdhaoui/forge-register-spec/pkg/registertypes"

	"github.com/alexandremahdhaoui/forge-factory/pkg/config"
)

type advisoryGate struct {
	language string
	name     string
	track    spec.Track
	acks     []config.Acknowledgement
	now      time.Time

	modules []string
	reach   reachability
	ctx     context.Context //nolint:containedctx // the gate is built per resolution
}

func (g advisoryGate) decide() ([]string, error) {
	var notes []string

	if note := g.unmeasuredNote(); note != "" {
		notes = append(notes, note)
	}

	if err := g.contradiction(); err != nil {
		return notes, err
	}

	if g.track.Advisory == nil {
		return append(notes, g.deadAcknowledgements()...), nil
	}

	accepted := map[string]config.Acknowledgement{}

	for _, ack := range g.acks {
		accepted[ack.ID] = ack
	}

	var unacknowledged, expired []string

	for _, id := range g.track.Advisory.VulnIds {
		ack, named := accepted[id]
		if !named {
			unacknowledged = append(unacknowledged, id)

			continue
		}

		if why := ack.Refusal(g.now); why != "" {
			expired = append(expired, fmt.Sprintf("%s (%s)", id, why))
		}
	}

	sort.Strings(unacknowledged)
	sort.Strings(expired)

	if len(unacknowledged) == 0 && len(expired) == 0 {
		return append(notes, g.deadAcknowledgements()...), nil
	}

	return notes, fmt.Errorf("%w\n%s", ErrAdvisory, g.report(unacknowledged, expired))
}

func (g advisoryGate) contradiction() error {
	counted := g.track.Vulns.Critical + g.track.Vulns.High +
		g.track.Vulns.Medium + g.track.Vulns.Low

	switch {
	case g.track.Outcome == spec.Findings && g.track.Advisory == nil:
		return fmt.Errorf("%w: %s:%s %s records findings and names none - "+
			"the register record is malformed, re-run its pipeline",
			ErrAdvisory, g.language, g.name, g.track.Current)

	case g.track.Outcome == spec.Findings && counted == 0:
		return fmt.Errorf("%w: %s:%s %s records findings and counts none - "+
			"the register record is malformed, re-run its pipeline",
			ErrAdvisory, g.language, g.name, g.track.Current)

	case g.track.Advisory != nil && len(g.track.Advisory.VulnIds) == 0:
		return fmt.Errorf("%w: %s:%s %s carries an advisory naming no "+
			"vulnerability - there is nothing to acknowledge and nothing to "+
			"fix, so the register record is malformed",
			ErrAdvisory, g.language, g.name, g.track.Current)

	case g.track.Outcome == spec.Clean && counted > 0:
		return fmt.Errorf("%w: %s:%s %s records clean and counts %d "+
			"vulnerabilities - the register record is malformed",
			ErrAdvisory, g.language, g.name, g.track.Current, counted)
	}

	return nil
}

func (g advisoryGate) unmeasuredNote() string {
	if string(g.track.Outcome) == "" {
		return fmt.Sprintf("%s:%s %s entered by proof and carries no advisory "+
			"measurement - unexamined, not known to be safe.",
			g.language, g.name, g.track.Current)
	}

	switch g.track.Outcome {
	case spec.NotFound, spec.Unreachable:
		reason := ""
		if g.track.Reason != nil {
			reason = *g.track.Reason
		}

		return fmt.Sprintf("%s:%s %s is unexamined, not known to be safe. %s",
			g.language, g.name, g.track.Current, sentence(reason))
	}

	return ""
}

func (g advisoryGate) deadAcknowledgements() []string {
	live := map[string]bool{}

	if g.track.Advisory != nil {
		for _, id := range g.track.Advisory.VulnIds {
			live[id] = true
		}
	}

	var notes []string

	for _, ack := range g.acks {
		if !live[ack.ID] {
			notes = append(notes, fmt.Sprintf(
				"%s:%s acknowledges %s and the register no longer reports it on %s - "+
					"remove the acknowledgement",
				g.language, g.name, ack.ID, g.track.Current))
		}
	}

	sort.Strings(notes)

	return notes
}

func (g advisoryGate) report(unacknowledged, expired []string) string {
	adv := g.track.Advisory

	var b strings.Builder

	total := len(unacknowledged) + len(expired)

	fmt.Fprintf(&b, "%s:%s %s has %d unacknowledged finding(s). "+
		"A pin cannot silence this.\n\n",
		g.language, g.name, g.track.Current, total)

	reached := g.reach.lines(g.ctx, g.modules, unacknowledged, deref(adv.AffectedImports))

	for _, id := range unacknowledged {
		fmt.Fprintf(&b, "  %s\n", id)

		if line := reached[id]; line != "" {
			fmt.Fprintf(&b, "    %s\n", line)
		}
	}

	for _, id := range expired {
		fmt.Fprintf(&b, "  %s - the acknowledgement expired\n", id)
	}

	fmt.Fprintf(&b, "\n  severity  : %s\n", severityWord(string(adv.Severity)))
	fmt.Fprintf(&b, "  published : %s\n", adv.Since.Format("2006-01-02"))

	if imports := deref(adv.AffectedImports); len(imports) > 0 {
		fmt.Fprintf(&b, "  affects   : %s\n", strings.Join(imports, ", "))
	} else {
		fmt.Fprintf(&b, "  affects   : the feed publishes no import scope, so assume all of it\n")
	}

	b.WriteString("\nHow to proceed, best first:\n\n")

	if fixes := deref(adv.FixedIn); len(fixes) > 0 {
		fmt.Fprintf(&b, "  1. upgrade. The feed names %s as fixing this. If the register is\n"+
			"     behind, run its pipeline; if a pin is holding you here, raise it.\n",
			strings.Join(fixes, " or "))
	} else {
		b.WriteString("  1. no newer version fixes this. The feed names none.\n")
	}

	b.WriteString("  2. use a different package, or a different way of doing this.\n")
	b.WriteString("  3. accept the risk, on purpose, in forge-factory.yaml:\n\n")

	fmt.Fprintf(&b, "       %s:\n         %s:\n           acknowledge:\n", g.language, g.name)

	for _, id := range append(append([]string{}, unacknowledged...), stripNotes(expired)...) {
		fmt.Fprintf(&b, "             - id: %s\n               reason: \"...\"\n", id)
	}

	b.WriteString("\n     A reason is required. Acknowledging one id does not accept the\n")
	b.WriteString("     next one: a new finding blocks again.")

	return b.String()
}

func sentence(reason string) string {
	if reason == "" {
		return "The register does not say why."
	}

	if i := strings.Index(reason, ". "); i > 0 {
		reason = reason[:i]
	}

	reason = strings.TrimSpace(strings.TrimRight(reason, ". "))

	if reason == "" {
		return "The register does not say why."
	}

	first, size := utf8.DecodeRuneInString(reason)

	return string(unicode.ToUpper(first)) + reason[size:] + "."
}

func severityWord(s string) string {
	if s == "" || s == "unknown" {
		return "not published by the feed"
	}

	return s
}

func deref(in *[]string) []string {
	if in == nil {
		return nil
	}

	return *in
}

func stripNotes(in []string) []string {
	out := make([]string, 0, len(in))

	for _, line := range in {
		id, _, _ := strings.Cut(line, " ")
		out = append(out, id)
	}

	return out
}
