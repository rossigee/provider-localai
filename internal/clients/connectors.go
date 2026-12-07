package clients

import (
	"context"
	"errors"
	"fmt"

	laiclient "github.com/rossigee/localai-client/client"
)

const connectorsPath = "/api/chats/connectors"

// Connector is a LocalAI chat connector binding (the stored credential for an
// add-on such as mail). Token holds the sealed credential; it is never read
// back, so it is not surfaced here.
type Connector struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	AgentID   string `json:"agent_id"`
	Enabled   bool   `json:"enabled"`
	WriteMode string `json:"write_mode"`
	HasToken  bool   `json:"has_token"`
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
}

type connectorsList struct {
	Connectors []Connector `json:"connectors"`
}

// ConnectorWrite describes the desired binding state. Enabled is not a field:
// tool-only kinds (mail) refuse it.
type ConnectorWrite struct {
	Name      string
	Kind      string
	Token     string
	WriteMode string
}

// CreateConnector creates a binding. A conflict error (another binding of the
// same owner already uses Name) is returned as *laiclient.APIError with
// StatusCode 409; callers should fall back to LookupConnectorByName.
func CreateConnector(ctx context.Context, raw *RawClient, in ConnectorWrite) (*Connector, error) {
	var out Connector
	if err := raw.Do(ctx, "POST", connectorsPath, connectorWrite{
		Kind: in.Kind, Name: in.Name, Token: in.Token, WriteMode: in.WriteMode,
	}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetConnector reads one binding by id. A missing binding returns a *laiclient.APIError with status 404.
func GetConnector(ctx context.Context, raw *RawClient, id string) (*Connector, error) {
	var out Connector
	if err := raw.Do(ctx, "GET", connectorsPath+"/"+id, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListConnectors lists the bindings of the calling identity.
func ListConnectors(ctx context.Context, raw *RawClient) ([]Connector, error) {
	var out connectorsList
	if err := raw.Do(ctx, "GET", connectorsPath, nil, &out); err != nil {
		return nil, err
	}
	return out.Connectors, nil
}

// LookupConnectorByName returns the binding with the given name, or nil if
// there is none. It errors when more than one binding carries the name.
func LookupConnectorByName(ctx context.Context, raw *RawClient, kind, name string) (*Connector, error) {
	all, err := ListConnectors(ctx, raw)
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
	_, err := connectorsBody(ctx, raw, "PUT", connectorsPath+"/"+id, in)
	return err
}

func connectorsBody(ctx context.Context, raw *RawClient, method, path string, in ConnectorWrite) (*Connector, error) {
	var out Connector
	err := raw.Do(ctx, method, path, connectorWrite{
		Name: in.Name, Token: in.Token, WriteMode: in.WriteMode,
	}, &out)
	return &out, err
}

// DeleteConnector deletes a binding. A missing binding is not an error.
func DeleteConnector(ctx context.Context, raw *RawClient, id string) error {
	err := raw.Do(ctx, "DELETE", connectorsPath+"/"+id, nil, nil)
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
func TestConnector(ctx context.Context, raw *RawClient, id string) (map[string]any, error) {
	var out map[string]any
	if err := raw.Do(ctx, "POST", connectorsPath+"/"+id+"/test", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// IsConflict reports whether err is a 409 from the connectors API.
func IsConflict(err error) bool {
	var apiErr *laiclient.APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == 409
}
