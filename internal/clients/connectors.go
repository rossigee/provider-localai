package clients

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	laiclient "github.com/rossigee/localai-client/client"
)

const connectorsPath = "/api/chats/connectors"

// Connector is a LocalAI chat connector binding (the stored credential for an
// add-on such as mail). Token holds the sealed credential; it is never read
// back, so it is not surfaced here.
type Connector struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Kind      string   `json:"kind"`
	AgentID   string   `json:"agent_id"`
	Enabled   bool     `json:"enabled"`
	WriteMode string   `json:"write_mode"`
	HasToken  bool     `json:"has_token"`
	Resources []string `json:"resources,omitempty"`
}

// connectorWrite is the request body of POST/PUT /api/chats/connectors.
// Enabled and accept_any are intentionally omitted: Mail (and other tool-only
// kinds) refuse them with 400 "a tool-only connection does not listen". The
// server clears agent_id on every save for tool-only kinds, so it is omitted
// rather than sent as an empty string.
type connectorWrite struct {
	Kind      string `json:"kind,omitempty"`
	Name      string `json:"name"`
	Token     string `json:"token,omitempty"`
	WriteMode string `json:"write_mode,omitempty"`
	// Resources names the external resources the binding serves (for
	// kubernetes: [<server>#context=<name>]). Omitted for kinds that name
	// none, such as mail.
	Resources []string `json:"resources,omitempty"`
}

type connectorsList struct {
	Connectors []Connector `json:"connectors"`
}

// ConnectorWrite describes the desired binding state. Enabled is not a field:
// tool-only kinds (mail) refuse it. Owner is the LocalAI user id to act as.
type ConnectorWrite struct {
	Name      string
	Kind      string
	Token     string
	WriteMode string
	Resources []string
	Owner     string
}

// connectorPath appends the owner impersonation, the same ?user_id= the
// agents API uses. The add-on requires a connection and an agent to share an
// owner, so a connection meant for an agent's chats is managed as that owner.
func connectorPath(path, userID string) string {
	if userID == "" {
		return path
	}
	return path + "?user_id=" + url.QueryEscape(userID)
}

// CreateConnector creates a binding. A name-taken error (another binding of
// the same owner already uses Name) is reported by IsNameTaken; callers
// should fall back to LookupConnectorByName.
func CreateConnector(ctx context.Context, raw *RawClient, in ConnectorWrite) (*Connector, error) {
	var out Connector
	if err := raw.Do(ctx, "POST", connectorPath(connectorsPath, in.Owner), connectorWrite{
		Kind: in.Kind, Name: in.Name, Token: in.Token, WriteMode: in.WriteMode, Resources: in.Resources,
	}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetConnector reads one binding by id. A missing binding returns a *laiclient.APIError with status 404.
func GetConnector(ctx context.Context, raw *RawClient, id, userID string) (*Connector, error) {
	var out Connector
	if err := raw.Do(ctx, "GET", connectorPath(connectorsPath+"/"+id, userID), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListConnectors lists the bindings of the calling identity (or of userID).
func ListConnectors(ctx context.Context, raw *RawClient, userID string) ([]Connector, error) {
	var out connectorsList
	if err := raw.Do(ctx, "GET", connectorPath(connectorsPath, userID), nil, &out); err != nil {
		return nil, err
	}
	return out.Connectors, nil
}

// LookupConnectorByName returns the binding with the given name, or nil if
// there is none. It errors when more than one binding carries the name.
func LookupConnectorByName(ctx context.Context, raw *RawClient, kind, name, userID string) (*Connector, error) {
	all, err := ListConnectors(ctx, raw, userID)
	if err != nil {
		return nil, err
	}
	var match *Connector
	for i := range all {
		if all[i].Name != name || all[i].Kind != kind {
			continue
		}
		if match != nil {
			return nil, fmt.Errorf("multiple %q bindings named %q", kind, name)
		}
		m := all[i]
		match = &m
	}
	return match, nil
}

// UpdateConnector replaces a binding. An empty Token keeps the stored one;
// the name and agent binding stay as given (the managed resource fixes them).
func UpdateConnector(ctx context.Context, raw *RawClient, id string, in ConnectorWrite) error {
	_, err := connectorsBody(ctx, raw, "PUT", connectorPath(connectorsPath+"/"+id, in.Owner), in)
	return err
}

func connectorsBody(ctx context.Context, raw *RawClient, method, path string, in ConnectorWrite) (*Connector, error) {
	var out Connector
	err := raw.Do(ctx, method, path, connectorWrite{
		Name: in.Name, Token: in.Token, WriteMode: in.WriteMode, Resources: in.Resources,
	}, &out)
	return &out, err
}

// DeleteConnector deletes a binding. A missing binding is not an error.
func DeleteConnector(ctx context.Context, raw *RawClient, id, userID string) error {
	err := raw.Do(ctx, "DELETE", connectorPath(connectorsPath+"/"+id, userID), nil, nil)
	if err == nil {
		return nil
	}
	var apiErr *laiclient.APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == 404 {
		return nil
	}
	return err
}

// TestConnector runs the binding's connectivity test (for mail: the IMAP and
// SMTP login check) and returns the raw response summary.
func TestConnector(ctx context.Context, raw *RawClient, id, userID string) (map[string]any, error) {
	var out map[string]any
	if err := raw.Do(ctx, "POST", connectorPath(connectorsPath+"/"+id+"/test", userID), nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// IsConflict reports whether err is a 409 from the connectors API.
func IsConflict(err error) bool {
	var apiErr *laiclient.APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == 409
}

// IsNameTaken reports whether err means another binding of the same owner
// and add-on already uses the name: LocalAI answers a duplicate-name create
// with 400 "you already have a connection named ...; choose another name"
// (checkConnectionName), not 409. Callers adopt the existing binding by
// name on either signal.
func IsNameTaken(err error) bool {
	if IsConflict(err) {
		return true
	}
	var apiErr *laiclient.APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == 400 &&
		strings.Contains(apiErr.Body, "already have a connection named")
}
