package mailconnection

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/crossplane/crossplane-runtime/v2/pkg/meta"
	xpv1 "github.com/crossplane/crossplane/apis/v2/core/v2"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	laiclient "github.com/rossigee/localai-client/client"
	mailconnectionv1beta1 "github.com/rossigee/provider-localai/apis/mailconnection/v1beta1"
	"github.com/rossigee/provider-localai/internal/clients"
)

const testNamespace = "crossplane-system"

type fakeLocalAI struct {
	mu       sync.Mutex
	bindings map[string]map[string]any
	nextID   int
	// captured request payloads for assertions
	postBodys []map[string]any
	putBodys  []map[string]any
	testCalls int
	failPUT   bool
	queries   []string
}

func newFakeLocalAI() *fakeLocalAI {
	return &fakeLocalAI{bindings: map[string]map[string]any{}, nextID: 1}
}

func (f *fakeLocalAI) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/chats/connectors", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.queries = append(f.queries, r.URL.RawQuery)
		switch r.Method {
		case http.MethodGet:
			list := make([]map[string]any, 0, len(f.bindings))
			for _, b := range f.bindings {
				list = append(list, b)
			}
			writeJSON(w, map[string]any{"connectors": list, "shared": []any{}, "sharing": true})
		case http.MethodPost:
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.postBodys = append(f.postBodys, body)
			if refuseToolOnlyListen(w, body) {
				return
			}
			for _, b := range f.bindings {
				if b["name"] == body["name"] {
					w.WriteHeader(http.StatusConflict)
					_, _ = fmt.Fprint(w, `{"error":{"message":"a connection with this name exists"}}`)
					return
				}
			}
			id := fmt.Sprintf("conn-%d", f.nextID)
			f.nextID++
			b := map[string]any{
				"id": id, "name": body["name"], "kind": body["kind"], "agent_id": "",
				"enabled": false, "write_mode": body["write_mode"], "has_token": true,
			}
			f.bindings[id] = b
			w.WriteHeader(http.StatusCreated)
			writeJSON(w, b)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
	mux.HandleFunc("/api/chats/connectors/", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/api/chats/connectors/")
		f.mu.Lock()
		defer f.mu.Unlock()
		f.queries = append(f.queries, r.URL.RawQuery)
		if strings.HasSuffix(id, "/test") {
			realID := strings.TrimSuffix(id, "/test")
			if _, ok := f.bindings[realID]; !ok {
				w.WriteHeader(http.StatusNotFound)
				_, _ = fmt.Fprint(w, `{"error":{"message":"not found"}}`)
				return
			}
			f.testCalls++
			writeJSON(w, map[string]any{"ok": true})
			return
		}
		b, ok := f.bindings[id]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = fmt.Fprint(w, `{"error":{"message":"not found"}}`)
			return
		}
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, b)
		case http.MethodPut:
			if f.failPUT {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = fmt.Fprint(w, `{"error":{"message":"boom"}}`)
				return
			}
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.putBodys = append(f.putBodys, body)
			if refuseToolOnlyListen(w, body) {
				return
			}
			for k, v := range body {
				if k == "token" && v != "" {
					b["has_token"] = true
					continue
				}
				if k == "token" {
					continue // empty token keeps the stored one; it is not persisted here
				}
				b[k] = v
			}
			writeJSON(w, b)
		case http.MethodDelete:
			delete(f.bindings, id)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
	return mux
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// refuseToolOnlyListen mirrors LocalAI: mail (tool-only) refuses enabled /
// accept_any with 400 "a tool-only connection does not listen".
func refuseToolOnlyListen(w http.ResponseWriter, body map[string]any) bool {
	if _, has := body["enabled"]; has {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprint(w, `{"error":{"message":"a tool-only connection does not listen"}}`)
		return true
	}
	if _, has := body["accept_any"]; has {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprint(w, `{"error":{"message":"a tool-only connection does not listen"}}`)
		return true
	}
	return false
}

func testCR(name string) *mailconnectionv1beta1.MailConnection {
	return &mailconnectionv1beta1.MailConnection{
		ObjectMeta: metav1.ObjectMeta{Namespace: testNamespace, Name: name},
		Spec: mailconnectionv1beta1.MailConnectionSpec{
			ForProvider: mailconnectionv1beta1.MailConnectionParameters{
				Name:     name,
				Address:  "egon@example.com",
				Username: "egon@example.com",
				PasswordSecretRef: xpv1.SecretKeySelector{
					SecretReference: xpv1.SecretReference{Namespace: testNamespace, Name: "mail-pw"},
					Key:             "password",
				},
				IMAP:      mailconnectionv1beta1.MailEndpoint{Host: "imap.example.com", Port: 993, Security: "tls"},
				SMTP:      mailconnectionv1beta1.MailEndpoint{Host: "smtp.example.com", Port: 587, Security: "starttls"},
				WriteMode: "propose",
			},
		},
	}
}

func newExternal(t *testing.T, srv *httptest.Server, kube client.Client) *external {
	t.Helper()
	cfg := laiclient.Config{BaseURL: srv.URL, APIKey: "test-key"}
	raw, err := clients.NewRawClient(cfg)
	if err != nil {
		t.Fatalf("NewRawClient: %v", err)
	}
	return &external{cfg: cfg, raw: raw, kube: kube}
}

func newKube(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	s := runtime.NewScheme()
	if err := corev1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	if err := mailconnectionv1beta1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	return fake.NewClientBuilder().WithScheme(s).WithObjects(objs...).Build()
}

func passwordSecret(password string) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: testNamespace, Name: "mail-pw"},
		Data:       map[string][]byte{"password": []byte(password)},
	}
}

func newCR() *mailconnectionv1beta1.MailConnection { return testCR("egon-mail") }

func TestCreateCreatesBindingAndSetsExternalName(t *testing.T) {
	fs := newFakeLocalAI()
	srv := httptest.NewServer(fs.handler())
	defer srv.Close()
	kb := newKube(t, passwordSecret("s3cret"))
	e := newExternal(t, srv, kb)

	cr := newCR()
	create, err := e.Create(context.Background(), cr)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	id := meta.GetExternalName(cr)
	if id == "" {
		t.Fatal("external name not set")
	}
	_ = create
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if len(fs.postBodys) != 1 {
		t.Fatalf("expected 1 POST, got %d", len(fs.postBodys))
	}
	body := fs.postBodys[0]
	if body["kind"] != "mail" {
		t.Errorf("kind = %v, want mail", body["kind"])
	}
	if body["name"] != "egon-mail" {
		t.Errorf("name = %v", body["name"])
	}
	tok, _ := body["token"].(string)
	var acct map[string]any
	if err := json.Unmarshal([]byte(tok), &acct); err != nil {
		t.Fatalf("token is not account JSON: %v", err)
	}
	if acct["address"] != "egon@example.com" || acct["password"] != "s3cret" {
		t.Errorf("unexpected account payload: %v keys", keysOf(acct))
	}
	if acct["username"] != "egon@example.com" {
		t.Errorf("username = %v", acct["username"])
	}
	if _, has := body["enabled"]; has {
		t.Errorf("POST must omit enabled for tool-only mail, got %v", body["enabled"])
	}
	if _, has := body["agent_id"]; has {
		t.Errorf("POST must omit agent_id for tool-only mail, got %v", body["agent_id"])
	}
}

func TestCreateOmitsEnabledEvenWhenSpecSetsIt(t *testing.T) {
	fs := newFakeLocalAI()
	srv := httptest.NewServer(fs.handler())
	defer srv.Close()
	kb := newKube(t, passwordSecret("s3cret"))
	e := newExternal(t, srv, kb)

	cr := newCR()
	enabled := true
	cr.Spec.ForProvider.Enabled = &enabled
	if _, err := e.Create(context.Background(), cr); err != nil {
		t.Fatalf("Create: %v", err)
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if len(fs.postBodys) != 1 {
		t.Fatalf("expected 1 POST, got %d", len(fs.postBodys))
	}
	if _, has := fs.postBodys[0]["enabled"]; has {
		t.Fatalf("spec.enabled must not be sent; got %v", fs.postBodys[0]["enabled"])
	}
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestObserveNotExistsWithoutExternalName(t *testing.T) {
	fs := newFakeLocalAI()
	srv := httptest.NewServer(fs.handler())
	defer srv.Close()
	kb := newKube(t, passwordSecret("s3cret"))
	e := newExternal(t, srv, kb)
	obs, err := e.Observe(context.Background(), newCR())
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if obs.ResourceExists {
		t.Fatal("expected ResourceExists=false before creation")
	}
}

func TestObserveAfterCreateIsUpToDate(t *testing.T) {
	fs := newFakeLocalAI()
	srv := httptest.NewServer(fs.handler())
	defer srv.Close()
	kb := newKube(t, passwordSecret("s3cret"))
	e := newExternal(t, srv, kb)

	cr := newCR()
	if _, err := e.Create(context.Background(), cr); err != nil {
		t.Fatalf("Create: %v", err)
	}
	obs, err := e.Observe(context.Background(), cr)
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if !obs.ResourceExists || !obs.ResourceUpToDate {
		t.Fatalf("want exists+uptodate, got %+v", obs)
	}
}

func TestPasswordRotationTriggersResend(t *testing.T) {
	fs := newFakeLocalAI()
	srv := httptest.NewServer(fs.handler())
	defer srv.Close()
	kb := newKube(t, passwordSecret("s3cret"))
	e := newExternal(t, srv, kb)

	cr := newCR()
	if _, err := e.Create(context.Background(), cr); err != nil {
		t.Fatalf("Create: %v", err)
	}
	// rotate the password in the secret
	kb2 := newKube(t, passwordSecret("rotated"))
	e = newExternal(t, srv, kb2)
	obs, err := e.Observe(context.Background(), cr)
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if obs.ResourceUpToDate {
		t.Fatal("expected drift after password rotation")
	}
	if _, err := e.Update(context.Background(), cr); err != nil {
		t.Fatalf("Update: %v", err)
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if len(fs.putBodys) != 1 {
		t.Fatalf("expected 1 PUT, got %d", len(fs.putBodys))
	}
	tok, _ := fs.putBodys[0]["token"].(string)
	if !strings.Contains(tok, "rotated") {
		t.Fatalf("expected PUT to carry the new password, got token %q", tok)
	}
}

func TestPasswordUnchangedSendsNoTokenOnUpdate(t *testing.T) {
	fs := newFakeLocalAI()
	srv := httptest.NewServer(fs.handler())
	defer srv.Close()
	kb := newKube(t, passwordSecret("s3cret"))
	e := newExternal(t, srv, kb)

	cr := newCR()
	cr.Spec.ForProvider.WriteMode = "auto" // start with drift so Update runs
	if _, err := e.Create(context.Background(), cr); err != nil {
		t.Fatalf("Create: %v", err)
	}
	cr.Spec.ForProvider.WriteMode = "off" // drift the write mode back
	if _, err := e.Update(context.Background(), cr); err != nil {
		t.Fatalf("Update: %v", err)
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if len(fs.putBodys) != 1 {
		t.Fatalf("expected 1 PUT, got %d", len(fs.putBodys))
	}
	if tok, _ := fs.putBodys[0]["token"].(string); tok != "" {
		t.Fatalf("expected PUT without token, got %q", tok)
	}
}

func TestDeleteIsIdempotent(t *testing.T) {
	fs := newFakeLocalAI()
	srv := httptest.NewServer(fs.handler())
	defer srv.Close()
	kb := newKube(t, passwordSecret("s3cret"))
	e := newExternal(t, srv, kb)

	cr := newCR()
	if _, err := e.Create(context.Background(), cr); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := e.Delete(context.Background(), cr); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := e.Delete(context.Background(), cr); err != nil {
		t.Fatalf("second Delete: %v", err)
	}
}

func TestCreateAdoptsExistingBindingWithSameName(t *testing.T) {
	fs := newFakeLocalAI()
	fs.bindings["existing-1"] = map[string]any{"id": "existing-1", "name": "egon-mail", "kind": "mail", "enabled": false, "write_mode": "off", "agent_id": "", "has_token": true}
	srv := httptest.NewServer(fs.handler())
	defer srv.Close()
	kb := newKube(t, passwordSecret("s3cret"))
	e := newExternal(t, srv, kb)

	cr := newCR()
	if _, err := e.Create(context.Background(), cr); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if id := meta.GetExternalName(cr); id != "existing-1" {
		t.Fatalf("external name = %q, want existing-1", id)
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if len(fs.postBodys) != 1 {
		t.Fatalf("adoption should POST once then adopt, got %d POSTs", len(fs.postBodys))
	}
}

func TestTestAnnotationTriggersConnectorTest(t *testing.T) {
	fs := newFakeLocalAI()
	srv := httptest.NewServer(fs.handler())
	defer srv.Close()
	kb := newKube(t, passwordSecret("s3cret"))
	e := newExternal(t, srv, kb)

	cr := newCR()
	if _, err := e.Create(context.Background(), cr); err != nil {
		t.Fatalf("Create: %v", err)
	}
	ann := map[string]string{}
	for k, v := range cr.GetAnnotations() {
		ann[k] = v
	}
	ann[TestAnnotation] = "2026-12-07T00:00:00Z"
	cr.SetAnnotations(ann)
	if _, err := e.Observe(context.Background(), cr); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if fs.testCalls != 1 {
		t.Fatalf("expected 1 test call, got %d", fs.testCalls)
	}
	if cr.Status.AtProvider.LastTestResult != "ok" {
		t.Fatalf("LastTestResult = %q", cr.Status.AtProvider.LastTestResult)
	}
	if cr.Status.AtProvider.LastTestTriggeredAt != "2026-12-07T00:00:00Z" {
		t.Fatalf("LastTestTriggeredAt = %q", cr.Status.AtProvider.LastTestTriggeredAt)
	}
}

func TestOwnerImpersonationSentOnConnectorCalls(t *testing.T) {
	fs := newFakeLocalAI()
	srv := httptest.NewServer(fs.handler())
	defer srv.Close()
	kb := newKube(t, passwordSecret("s3cret"))
	e := newExternal(t, srv, kb)

	cr := newCR()
	cr.Spec.ForProvider.Owner = "user-123"
	if _, err := e.Create(context.Background(), cr); err != nil {
		t.Fatalf("Create: %v", err)
	}
	fs.mu.Lock()
	queries := append([]string(nil), fs.queries...)
	fs.mu.Unlock()
	for i, q := range queries {
		if !strings.Contains(q, "user_id=user-123") {
			t.Errorf("request %d query %q missing user_id=user-123", i, q)
		}
	}

	fs.mu.Lock()
	fs.queries = nil
	fs.mu.Unlock()
	o, err := e.Observe(context.Background(), cr)
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if !o.ResourceExists {
		t.Fatal("expected the binding to exist for the owner")
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	for i, q := range fs.queries {
		if !strings.Contains(q, "user_id=user-123") {
			t.Errorf("observe request %d query %q missing user_id=user-123", i, q)
		}
	}
}

func TestNoOwnerSendsNoUserIDParam(t *testing.T) {
	fs := newFakeLocalAI()
	srv := httptest.NewServer(fs.handler())
	defer srv.Close()
	kb := newKube(t, passwordSecret("s3cret"))
	e := newExternal(t, srv, kb)

	cr := newCR()
	if _, err := e.Create(context.Background(), cr); err != nil {
		t.Fatalf("Create: %v", err)
	}
	for i, q := range fs.queries {
		if q != "" {
			t.Errorf("request %d unexpectedly has query %q", i, q)
		}
	}
}
