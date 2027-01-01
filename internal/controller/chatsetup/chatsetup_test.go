package chatsetup

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	laiclient "github.com/rossigee/localai-client/client"
	chatsetupv1beta1 "github.com/rossigee/provider-localai/apis/chatsetup/v1beta1"
	"github.com/rossigee/provider-localai/internal/toolbudget"
)

// testSkill and testConnector shape the fake server's tool-library responses;
// the JSON wire shape is what the expansion reads.
type testSkill struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Layer string `json:"layer"`
}

type testConnector struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func chatSetup(owner, id, name string, def bool, tools *chatsetupv1beta1.ChatSetupTools) *chatsetupv1beta1.ChatSetup {
	return &chatsetupv1beta1.ChatSetup{
		ObjectMeta: metav1.ObjectMeta{Namespace: "crossplane-system", Name: "chat-setup"},
		Spec: chatsetupv1beta1.ChatSetupSpec{ForProvider: chatsetupv1beta1.ChatSetupParameters{
			Owner: owner, ID: id, Name: name, Default: def, Tools: tools,
		}},
	}
}

// fakeLocalAI serves the well-known setups file and the owner's tool library,
// and records the writes.
type fakeLocalAI struct {
	mu      sync.Mutex
	exists  bool
	version int64
	doc     setupDoc

	skills     []testSkill
	connectors []testConnector

	gets, puts  int
	lastQuery   string
	lastIfMatch string
	lastBody    map[string]any
}

func (f *fakeLocalAI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r.URL.Path {
	case toolbudget.SkillsPath:
		_ = json.NewEncoder(w).Encode(map[string]any{"skills": f.skills})
		return
	case toolbudget.ConnectorsPath:
		_ = json.NewEncoder(w).Encode(map[string]any{"connectors": f.connectors})
		return
	}
	f.lastQuery = r.URL.RawQuery
	switch r.Method {
	case http.MethodGet:
		f.gets++
		data := any(map[string]any{})
		if f.exists {
			data = f.doc
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"name": "setups", "path": "/LocalAI/setups.json",
			"exists": f.exists, "version": f.version, "valid": true, "data": data,
		})
	case http.MethodPut:
		f.puts++
		f.lastIfMatch = r.Header.Get("If-Match")
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		f.lastBody = body
		if body["replace"] != true {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		values, _ := json.Marshal(body["values"])
		var doc setupDoc
		if err := json.Unmarshal(values, &doc); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.doc, f.exists = doc, true
		f.version++
		_, _ = io.WriteString(w, `{}`)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (f *fakeLocalAI) external(t *testing.T) *external {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return &external{
		cfg:        laiclient.Config{BaseURL: srv.URL + "/", APIKey: "test-key"},
		httpClient: srv.Client(),
	}
}

func (f *fakeLocalAI) state() (setupDoc, int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.doc, f.version
}

func TestObserveMissing(t *testing.T) {
	f := &fakeLocalAI{}
	e := f.external(t)
	obs, err := e.Observe(context.Background(), chatSetup("", "default", "Default", true, nil))
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if obs.ResourceExists {
		t.Error("ResourceExists = true, want false on an empty instance")
	}
}

func TestCreateWritesSetupAndDefault(t *testing.T) {
	f := &fakeLocalAI{
		exists: true, version: 3,
		doc: setupDoc{Default: "other", Setups: []setupEntry{{ID: "other", Name: "Other"}}},
	}
	e := f.external(t)
	cr := chatSetup("alice", "default", "Default", true, &chatsetupv1beta1.ChatSetupTools{
		SkillsOff: []string{"shared:b", "shared:a"},
		MCPOff:    []string{"connector:1"},
	})
	if _, err := e.Create(context.Background(), cr); err != nil {
		t.Fatalf("Create: %v", err)
	}
	doc, version := f.state()
	if version != 4 {
		t.Errorf("version = %d, want 4", version)
	}
	if doc.Default != "default" {
		t.Errorf("default = %q, want default", doc.Default)
	}
	if len(doc.Setups) != 2 {
		t.Fatalf("setups = %d, want 2 (the other setup is preserved)", len(doc.Setups))
	}
	got, ok := findSetup(doc, "default")
	if !ok {
		t.Fatal("the managed setup was not written")
	}
	if want := []string{"shared:a", "shared:b"}; !equalStrings(got.Tools.SkillsOff, want) {
		t.Errorf("skills_off = %v, want %v (sorted)", got.Tools.SkillsOff, want)
	}
	if f.lastIfMatch != `"3"` {
		t.Errorf("If-Match = %q, want %q", f.lastIfMatch, `"3"`)
	}
	if f.lastQuery != "user_id=alice" {
		t.Errorf("query = %q, want user_id=alice", f.lastQuery)
	}
	if f.lastBody["replace"] != true {
		t.Errorf("replace = %v, want true", f.lastBody["replace"])
	}
}

func TestObserveUpToDate(t *testing.T) {
	f := &fakeLocalAI{
		exists: true, version: 2,
		doc: setupDoc{Default: "default", Setups: []setupEntry{{
			ID: "default", Name: "Default",
			Tools: &setupTools{SkillsOff: []string{"a", "b"}, MCPOff: []string{"connector:1"}},
		}}},
	}
	e := f.external(t)
	obs, err := e.Observe(context.Background(), chatSetup("", "default", "Default", true, &chatsetupv1beta1.ChatSetupTools{
		SkillsOff: []string{"b", "a"},
		MCPOff:    []string{"connector:1"},
	}))
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if !obs.ResourceExists || !obs.ResourceUpToDate {
		t.Errorf("exists=%v upToDate=%v, want both true (lists compare as sets)", obs.ResourceExists, obs.ResourceUpToDate)
	}
}

func TestObserveDrift(t *testing.T) {
	cases := map[string]struct {
		doc  setupDoc
		want chatsetupv1beta1.ChatSetupParameters
	}{
		"tools differ": {
			doc:  setupDoc{Default: "default", Setups: []setupEntry{{ID: "default", Name: "Default", Tools: &setupTools{MCPOff: []string{"x"}}}}},
			want: chatsetupv1beta1.ChatSetupParameters{ID: "default", Name: "Default", Default: true},
		},
		"name differs": {
			doc:  setupDoc{Default: "default", Setups: []setupEntry{{ID: "default", Name: "Old"}}},
			want: chatsetupv1beta1.ChatSetupParameters{ID: "default", Name: "New", Default: true},
		},
		"default was removed": {
			doc:  setupDoc{Setups: []setupEntry{{ID: "default", Name: "Default"}}},
			want: chatsetupv1beta1.ChatSetupParameters{ID: "default", Name: "Default", Default: true},
		},
		"still default but should not be": {
			doc:  setupDoc{Default: "default", Setups: []setupEntry{{ID: "default", Name: "Default"}}},
			want: chatsetupv1beta1.ChatSetupParameters{ID: "default", Name: "Default"},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := &fakeLocalAI{exists: true, version: 1, doc: tc.doc}
			e := f.external(t)
			cr := chatSetup("", tc.want.ID, tc.want.Name, tc.want.Default, nil)
			obs, err := e.Observe(context.Background(), cr)
			if err != nil {
				t.Fatalf("Observe: %v", err)
			}
			if !obs.ResourceExists || obs.ResourceUpToDate {
				t.Errorf("exists=%v upToDate=%v, want exists and not up to date", obs.ResourceExists, obs.ResourceUpToDate)
			}
		})
	}
}

func TestUpdateClearsDefault(t *testing.T) {
	f := &fakeLocalAI{
		exists: true, version: 1,
		doc: setupDoc{Default: "default", Setups: []setupEntry{{ID: "default", Name: "Default"}, {ID: "other", Name: "Other"}}},
	}
	e := f.external(t)
	cr := chatSetup("", "default", "Default", false, nil)
	if _, err := e.Update(context.Background(), cr); err != nil {
		t.Fatalf("Update: %v", err)
	}
	doc, _ := f.state()
	if doc.Default != "" {
		t.Errorf("default = %q, want cleared", doc.Default)
	}
	if len(doc.Setups) != 2 {
		t.Errorf("setups = %d, want 2", len(doc.Setups))
	}
}

func TestDeleteRemovesSetupAndClearsDefault(t *testing.T) {
	f := &fakeLocalAI{
		exists: true, version: 5,
		doc: setupDoc{Default: "default", Setups: []setupEntry{{ID: "default", Name: "Default"}, {ID: "other", Name: "Other"}}},
	}
	e := f.external(t)
	if _, err := e.Delete(context.Background(), chatSetup("", "default", "Default", true, nil)); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	doc, version := f.state()
	if version != 6 {
		t.Errorf("version = %d, want 6", version)
	}
	if _, ok := findSetup(doc, "default"); ok {
		t.Error("the managed setup was not removed")
	}
	if doc.Default != "" {
		t.Errorf("default = %q, want cleared", doc.Default)
	}
	if _, ok := findSetup(doc, "other"); !ok {
		t.Error("the other setup was removed")
	}
}

func TestDeleteKeepsAnotherDefault(t *testing.T) {
	f := &fakeLocalAI{
		exists: true, version: 1,
		doc: setupDoc{Default: "other", Setups: []setupEntry{{ID: "default", Name: "Default"}, {ID: "other", Name: "Other"}}},
	}
	e := f.external(t)
	if _, err := e.Delete(context.Background(), chatSetup("", "default", "Default", false, nil)); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	doc, _ := f.state()
	if doc.Default != "other" {
		t.Errorf("default = %q, want other", doc.Default)
	}
}

func TestDeleteMissingIsNoOp(t *testing.T) {
	f := &fakeLocalAI{}
	e := f.external(t)
	if _, err := e.Delete(context.Background(), chatSetup("", "default", "Default", true, nil)); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if f.puts != 0 {
		t.Errorf("puts = %d, want 0", f.puts)
	}
}

func TestInvalidFileIsRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"name":"setups","exists":true,"version":2,"valid":false,"errors":["setups: bad"],"data":{}}`)
	}))
	defer srv.Close()
	e := &external{cfg: laiclient.Config{BaseURL: srv.URL + "/"}, httpClient: srv.Client()}
	if _, err := e.Observe(context.Background(), chatSetup("", "default", "Default", true, nil)); err == nil {
		t.Fatal("Observe of an invalid file succeeded, want an error (never overwrite it)")
	}
}

func TestCreateExpandsAllOff(t *testing.T) {
	f := &fakeLocalAI{
		exists: true, version: 1,
		doc: setupDoc{Setups: []setupEntry{{ID: "other", Name: "Other"}}},
		skills: []testSkill{
			{ID: "shared:a", Name: "a", Layer: "shared"},
			{ID: "personal:b", Name: "b", Layer: "personal"},
			{ID: "shared:keep", Name: "keep", Layer: "shared"},
			{ID: "builtin:load", Name: "load_skill", Layer: "builtin"},
		},
		connectors: []testConnector{
			{ID: "c1", Name: "GitOps · Gitea"},
			{ID: "c2", Name: "agent · Gitea"},
			{ID: "c3", Name: "Other"},
		},
	}
	e := f.external(t)
	cr := chatSetup("alice", "default", "Default", true, &chatsetupv1beta1.ChatSetupTools{
		SkillsOffAll: true,
		SkillsOn:     []string{"keep", "shared:a"}, // by plain name and by qualified id
		MCPOffAll:    true,
		MCPOn:        []string{"GitOps · Gitea", "c3"},
	})
	if _, err := e.Create(context.Background(), cr); err != nil {
		t.Fatalf("Create: %v", err)
	}
	doc, _ := f.state()
	got, ok := findSetup(doc, "default")
	if !ok {
		t.Fatal("the managed setup was not written")
	}
	if want := []string{"personal:b"}; !equalStrings(got.Tools.SkillsOff, want) {
		t.Errorf("skills_off = %v, want %v (builtins never touched, exceptions kept)", got.Tools.SkillsOff, want)
	}
	if want := []string{"connector:c2"}; !equalStrings(got.Tools.MCPOff, want) {
		t.Errorf("mcp_off = %v, want %v", got.Tools.MCPOff, want)
	}
	obs, err := e.Observe(context.Background(), cr)
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if !obs.ResourceExists || !obs.ResourceUpToDate {
		t.Errorf("exists=%v upToDate=%v after Create, want both true", obs.ResourceExists, obs.ResourceUpToDate)
	}
}

func TestObserveAllOffDriftsWhenAToolIsAdded(t *testing.T) {
	f := &fakeLocalAI{
		exists: true, version: 1,
		doc: setupDoc{Default: "default", Setups: []setupEntry{{
			ID: "default", Name: "Default",
			Tools: &setupTools{SkillsOff: []string{"shared:a"}},
		}}},
		skills: []testSkill{
			{ID: "shared:a", Name: "a", Layer: "shared"},
			{ID: "shared:new", Name: "new", Layer: "shared"},
		},
	}
	e := f.external(t)
	obs, err := e.Observe(context.Background(), chatSetup("", "default", "Default", true, &chatsetupv1beta1.ChatSetupTools{SkillsOffAll: true}))
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if !obs.ResourceExists || obs.ResourceUpToDate {
		t.Errorf("exists=%v upToDate=%v, want exists and drift after a new skill appeared", obs.ResourceExists, obs.ResourceUpToDate)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
