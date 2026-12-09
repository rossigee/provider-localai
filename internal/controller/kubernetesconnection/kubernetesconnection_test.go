package kubernetesconnection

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
	kubernetesconnectionv1beta1 "github.com/rossigee/provider-localai/apis/kubernetesconnection/v1beta1"
	"github.com/rossigee/provider-localai/internal/clients"
)

const testNamespace = "crossplane-system"

// testKubeconfig is one context with embedded data, as the add-on requires.
const testKubeconfig = `apiVersion: v1
kind: Config
preferences: {}
clusters:
- cluster:
    certificate-authority-data: Q0VEQQ==
    server: https://192.0.2.10:6443
  name: itx-master
contexts:
- context:
    cluster: itx-master
    user: egon
  name: itx-master
current-context: itx-master
users:
- name: egon
  user:
    token: fake-sa-token
`

// rotatedKubeconfig differs only in the token: same cluster, new credential.
const rotatedKubeconfig = `apiVersion: v1
kind: Config
preferences: {}
clusters:
- cluster:
    certificate-authority-data: Q0VEQQ==
    server: https://192.0.2.10:6443
  name: itx-master
contexts:
- context:
    cluster: itx-master
    user: egon
  name: itx-master
current-context: itx-master
users:
- name: egon
  user:
    token: rotated-sa-token
`

const testResourceKey = "https://192.0.2.10:6443#context=itx-master"

type fakeLocalAI struct {
	mu        sync.Mutex
	bindings  map[string]map[string]any
	nextID    int
	postBodys []map[string]any
	putBodys  []map[string]any
	testCalls int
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
					// LocalAI's checkConnectionName answers duplicates with
					// 400, not 409.
					w.WriteHeader(http.StatusBadRequest)
					_, _ = fmt.Fprintf(w, `{"error":{"code":400,"message":"you already have a connection named %q for this add-on; choose another name"}}`, body["name"])
					return
				}
			}
			id := fmt.Sprintf("conn-%d", f.nextID)
			f.nextID++
			b := map[string]any{
				"id": id, "name": body["name"], "kind": body["kind"], "agent_id": "",
				"enabled": false, "write_mode": body["write_mode"], "has_token": true,
				"resources": body["resources"],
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

// refuseToolOnlyListen mirrors LocalAI: kubernetes (tool-only) refuses
// enabled / accept_any with 400 "a tool-only connection does not listen".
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

func testCR(name string) *kubernetesconnectionv1beta1.KubernetesConnection {
	return &kubernetesconnectionv1beta1.KubernetesConnection{
		ObjectMeta: metav1.ObjectMeta{Namespace: testNamespace, Name: name},
		Spec: kubernetesconnectionv1beta1.KubernetesConnectionSpec{
			ForProvider: kubernetesconnectionv1beta1.KubernetesConnectionParameters{
				Name: name,
				KubeconfigSecretRef: xpv1.SecretKeySelector{
					SecretReference: xpv1.SecretReference{Namespace: testNamespace, Name: "kubeconfig-itx-master"},
					Key:             "kubeconfig",
				},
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
	if err := kubernetesconnectionv1beta1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	return fake.NewClientBuilder().WithScheme(s).WithObjects(objs...).Build()
}

func kubeconfigSecret(kubeconfig string) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: testNamespace, Name: "kubeconfig-itx-master"},
		Data:       map[string][]byte{"kubeconfig": []byte(kubeconfig)},
	}
}

func newCR() *kubernetesconnectionv1beta1.KubernetesConnection { return testCR("egon-itx-master") }

func TestCreateCreatesBindingAndSetsExternalName(t *testing.T) {
	fs := newFakeLocalAI()
	srv := httptest.NewServer(fs.handler())
	defer srv.Close()
	kb := newKube(t, kubeconfigSecret(testKubeconfig))
	e := newExternal(t, srv, kb)

	cr := newCR()
	if _, err := e.Create(context.Background(), cr); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if id := meta.GetExternalName(cr); id == "" {
		t.Fatal("external name not set")
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if len(fs.postBodys) != 1 {
		t.Fatalf("expected 1 POST, got %d", len(fs.postBodys))
	}
	body := fs.postBodys[0]
	if body["kind"] != "kubernetes" {
		t.Errorf("kind = %v, want kubernetes", body["kind"])
	}
	if body["name"] != "egon-itx-master" {
		t.Errorf("name = %v", body["name"])
	}
	if tok, _ := body["token"].(string); tok != testKubeconfig {
		t.Errorf("token = %q, want the kubeconfig verbatim", tok)
	}
	res, _ := body["resources"].([]any)
	if len(res) != 1 || res[0] != testResourceKey {
		t.Errorf("resources = %v, want [%s]", body["resources"], testResourceKey)
	}
	if body["write_mode"] != "propose" {
		t.Errorf("write_mode = %v, want the propose default", body["write_mode"])
	}
	if _, has := body["enabled"]; has {
		t.Errorf("POST must omit enabled for tool-only kubernetes, got %v", body["enabled"])
	}
	if _, has := body["agent_id"]; has {
		t.Errorf("POST must omit agent_id for tool-only kubernetes, got %v", body["agent_id"])
	}
	if cr.Status.AtProvider.Server != "https://192.0.2.10:6443" || cr.Status.AtProvider.Context != "itx-master" {
		t.Errorf("status server/context = %q/%q", cr.Status.AtProvider.Server, cr.Status.AtProvider.Context)
	}
	if cr.Status.AtProvider.CredentialHash == "" {
		t.Error("credential hash not recorded")
	}
}

func TestCreateOmitsEnabledEvenWhenSpecSetsIt(t *testing.T) {
	fs := newFakeLocalAI()
	srv := httptest.NewServer(fs.handler())
	defer srv.Close()
	kb := newKube(t, kubeconfigSecret(testKubeconfig))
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

func TestObserveNotExistsWithoutExternalName(t *testing.T) {
	fs := newFakeLocalAI()
	srv := httptest.NewServer(fs.handler())
	defer srv.Close()
	kb := newKube(t, kubeconfigSecret(testKubeconfig))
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
	kb := newKube(t, kubeconfigSecret(testKubeconfig))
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

func TestKubeconfigRotationTriggersResend(t *testing.T) {
	fs := newFakeLocalAI()
	srv := httptest.NewServer(fs.handler())
	defer srv.Close()
	kb := newKube(t, kubeconfigSecret(testKubeconfig))
	e := newExternal(t, srv, kb)

	cr := newCR()
	if _, err := e.Create(context.Background(), cr); err != nil {
		t.Fatalf("Create: %v", err)
	}
	// rotate the token in the kubeconfig secret
	kb2 := newKube(t, kubeconfigSecret(rotatedKubeconfig))
	e = newExternal(t, srv, kb2)
	obs, err := e.Observe(context.Background(), cr)
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if obs.ResourceUpToDate {
		t.Fatal("expected drift after kubeconfig rotation")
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
	if tok != rotatedKubeconfig {
		t.Fatalf("expected PUT to carry the rotated kubeconfig, got %q", tok)
	}
}

func TestKubeconfigUnchangedSendsNoTokenOnUpdate(t *testing.T) {
	fs := newFakeLocalAI()
	srv := httptest.NewServer(fs.handler())
	defer srv.Close()
	kb := newKube(t, kubeconfigSecret(testKubeconfig))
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
	res, _ := fs.putBodys[0]["resources"].([]any)
	if len(res) != 1 || res[0] != testResourceKey {
		t.Errorf("PUT resources = %v, want [%s]", fs.putBodys[0]["resources"], testResourceKey)
	}
}

func TestDeleteIsIdempotent(t *testing.T) {
	fs := newFakeLocalAI()
	srv := httptest.NewServer(fs.handler())
	defer srv.Close()
	kb := newKube(t, kubeconfigSecret(testKubeconfig))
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
	// A binding made in the UI: right name and kind, old credential, no
	// resources recorded by this fake's seed.
	fs.bindings["existing-1"] = map[string]any{"id": "existing-1", "name": "egon-itx-master", "kind": "kubernetes", "enabled": false, "write_mode": "propose", "agent_id": "", "has_token": true, "resources": []any{}}
	srv := httptest.NewServer(fs.handler())
	defer srv.Close()
	kb := newKube(t, kubeconfigSecret(testKubeconfig))
	e := newExternal(t, srv, kb)

	cr := newCR()
	if _, err := e.Create(context.Background(), cr); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if id := meta.GetExternalName(cr); id != "existing-1" {
		t.Fatalf("external name = %q, want existing-1", id)
	}
	// Adoption must not record the spec hash: the adopted binding still
	// holds its old credential, so the next Observe must see drift and the
	// next Update must push the spec kubeconfig.
	if cr.Status.AtProvider.CredentialHash != "" {
		t.Fatalf("adopted binding recorded hash %q, want unset", cr.Status.AtProvider.CredentialHash)
	}
	obs, err := e.Observe(context.Background(), cr)
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if !obs.ResourceExists || obs.ResourceUpToDate {
		t.Fatalf("adopted binding must exist with drift, got %+v", obs)
	}
	if _, err := e.Update(context.Background(), cr); err != nil {
		t.Fatalf("Update: %v", err)
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if len(fs.putBodys) != 1 {
		t.Fatalf("expected 1 PUT, got %d", len(fs.putBodys))
	}
	if tok, _ := fs.putBodys[0]["token"].(string); tok != testKubeconfig {
		t.Errorf("PUT token = %q, want the spec kubeconfig", tok)
	}
}

func TestTestAnnotationTriggersConnectorTest(t *testing.T) {
	fs := newFakeLocalAI()
	srv := httptest.NewServer(fs.handler())
	defer srv.Close()
	kb := newKube(t, kubeconfigSecret(testKubeconfig))
	e := newExternal(t, srv, kb)

	cr := newCR()
	if _, err := e.Create(context.Background(), cr); err != nil {
		t.Fatalf("Create: %v", err)
	}
	ann := map[string]string{}
	for k, v := range cr.GetAnnotations() {
		ann[k] = v
	}
	ann[TestAnnotation] = "2026-12-09T00:00:00Z"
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
	if cr.Status.AtProvider.LastTestTriggeredAt != "2026-12-09T00:00:00Z" {
		t.Fatalf("LastTestTriggeredAt = %q", cr.Status.AtProvider.LastTestTriggeredAt)
	}
}

func TestOwnerImpersonationSentOnConnectorCalls(t *testing.T) {
	fs := newFakeLocalAI()
	srv := httptest.NewServer(fs.handler())
	defer srv.Close()
	kb := newKube(t, kubeconfigSecret(testKubeconfig))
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
	kb := newKube(t, kubeconfigSecret(testKubeconfig))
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

func TestResolveTargetRefusesInsecureSkipTLSVerify(t *testing.T) {
	kc := strings.Replace(testKubeconfig, "certificate-authority-data: Q0VEQQ==", "insecure-skip-tls-verify: true", 1)
	if _, _, err := resolveTarget(kc, ""); err == nil {
		t.Fatal("expected refusal of insecure-skip-tls-verify kubeconfig")
	} else if !strings.Contains(err.Error(), "insecure-skip-tls-verify") {
		t.Fatalf("error should name the field, got %v", err)
	}
}

func TestResolveTargetRefusesCredentialPlugin(t *testing.T) {
	kc := strings.Replace(testKubeconfig, "token: fake-sa-token", "exec:\n      command: /usr/bin/cloud-auth", 1)
	if _, _, err := resolveTarget(kc, ""); err == nil {
		t.Fatal("expected refusal of exec-plugin kubeconfig")
	} else if !strings.Contains(err.Error(), "exec") {
		t.Fatalf("error should name the field, got %v", err)
	}
}

func TestResolveTargetMultipleContextsNeedsPin(t *testing.T) {
	kc := `apiVersion: v1
kind: Config
clusters:
- cluster:
    certificate-authority-data: Q0VEQQ==
    server: https://192.0.2.10:6443
  name: a
- cluster:
    certificate-authority-data: Q0VEQQ==
    server: https://192.0.2.11:6443
  name: b
contexts:
- context: {cluster: a, user: u}
  name: ctx-a
- context: {cluster: b, user: u}
  name: ctx-b
users:
- name: u
  user:
    token: t
`
	if _, _, err := resolveTarget(kc, ""); err == nil {
		t.Fatal("expected error with several contexts and no pin and no current-context")
	}
	server, name, err := resolveTarget(kc, "ctx-b")
	if err != nil {
		t.Fatalf("pinned resolve: %v", err)
	}
	if server != "https://192.0.2.11:6443" || name != "ctx-b" {
		t.Errorf("pinned target = %q/%q", server, name)
	}
}

func TestResolveTargetNormalizesServer(t *testing.T) {
	kc := strings.Replace(testKubeconfig, "https://192.0.2.10:6443", "https://Master.Example.COM:443/", 1)
	server, _, err := resolveTarget(kc, "")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if server != "https://master.example.com" {
		t.Errorf("server = %q, want https://master.example.com", server)
	}
}

func TestResolveTargetRefusesLoopbackServer(t *testing.T) {
	kc := strings.Replace(testKubeconfig, "https://192.0.2.10:6443", "https://127.0.0.1:6443", 1)
	if _, _, err := resolveTarget(kc, ""); err == nil {
		t.Fatal("expected refusal of loopback server")
	}
}
