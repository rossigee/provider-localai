package skill

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	laiclient "github.com/rossigee/localai-client/client"
	skillv1beta1 "github.com/rossigee/provider-localai/apis/skill/v1beta1"
	"github.com/rossigee/provider-localai/internal/clients"
)

func skillCR(name string) *skillv1beta1.Skill {
	return &skillv1beta1.Skill{
		ObjectMeta: metav1.ObjectMeta{Namespace: "tenant-a", Name: name},
		Spec: skillv1beta1.SkillSpec{ForProvider: skillv1beta1.SkillParameters{
			Layer:   "personal",
			Name:    name,
			Content: "c",
		}},
	}
}

func skillExternal(t *testing.T, h http.HandlerFunc) *external {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	cfg := laiclient.Config{BaseURL: srv.URL, APIKey: "k"}
	c, err := laiclient.New(context.Background(), cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	raw, err := clients.NewRawClient(cfg)
	if err != nil {
		t.Fatalf("NewRawClient: %v", err)
	}
	return &external{client: c, raw: raw}
}

func TestSkillPathIncludesProjectForProjectLayer(t *testing.T) {
	p := skillv1beta1.SkillParameters{Layer: "project", Name: "overview", ProjectID: "abc123"}
	want := "/api/chats/skills/project/overview?project=abc123"
	if got := skillPath(p); got != want {
		t.Fatalf("skillPath = %q, want %q", got, want)
	}
}

func TestObserveProjectSkillUsesProjectQuery(t *testing.T) {
	e := skillExternal(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chats/skills/project/overview" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if got := r.URL.Query().Get("project"); got != "p1" {
			t.Errorf("project = %q, want p1", got)
		}
		_, _ = io.WriteString(w, `{"name":"overview","layer":"project","description":"d","body":"c"}`)
	})
	cr := skillCR("overview")
	cr.Spec.ForProvider.Layer = "project"
	cr.Spec.ForProvider.ProjectID = "p1"
	cr.Spec.ForProvider.Description = "d"
	obs, err := e.Observe(context.Background(), cr)
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if !obs.ResourceExists || !obs.ResourceUpToDate {
		t.Fatalf("obs = %+v, want exists and up to date", obs)
	}
}

func TestObserveLooksUpByLayerAndName(t *testing.T) {
	e := skillExternal(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chats/skills/personal/research" {
			t.Errorf("path = %s, want /api/chats/skills/personal/research", r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"name":"research","layer":"personal","description":"","body":"c","editable":true}`)
	})
	obs, err := e.Observe(context.Background(), skillCR("research"))
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if !obs.ResourceExists || !obs.ResourceUpToDate {
		t.Errorf("observation = %+v, want existing and up to date", obs)
	}
}

func TestObserveDetectsBodyDrift(t *testing.T) {
	e := skillExternal(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"name":"research","layer":"personal","description":"","body":"old","editable":true}`)
	})
	obs, err := e.Observe(context.Background(), skillCR("research"))
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if !obs.ResourceExists || obs.ResourceUpToDate {
		t.Errorf("observation = %+v, want existing but not up to date", obs)
	}
}

func TestObserveMissingSkillDoesNotExist(t *testing.T) {
	e := skillExternal(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":"not found"}`)
	})
	obs, err := e.Observe(context.Background(), skillCR("research"))
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if obs.ResourceExists {
		t.Errorf("ResourceExists = true, want false for a 404")
	}
}

func TestUpdatePutsToLayerAndName(t *testing.T) {
	e := skillExternal(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/api/chats/skills/personal/research" {
			t.Errorf("request = %s %s, want PUT /api/chats/skills/personal/research", r.Method, r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"name":"research","layer":"personal","description":"","body":"c","editable":true}`)
	})
	if _, err := e.Update(context.Background(), skillCR("research")); err != nil {
		t.Fatalf("Update: %v", err)
	}
}

func TestSkillPathIncludesOwnerImpersonation(t *testing.T) {
	for _, tc := range []struct {
		name string
		p    skillv1beta1.SkillParameters
		want string
	}{
		{"project with owner", skillv1beta1.SkillParameters{Layer: "project", Name: "overview", ProjectID: "abc123", Owner: "user-1"}, "/api/chats/skills/project/overview?project=abc123&user_id=user-1"},
		{"project without owner", skillv1beta1.SkillParameters{Layer: "project", Name: "overview", ProjectID: "abc123"}, "/api/chats/skills/project/overview?project=abc123"},
		{"personal with owner", skillv1beta1.SkillParameters{Layer: "personal", Name: "research", Owner: "user-1"}, "/api/chats/skills/personal/research?user_id=user-1"},
		{"shared without owner", skillv1beta1.SkillParameters{Layer: "shared", Name: "gitops-flow"}, "/api/chats/skills/shared/gitops-flow"},
	} {
		if got := skillPath(tc.p); got != tc.want {
			t.Errorf("%s: skillPath = %q, want %q", tc.name, got, tc.want)
		}
	}
	if got, want := skillsCollectionPath(skillv1beta1.SkillParameters{Layer: "project", Owner: "user-1"}), "/api/chats/skills?user_id=user-1"; got != want {
		t.Errorf("skillsCollectionPath = %q, want %q", got, want)
	}
}

func TestProjectSkillOwnerImpersonationOnAllCalls(t *testing.T) {
	const owner = "user-1"
	check := func(what string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if got := r.URL.Query().Get("user_id"); got != owner {
				t.Errorf("%s user_id = %q, want %q", what, got, owner)
			}
			if r.URL.Query().Get("project") != "p1" && r.URL.Path != "/api/chats/skills" {
				t.Errorf("%s project = %q, want p1", what, r.URL.Query().Get("project"))
			}
			_, _ = io.WriteString(w, `{"name":"overview","layer":"project","description":"d","body":"c"}`)
		}
	}
	cr := skillCR("overview")
	cr.Spec.ForProvider.Layer = "project"
	cr.Spec.ForProvider.ProjectID = "p1"
	cr.Spec.ForProvider.Owner = owner
	cr.Spec.ForProvider.Description = "d"

	e := skillExternal(t, check("observe"))
	if _, err := e.Observe(context.Background(), cr); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	e = skillExternal(t, check("create"))
	if _, err := e.Create(context.Background(), cr); err != nil {
		t.Fatalf("Create: %v", err)
	}
	e = skillExternal(t, check("update"))
	if _, err := e.Update(context.Background(), cr); err != nil {
		t.Fatalf("Update: %v", err)
	}
	e = skillExternal(t, check("delete"))
	if _, err := e.Delete(context.Background(), cr); err != nil {
		t.Fatalf("Delete: %v", err)
	}
}

func TestPersonalSkillOwnerImpersonationOnAllCalls(t *testing.T) {
	const owner = "user-1"
	check := func(what string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if got := r.URL.Query().Get("user_id"); got != owner {
				t.Errorf("%s user_id = %q, want %q", what, got, owner)
			}
			if r.URL.Query().Get("project") != "" {
				t.Errorf("%s unexpected project=%q", what, r.URL.Query().Get("project"))
			}
			_, _ = io.WriteString(w, `{"name":"research","layer":"personal","description":"d","body":"c"}`)
		}
	}
	cr := skillCR("research")
	cr.Spec.ForProvider.Layer = "personal"
	cr.Spec.ForProvider.Owner = owner
	cr.Spec.ForProvider.Description = "d"

	e := skillExternal(t, check("observe"))
	if _, err := e.Observe(context.Background(), cr); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	e = skillExternal(t, check("create"))
	if _, err := e.Create(context.Background(), cr); err != nil {
		t.Fatalf("Create: %v", err)
	}
	e = skillExternal(t, check("update"))
	if _, err := e.Update(context.Background(), cr); err != nil {
		t.Fatalf("Update: %v", err)
	}
	e = skillExternal(t, check("delete"))
	if _, err := e.Delete(context.Background(), cr); err != nil {
		t.Fatalf("Delete: %v", err)
	}
}

func TestDeleteToleratesMissingSkill(t *testing.T) {
	e := skillExternal(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete || r.URL.Path != "/api/chats/skills/personal/research" {
			t.Errorf("request = %s %s, want DELETE /api/chats/skills/personal/research", r.Method, r.URL.Path)
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":"not found"}`)
	})
	if _, err := e.Delete(context.Background(), skillCR("research")); err != nil {
		t.Fatalf("Delete of an already-gone skill returned %v, want nil", err)
	}
}

func TestObserveIgnoresWhitespaceLocalAITrims(t *testing.T) {
	const stored = `{"name":"research","layer":"personal","description":"","body":"# Title\n\nText","editable":true}`
	for name, tc := range map[string]struct {
		content  string
		upToDate bool
	}{
		"block scalar newline": {"# Title\n\nText\n", true},
		"windows line ends":    {"# Title\r\n\r\nText\r\n", true},
		"same text":            {"# Title\n\nText", true},
		"inner blank line":     {"# Title\nText\n", false},
		"changed word":         {"# Title\n\nTexts\n", false},
	} {
		t.Run(name, func(t *testing.T) {
			e := skillExternal(t, func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, stored)
			})
			cr := skillCR("research")
			cr.Spec.ForProvider.Content = tc.content
			obs, err := e.Observe(context.Background(), cr)
			if err != nil {
				t.Fatalf("Observe: %v", err)
			}
			if !obs.ResourceExists || obs.ResourceUpToDate != tc.upToDate {
				t.Errorf("observation = %+v, want existing and up to date = %v", obs, tc.upToDate)
			}
		})
	}
}
