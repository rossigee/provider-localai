package clients

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	laiclient "github.com/rossigee/localai-client/client"
)

// connectorServer records each request and answers with the given handler.
type connectorServer struct {
	t       *testing.T
	method  string
	path    string
	query   string
	body    map[string]any
	rawBody string
}

func newConnectorServer(t *testing.T, status int, respond string) (*httptest.Server, *connectorServer) {
	t.Helper()
	rec := &connectorServer{t: t}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.method = r.Method
		rec.path = r.URL.Path
		rec.query = r.URL.RawQuery
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
		}
		rec.rawBody = string(b)
		if len(b) > 0 {
			rec.body = map[string]any{}
			if err := json.Unmarshal(b, &rec.body); err != nil {
				t.Errorf("decode request body: %v", err)
			}
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(respond))
	}))
	t.Cleanup(srv.Close)
	return srv, rec
}

func newTestRawClient(srv *httptest.Server) *RawClient {
	return &RawClient{BaseURL: srv.URL, APIKey: "test-key", HTTP: srv.Client()}
}

func TestCreateConnector(t *testing.T) {
	srv, rec := newConnectorServer(t, http.StatusOK, `{"id":"c1","name":"ops mail","kind":"mail","enabled":false,"write_mode":"read","has_token":true}`)
	got, err := CreateConnector(context.Background(), newTestRawClient(srv), ConnectorWrite{
		Name: "ops mail", Kind: "mail", Token: "secret", WriteMode: "read", Owner: "u1",
	})
	if err != nil {
		t.Fatalf("CreateConnector: %v", err)
	}
	if rec.method != http.MethodPost || rec.path != "/api/chats/connectors" || rec.query != "user_id=u1" {
		t.Errorf("request = %s %s?%s, want POST /api/chats/connectors?user_id=u1", rec.method, rec.path, rec.query)
	}
	if rec.body["kind"] != "mail" || rec.body["name"] != "ops mail" || rec.body["token"] != "secret" || rec.body["write_mode"] != "read" {
		t.Errorf("body = %v, missing kind/name/token/write_mode", rec.body)
	}
	for _, k := range []string{"enabled", "accept_any", "agent_id"} {
		if _, ok := rec.body[k]; ok {
			t.Errorf("body must not carry %q for tool-only kinds, got %v", k, rec.body)
		}
	}
	if got.ID != "c1" || !got.HasToken || got.Kind != "mail" {
		t.Errorf("decoded connector = %+v", got)
	}
}

func TestCreateConnectorSendsResourcesAndNoOwnerQuery(t *testing.T) {
	srv, rec := newConnectorServer(t, http.StatusOK, `{"id":"k1","kind":"kubernetes"}`)
	_, err := CreateConnector(context.Background(), newTestRawClient(srv), ConnectorWrite{
		Name: "itx", Kind: "kubernetes", Resources: []string{"srv#context=itx"},
	})
	if err != nil {
		t.Fatalf("CreateConnector: %v", err)
	}
	if rec.query != "" {
		t.Errorf("query = %q, want none when Owner is empty", rec.query)
	}
	want := []any{"srv#context=itx"}
	if !reflect.DeepEqual(rec.body["resources"], want) {
		t.Errorf("resources = %v, want %v", rec.body["resources"], want)
	}
}

func TestCreateConnectorPropagatesAPIError(t *testing.T) {
	srv, _ := newConnectorServer(t, http.StatusConflict, `{"error":"conflict"}`)
	_, err := CreateConnector(context.Background(), newTestRawClient(srv), ConnectorWrite{Name: "x", Kind: "mail"})
	if !IsConflict(err) {
		t.Fatalf("CreateConnector error = %v, want a 409 APIError", err)
	}
}

func TestGetConnector(t *testing.T) {
	srv, rec := newConnectorServer(t, http.StatusOK, `{"id":"c1","name":"ops mail","kind":"mail"}`)
	got, err := GetConnector(context.Background(), newTestRawClient(srv), "c1", "u2")
	if err != nil {
		t.Fatalf("GetConnector: %v", err)
	}
	if rec.method != http.MethodGet || rec.path != "/api/chats/connectors/c1" || rec.query != "user_id=u2" {
		t.Errorf("request = %s %s?%s", rec.method, rec.path, rec.query)
	}
	if got.Name != "ops mail" {
		t.Errorf("name = %q", got.Name)
	}
}

func TestGetConnectorNotFoundIsAPIError(t *testing.T) {
	srv, _ := newConnectorServer(t, http.StatusNotFound, `not found`)
	_, err := GetConnector(context.Background(), newTestRawClient(srv), "missing", "")
	var apiErr *laiclient.APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusNotFound {
		t.Fatalf("GetConnector error = %v, want 404 APIError", err)
	}
}

func TestListConnectors(t *testing.T) {
	srv, rec := newConnectorServer(t, http.StatusOK, `{"connectors":[{"id":"a","name":"n","kind":"mail"},{"id":"b","name":"m","kind":"kubernetes"}]}`)
	got, err := ListConnectors(context.Background(), newTestRawClient(srv), "")
	if err != nil {
		t.Fatalf("ListConnectors: %v", err)
	}
	if rec.method != http.MethodGet || rec.path != "/api/chats/connectors" || rec.query != "" {
		t.Errorf("request = %s %s?%s", rec.method, rec.path, rec.query)
	}
	if len(got) != 2 || got[1].ID != "b" {
		t.Errorf("connectors = %+v", got)
	}
}

func TestLookupConnectorByName(t *testing.T) {
	list := `{"connectors":[
		{"id":"a","name":"ops","kind":"mail"},
		{"id":"b","name":"ops","kind":"kubernetes"},
		{"id":"c","name":"other","kind":"mail"}]}`
	srv, _ := newConnectorServer(t, http.StatusOK, list)
	raw := newTestRawClient(srv)

	got, err := LookupConnectorByName(context.Background(), raw, "mail", "ops", "")
	if err != nil {
		t.Fatalf("LookupConnectorByName match: %v", err)
	}
	if got == nil || got.ID != "a" {
		t.Errorf("match = %+v, want id a (kind must filter)", got)
	}

	none, err := LookupConnectorByName(context.Background(), raw, "mail", "absent", "")
	if err != nil || none != nil {
		t.Errorf("no match = %+v, %v; want nil, nil", none, err)
	}
}

func TestLookupConnectorByNameDuplicateIsError(t *testing.T) {
	srv, _ := newConnectorServer(t, http.StatusOK, `{"connectors":[
		{"id":"a","name":"ops","kind":"mail"},
		{"id":"b","name":"ops","kind":"mail"}]}`)
	_, err := LookupConnectorByName(context.Background(), newTestRawClient(srv), "mail", "ops", "")
	if err == nil {
		t.Fatal("LookupConnectorByName with two same-kind bindings: want error, got nil")
	}
}

func TestUpdateConnector(t *testing.T) {
	srv, rec := newConnectorServer(t, http.StatusOK, `{"id":"c1"}`)
	err := UpdateConnector(context.Background(), newTestRawClient(srv), "c1", ConnectorWrite{
		Name: "ops", Kind: "mail", Token: "", WriteMode: "write", Owner: "u3",
	})
	if err != nil {
		t.Fatalf("UpdateConnector: %v", err)
	}
	if rec.method != http.MethodPut || rec.path != "/api/chats/connectors/c1" || rec.query != "user_id=u3" {
		t.Errorf("request = %s %s?%s", rec.method, rec.path, rec.query)
	}
	if _, ok := rec.body["kind"]; ok {
		t.Errorf("PUT body must not resend kind (fixed at create): %v", rec.body)
	}
	if _, ok := rec.body["token"]; ok {
		t.Errorf("empty token must be omitted so the stored one is kept: %v", rec.body)
	}
	if rec.body["write_mode"] != "write" {
		t.Errorf("write_mode = %v", rec.body["write_mode"])
	}
}

func TestDeleteConnector(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		wantErr bool
	}{
		{"deleted", http.StatusNoContent, false},
		{"already gone is not an error", http.StatusNotFound, false},
		{"server error is reported", http.StatusInternalServerError, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, rec := newConnectorServer(t, tc.status, "")
			err := DeleteConnector(context.Background(), newTestRawClient(srv), "c9", "u4")
			if rec.method != http.MethodDelete || rec.path != "/api/chats/connectors/c9" || rec.query != "user_id=u4" {
				t.Errorf("request = %s %s?%s", rec.method, rec.path, rec.query)
			}
			if (err != nil) != tc.wantErr {
				t.Errorf("DeleteConnector error = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestTestConnector(t *testing.T) {
	srv, rec := newConnectorServer(t, http.StatusOK, `{"ok":true,"imap":"ok"}`)
	got, err := TestConnector(context.Background(), newTestRawClient(srv), "c1", "")
	if err != nil {
		t.Fatalf("TestConnector: %v", err)
	}
	if rec.method != http.MethodPost || rec.path != "/api/chats/connectors/c1/test" {
		t.Errorf("request = %s %s", rec.method, rec.path)
	}
	if got["ok"] != true {
		t.Errorf("response = %v", got)
	}
}

func TestIsConflict(t *testing.T) {
	if !IsConflict(&laiclient.APIError{StatusCode: http.StatusConflict}) {
		t.Error("409 must be a conflict")
	}
	if IsConflict(&laiclient.APIError{StatusCode: http.StatusBadRequest}) {
		t.Error("400 must not be a conflict")
	}
	if IsConflict(fmt.Errorf("boom")) {
		t.Error("plain error must not be a conflict")
	}
}

func TestIsNameTaken(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"409 conflict", &laiclient.APIError{StatusCode: 409, Body: "conflict"}, true},
		{"400 duplicate name", &laiclient.APIError{StatusCode: 400, Body: `{"error":{"code":400,"message":"you already have a connection named \"Kubernetes itx-master\" for this add-on; choose another name"}}`}, true},
		{"wrapped 400 duplicate", fmt.Errorf("post: %w", &laiclient.APIError{StatusCode: 400, Body: "you already have a connection named \"x\""}), true},
		{"400 other validation", &laiclient.APIError{StatusCode: 400, Body: `{"error":{"message":"a tool-only connection does not listen"}}`}, false},
		{"404", &laiclient.APIError{StatusCode: 404, Body: "not found"}, false},
		{"500 duplicate-sounding body", &laiclient.APIError{StatusCode: 500, Body: "already have a connection named"}, false},
		{"nil", nil, false},
		{"plain error", fmt.Errorf("boom"), false},
	}
	for _, tc := range cases {
		if got := IsNameTaken(tc.err); got != tc.want {
			t.Errorf("%s: IsNameTaken = %v, want %v", tc.name, got, tc.want)
		}
	}
}
