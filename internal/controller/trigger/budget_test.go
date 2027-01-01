package trigger

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/crossplane/crossplane-runtime/v2/pkg/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	laiclient "github.com/rossigee/localai-client/client"
	triggerv1beta1 "github.com/rossigee/provider-localai/apis/trigger/v1beta1"
	"github.com/rossigee/provider-localai/internal/clients"
)

// budgetFake is a stateful LocalAI stand-in covering the trigger routes plus
// the chat routes the provider-managed budget source chat uses: the skill and
// connector libraries (for all-off expansion), chat create/read/delete, and
// the per-chat skills/mcp/addons switch and tools views.
type budgetFake struct {
	mu sync.Mutex

	skills     []map[string]string // library: {id,name,layer}
	connectors []map[string]string // library: {id,name}

	budgetChat        *fakeChat // nil until created
	triggerSourceID   string
	triggerExternalID string

	createdChat   bool
	deletedChat   bool
	switchApplied map[string][]string // "skills"/"mcp"/"addons" -> last off list
}

type fakeChat struct {
	id        string
	title     string
	skillsOff map[string]bool
	mcpOff    map[string]bool
	addonsOff map[string]bool
	// enabledSkills and onConnectors/onAddons are the chat's current switch
	// state as the tools/skills views report it.
	enabledSkills map[string]bool
	onConnectors  map[string]bool
	onAddons      map[string]bool
}

func (f *budgetFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := r.URL.Path
	query := r.URL.Query()

	switch {
	// --- tool libraries for all-off expansion ---
	case path == "/api/chats/skills" && query.Get("chat") == "":
		_ = json.NewEncoder(w).Encode(map[string]any{"skills": f.skills})
	case path == "/api/chats/mcp-connectors":
		_ = json.NewEncoder(w).Encode(map[string]any{"connectors": f.connectors})

	// --- trigger routes ---
	case path == "/api/chats/triggers" && r.Method == http.MethodPost:
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if sc, ok := body["source_chat_id"].(string); ok {
			f.triggerSourceID = sc
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"id":"`+f.triggerExternalID+`","source_chat_id":"`+f.triggerSourceID+`"}`)
	case strings.HasPrefix(path, "/api/chats/triggers/") && r.Method == http.MethodGet:
		_, _ = io.WriteString(w, `{"id":"`+f.triggerExternalID+`","name":"digest","prompt":"p","kind":"schedule","schedule":"daily 08:00","enabled":true,"source_chat_id":"`+f.triggerSourceID+`"}`)
	case strings.HasPrefix(path, "/api/chats/triggers/") && r.Method == http.MethodPut:
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if sc, ok := body["source_chat_id"].(string); ok {
			f.triggerSourceID = sc
		}
		_, _ = io.WriteString(w, `{"id":"`+f.triggerExternalID+`","source_chat_id":"`+f.triggerSourceID+`"}`)

	// --- budget chat create ---
	case path == "/api/chats" && r.Method == http.MethodPost:
		f.createdChat = true
		f.budgetChat = &fakeChat{
			id: "budgetchat1", title: "trigger-tool-budget:tenant-a/digest",
			skillsOff: map[string]bool{}, mcpOff: map[string]bool{}, addonsOff: map[string]bool{},
			enabledSkills: map[string]bool{}, onConnectors: map[string]bool{}, onAddons: map[string]bool{},
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "budgetchat1"})

	// --- budget chat switch + view routes ---
	case f.budgetChat != nil && path == "/api/chats/"+f.budgetChat.id:
		switch r.Method {
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"id": f.budgetChat.id, "title": f.budgetChat.title})
		case http.MethodDelete:
			f.deletedChat = true
			f.budgetChat = nil
			w.WriteHeader(http.StatusNoContent)
		}
	case f.budgetChat != nil && path == "/api/chats/"+f.budgetChat.id+"/skills" && r.Method == http.MethodPut:
		f.applySwitch(w, r, "skills", func(off []string) {
			f.budgetChat.skillsOff = setOf(off)
			f.budgetChat.enabledSkills = complement(off, f.allSkillIDs())
		})
	case f.budgetChat != nil && path == "/api/chats/"+f.budgetChat.id+"/mcp" && r.Method == http.MethodPut:
		f.applySwitch(w, r, "mcp", func(off []string) { f.budgetChat.mcpOff = setOf(off) })
	case f.budgetChat != nil && path == "/api/chats/"+f.budgetChat.id+"/addons" && r.Method == http.MethodPut:
		f.applySwitch(w, r, "addons", func(off []string) { f.budgetChat.addonsOff = setOf(off) })
	case f.budgetChat != nil && path == "/api/chats/skills" && query.Get("chat") != "":
		skills := make([]map[string]any, 0, len(f.skills))
		for _, s := range f.skills {
			skills = append(skills, map[string]any{"id": s["id"], "name": s["name"], "layer": s["layer"], "enabled": f.budgetChat.enabledSkills[s["id"]]})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"skills": skills})
	case f.budgetChat != nil && path == "/api/chats/"+f.budgetChat.id+"/tools":
		conns := make([]map[string]any, 0, len(f.connectors))
		for _, c := range f.connectors {
			conns = append(conns, map[string]any{"id": c["id"], "name": c["name"], "off": !f.budgetChat.onConnectors[c["id"]]})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"connectors": conns, "addons": []any{}})
	default:
		// A budget chat that does not exist reads as 404.
		if strings.HasPrefix(path, "/api/chats/") && r.Method == http.MethodGet {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":"not found"}`)
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":"not found"}`)
	}
}

func (f *budgetFake) allSkillIDs() []string {
	ids := make([]string, 0, len(f.skills))
	for _, s := range f.skills {
		ids = append(ids, s["id"])
	}
	return ids
}

func (f *budgetFake) applySwitch(w http.ResponseWriter, r *http.Request, kind string, apply func([]string)) {
	var body struct {
		Off []string `json:"off"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if f.switchApplied == nil {
		f.switchApplied = map[string][]string{}
	}
	f.switchApplied[kind] = body.Off
	apply(body.Off)
	_, _ = io.WriteString(w, `{}`)
}

func setOf(list []string) map[string]bool {
	m := map[string]bool{}
	for _, v := range list {
		m[v] = true
	}
	return m
}

func complement(off []string, all []string) map[string]bool {
	offSet := setOf(off)
	on := map[string]bool{}
	for _, id := range all {
		if !offSet[id] {
			on[id] = true
		}
	}
	return on
}

func budgetExternal(t *testing.T, f *budgetFake) *external {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	cfg := laiclient.Config{BaseURL: srv.URL, APIKey: "k"}
	hc, err := clients.NewLocalAIHTTPClient(context.Background(), cfg)
	if err != nil {
		t.Fatalf("NewLocalAIHTTPClient: %v", err)
	}
	return &external{cfg: cfg, httpClient: hc}
}

func budgetTriggerCR(budget *triggerv1beta1.ToolBudget) *triggerv1beta1.Trigger {
	enabled := true
	return &triggerv1beta1.Trigger{
		ObjectMeta: metav1.ObjectMeta{Namespace: "tenant-a", Name: "digest"},
		Spec: triggerv1beta1.TriggerSpec{ForProvider: triggerv1beta1.TriggerParameters{
			Name: "digest", Prompt: "p", Kind: "schedule", Schedule: "daily 08:00",
			Enabled: &enabled, ToolBudget: budget,
		}},
	}
}

func TestCreateManagesBudgetChat(t *testing.T) {
	f := &budgetFake{
		triggerExternalID: "tr1",
		skills: []map[string]string{
			{"id": "shared:keep", "name": "keep", "layer": "shared"},
			{"id": "shared:drop", "name": "drop", "layer": "shared"},
			{"id": "builtin:load", "name": "load", "layer": "builtin"},
		},
		connectors: []map[string]string{
			{"id": "c1", "name": "GitOps · Gitea"},
			{"id": "c2", "name": "other"},
		},
	}
	e := budgetExternal(t, f)
	cr := budgetTriggerCR(&triggerv1beta1.ToolBudget{
		SkillsOffAll: true,
		SkillsOn:     []string{"keep"},
		MCPOffAll:    true,
		MCPOn:        []string{"GitOps · Gitea"},
		AddonsOff:    []string{"mail"},
	})
	if _, err := e.Create(context.Background(), cr); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if !f.createdChat {
		t.Fatal("the budget source chat was not created")
	}
	if got := f.switchApplied["skills"]; !equalUnordered(got, []string{"shared:drop"}) {
		t.Errorf("skills off = %v, want [shared:drop] (builtin and the keep exception untouched)", got)
	}
	if got := f.switchApplied["mcp"]; !equalUnordered(got, []string{"connector:c2"}) {
		t.Errorf("mcp off = %v, want [connector:c2] (the GitOps exception kept on)", got)
	}
	if got := f.switchApplied["addons"]; !equalUnordered(got, []string{"mail"}) {
		t.Errorf("addons off = %v, want [mail]", got)
	}
	if f.triggerSourceID != "budgetchat1" {
		t.Errorf("trigger source_chat_id = %q, want budgetchat1", f.triggerSourceID)
	}
}

func TestObserveBudgetChatMissingIsDrift(t *testing.T) {
	f := &budgetFake{triggerExternalID: "tr1", triggerSourceID: "gone"}
	e := budgetExternal(t, f)
	cr := budgetTriggerCR(&triggerv1beta1.ToolBudget{SkillsOffAll: true})
	meta.SetExternalName(cr, "tr1")
	obs, err := e.Observe(context.Background(), cr)
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if !obs.ResourceExists || obs.ResourceUpToDate {
		t.Errorf("observe = %+v, want exists and drift when the budget chat is gone", obs)
	}
}

func TestObserveBudgetChatAdoptedIsDrift(t *testing.T) {
	// The trigger points at a chat that is not this trigger's budget chat.
	f := &budgetFake{triggerExternalID: "tr1", triggerSourceID: "someone-elses-chat"}
	e := budgetExternal(t, f)
	cr := budgetTriggerCR(&triggerv1beta1.ToolBudget{SkillsOffAll: true})
	meta.SetExternalName(cr, "tr1")
	obs, err := e.Observe(context.Background(), cr)
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if obs.ResourceUpToDate {
		t.Error("a source chat that is not the managed budget chat must be drift")
	}
}

func TestObserveNewSkillIsDrift(t *testing.T) {
	f := &budgetFake{
		triggerExternalID: "tr1",
		triggerSourceID:   "budgetchat1",
		budgetChat: &fakeChat{
			id: "budgetchat1", title: "trigger-tool-budget:tenant-a/digest",
			skillsOff: map[string]bool{"shared:old": true}, mcpOff: map[string]bool{}, addonsOff: map[string]bool{},
			enabledSkills: map[string]bool{"shared:old": false, "shared:new": true},
			onConnectors:  map[string]bool{}, onAddons: map[string]bool{},
		},
		skills: []map[string]string{
			{"id": "shared:old", "name": "old", "layer": "shared"},
			{"id": "shared:new", "name": "new", "layer": "shared"},
		},
	}
	e := budgetExternal(t, f)
	cr := budgetTriggerCR(&triggerv1beta1.ToolBudget{SkillsOffAll: true})
	meta.SetExternalName(cr, "tr1")
	obs, err := e.Observe(context.Background(), cr)
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if obs.ResourceUpToDate {
		t.Error("a newly installed skill that is on must be drift until the budget is re-applied")
	}
}

func TestObserveBudgetChatInSync(t *testing.T) {
	f := &budgetFake{
		triggerExternalID: "tr1",
		triggerSourceID:   "budgetchat1",
		budgetChat: &fakeChat{
			id: "budgetchat1", title: "trigger-tool-budget:tenant-a/digest",
			skillsOff: map[string]bool{"shared:drop": true}, mcpOff: map[string]bool{}, addonsOff: map[string]bool{},
			enabledSkills: map[string]bool{"shared:keep": true, "shared:drop": false},
			onConnectors:  map[string]bool{}, onAddons: map[string]bool{},
		},
		skills: []map[string]string{
			{"id": "shared:keep", "name": "keep", "layer": "shared"},
			{"id": "shared:drop", "name": "drop", "layer": "shared"},
		},
	}
	e := budgetExternal(t, f)
	// keep is an exception, so the only skill the budget switches off is
	// shared:drop — exactly the chat's state.
	cr := budgetTriggerCR(&triggerv1beta1.ToolBudget{SkillsOffAll: true, SkillsOn: []string{"keep"}})
	meta.SetExternalName(cr, "tr1")
	obs, err := e.Observe(context.Background(), cr)
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if !obs.ResourceExists || !obs.ResourceUpToDate {
		t.Errorf("observe = %+v, want exists and up to date when the budget chat matches", obs)
	}
}

func TestUpdateReusesBudgetChat(t *testing.T) {
	f := &budgetFake{
		triggerExternalID: "tr1",
		triggerSourceID:   "budgetchat1",
		budgetChat: &fakeChat{id: "budgetchat1", title: "trigger-tool-budget:tenant-a/digest",
			skillsOff: map[string]bool{}, mcpOff: map[string]bool{}, addonsOff: map[string]bool{},
			enabledSkills: map[string]bool{}, onConnectors: map[string]bool{}, onAddons: map[string]bool{}},
		skills: []map[string]string{{"id": "shared:drop", "name": "drop", "layer": "shared"}},
	}
	e := budgetExternal(t, f)
	cr := budgetTriggerCR(&triggerv1beta1.ToolBudget{SkillsOffAll: true})
	meta.SetExternalName(cr, "tr1")
	cr.Status.AtProvider.SourceChatID = "budgetchat1"
	if _, err := e.Update(context.Background(), cr); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if f.createdChat {
		t.Error("Update created a new budget chat instead of reusing the existing one")
	}
	if got := f.switchApplied["skills"]; !equalUnordered(got, []string{"shared:drop"}) {
		t.Errorf("skills off = %v, want [shared:drop]", got)
	}
}

func TestDeleteRemovesBudgetChat(t *testing.T) {
	f := &budgetFake{
		triggerExternalID: "tr1",
		triggerSourceID:   "budgetchat1",
		budgetChat:        &fakeChat{id: "budgetchat1", title: "trigger-tool-budget:tenant-a/digest"},
	}
	e := budgetExternal(t, f)
	cr := budgetTriggerCR(&triggerv1beta1.ToolBudget{SkillsOffAll: true})
	meta.SetExternalName(cr, "tr1")
	cr.Status.AtProvider.SourceChatID = "budgetchat1"
	if _, err := e.Delete(context.Background(), cr); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if !f.deletedChat {
		t.Error("the managed budget chat was not deleted with the trigger")
	}
}

func TestNoToolBudgetLeavesSourceChatAlone(t *testing.T) {
	f := &budgetFake{triggerExternalID: "tr1", triggerSourceID: "chat1"}
	e := budgetExternal(t, f)
	cr := budgetTriggerCR(nil)
	cr.Spec.ForProvider.SourceChatID = "chat1"
	meta.SetExternalName(cr, "tr1")
	obs, err := e.Observe(context.Background(), cr)
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if !obs.ResourceExists || !obs.ResourceUpToDate {
		t.Errorf("observe = %+v, want up to date with no toolBudget", obs)
	}
	if f.createdChat {
		t.Error("a budget chat was created even though toolBudget is unset")
	}
}

func equalUnordered(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	g := map[string]bool{}
	for _, v := range got {
		g[v] = true
	}
	for _, v := range want {
		if !g[v] {
			return false
		}
	}
	return true
}
