package clients

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	laiclient "github.com/rossigee/localai-client/client"
)

func TestRawClientDoSendsAuthAndJSON(t *testing.T) {
	var gotAuth, gotCT, gotMethod, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotCT = r.Header.Get("Content-Type")
		gotMethod = r.Method
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`{"id":"x1"}`))
	}))
	defer srv.Close()

	var out struct {
		ID string `json:"id"`
	}
	raw := &RawClient{BaseURL: srv.URL, APIKey: "k", HTTP: srv.Client()}
	if err := raw.Do(context.Background(), http.MethodPost, "/api/x", map[string]string{"a": "b"}, &out); err != nil {
		t.Fatalf("Do: %v", err)
	}
	if gotAuth != "Bearer k" {
		t.Errorf("Authorization = %q, want Bearer k", gotAuth)
	}
	if gotCT != "application/json" {
		t.Errorf("Content-Type = %q", gotCT)
	}
	if gotMethod != http.MethodPost || gotPath != "/api/x" {
		t.Errorf("request = %s %s", gotMethod, gotPath)
	}
	if out.ID != "x1" {
		t.Errorf("decoded id = %q", out.ID)
	}
}

func TestRawClientDoOmitsAuthWithoutKey(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
	}))
	defer srv.Close()

	raw := &RawClient{BaseURL: srv.URL, HTTP: srv.Client()}
	if err := raw.Do(context.Background(), http.MethodGet, "/api/x", nil, nil); err != nil {
		t.Fatalf("Do: %v", err)
	}
	if gotAuth != "" {
		t.Errorf("Authorization = %q, want none", gotAuth)
	}
}

func TestRawClientDoNon2xxIsAPIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"bad"}`))
	}))
	defer srv.Close()

	raw := &RawClient{BaseURL: srv.URL, HTTP: srv.Client()}
	err := raw.Do(context.Background(), http.MethodPut, "/api/y", map[string]int{"n": 1}, nil)
	var apiErr *laiclient.APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("Do error = %v, want *APIError", err)
	}
	if apiErr.StatusCode != http.StatusBadRequest || apiErr.Body != `{"error":"bad"}` {
		t.Errorf("APIError = %+v", apiErr)
	}
	if apiErr.Method != http.MethodPut || apiErr.Path != "/api/y" {
		t.Errorf("APIError method/path = %s %s", apiErr.Method, apiErr.Path)
	}
}

func TestRawClientDoEmptyBodyLeavesOut(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	var out map[string]any
	raw := &RawClient{BaseURL: srv.URL, HTTP: srv.Client()}
	if err := raw.Do(context.Background(), http.MethodDelete, "/api/z", nil, &out); err != nil {
		t.Fatalf("Do: %v", err)
	}
	if out != nil {
		t.Errorf("out = %v, want nil for an empty response", out)
	}
}

func TestRawClientDoInvalidJSONIsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`not json`))
	}))
	defer srv.Close()

	var out map[string]any
	raw := &RawClient{BaseURL: srv.URL, HTTP: srv.Client()}
	if err := raw.Do(context.Background(), http.MethodGet, "/api/q", nil, &out); err == nil {
		t.Fatal("Do with invalid JSON: want error, got nil")
	}
}
