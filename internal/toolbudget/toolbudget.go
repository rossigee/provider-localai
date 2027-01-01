// Package toolbudget resolves the declarative tool-budget policies (the
// all-off switches and their exceptions) into concrete off-lists against a
// LocalAI user's live skill and connector library. It is shared by the
// ChatSetup controller (which writes the lists into a user's new-chat setup)
// and the Trigger controller (which writes them into a provider-managed source
// chat), so both expand the policies identically.
package toolbudget

import (
	"context"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/pkg/errors"
)

const (
	// SkillsPath is the owner's live skill library.
	SkillsPath = "/api/chats/skills"
	// ConnectorsPath is the owner's live per-user MCP connector library.
	ConnectorsPath = "/api/chats/mcp-connectors"
)

// Doer performs one LocalAI API call, decoding a successful response into out.
// Only GET is used, for expansion; a non-nil body is never needed.
type Doer func(ctx context.Context, method, path string, out any) error

// Policy is the declarative tool budget: explicit off-lists plus the all-off
// policies and their keep-on exceptions.
type Policy struct {
	SkillsOff    []string
	MCPOff       []string
	AddonsOff    []string
	BuiltinsOff  []string
	BuiltinsOn   []string
	SkillsOffAll bool
	SkillsOn     []string
	MCPOffAll    bool
	MCPOn        []string
}

// Resolved is the concrete switch set after the all-off policies are expanded
// against the live library. Lists are sorted and de-duplicated.
type Resolved struct {
	BuiltinsOff []string
	BuiltinsOn  []string
	AddonsOff   []string
	MCPOff      []string
	SkillsOff   []string
}

// skillEntry is one skill in LocalAI's layered library.
type skillEntry struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Layer string `json:"layer"`
}

type skillsList struct {
	Skills []skillEntry `json:"skills"`
}

// connectorEntry is one per-user MCP connector.
type connectorEntry struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type connectorsList struct {
	Connectors []connectorEntry `json:"connectors"`
}

// OwnerPath appends the ?user_id= impersonation the project, connector and
// trigger routes take. An empty owner leaves the path unchanged, so the
// provider's own identity acts.
func OwnerPath(path, owner string) string {
	if owner == "" {
		return path
	}
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	return path + sep + "user_id=" + url.QueryEscape(owner)
}

// Expand resolves the all-off policies against the owner's live tool library.
// SkillsOffAll switches off every non-builtin skill except SkillsOn (matched
// by qualified id or plain name); MCPOffAll switches off every connector
// except MCPOn (matched by id, "connector:<id>" or name). Built-in skills are
// never touched. A nil policy resolves to nil.
func Expand(ctx context.Context, do Doer, owner string, p *Policy) (*Resolved, error) {
	if p == nil {
		return nil, nil
	}
	out := Resolved{
		BuiltinsOff: SortedSet(p.BuiltinsOff),
		BuiltinsOn:  SortedSet(p.BuiltinsOn),
		AddonsOff:   SortedSet(p.AddonsOff),
		MCPOff:      SortedSet(p.MCPOff),
		SkillsOff:   SortedSet(p.SkillsOff),
	}
	if p.SkillsOffAll {
		var list skillsList
		if err := do(ctx, http.MethodGet, OwnerPath(SkillsPath, owner), &list); err != nil {
			return nil, errors.Wrap(err, "cannot list LocalAI skills")
		}
		keep := map[string]bool{}
		for _, n := range p.SkillsOn {
			keep[n] = true
		}
		for _, s := range list.Skills {
			if s.Layer == "builtin" || keep[s.ID] || keep[s.Name] {
				continue
			}
			out.SkillsOff = append(out.SkillsOff, s.ID)
		}
	}
	if p.MCPOffAll {
		var list connectorsList
		if err := do(ctx, http.MethodGet, OwnerPath(ConnectorsPath, owner), &list); err != nil {
			return nil, errors.Wrap(err, "cannot list LocalAI MCP connectors")
		}
		keep := map[string]bool{}
		for _, n := range p.MCPOn {
			keep[n] = true
		}
		for _, c := range list.Connectors {
			if keep[c.ID] || keep[c.Name] || keep["connector:"+c.ID] {
				continue
			}
			out.MCPOff = append(out.MCPOff, "connector:"+c.ID)
		}
	}
	out.SkillsOff = SortedSet(out.SkillsOff)
	out.MCPOff = SortedSet(out.MCPOff)
	return &out, nil
}

// SortedSet returns the values sorted and de-duplicated, with empty entries
// dropped. A nil result means no entries.
func SortedSet(in []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, v := range in {
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}
