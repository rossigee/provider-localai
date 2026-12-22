package collection

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	xpv1 "github.com/crossplane/crossplane/apis/v2/core/v2"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	laiclient "github.com/rossigee/localai-client/client"
	agentv1beta1 "github.com/rossigee/provider-localai/apis/agent/v1beta1"
	collectionv1beta1 "github.com/rossigee/provider-localai/apis/collection/v1beta1"
	v1beta1 "github.com/rossigee/provider-localai/apis/v1beta1"
)

func collectionCR(sources ...collectionv1beta1.CollectionSource) *collectionv1beta1.Collection {
	return &collectionv1beta1.Collection{
		ObjectMeta: metav1.ObjectMeta{Namespace: "tenant-a", Name: "docs"},
		Spec: collectionv1beta1.CollectionSpec{ForProvider: collectionv1beta1.CollectionParameters{
			Name:    "docs",
			Sources: sources,
		}},
	}
}

func collectionExternal(t *testing.T, h http.HandlerFunc) *external {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := laiclient.New(context.Background(), laiclient.Config{BaseURL: srv.URL, APIKey: "k"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return &external{client: c}
}

func TestObserveMissingCollectionDoesNotExist(t *testing.T) {
	e := collectionExternal(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"collections":["other"],"count":1}`)
	})
	obs, err := e.Observe(context.Background(), collectionCR())
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if obs.ResourceExists {
		t.Errorf("ResourceExists = true, want false when the name is not listed")
	}
}

func TestObserveMatchingSourcesIsUpToDate(t *testing.T) {
	e := collectionExternal(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/collections":
			_, _ = io.WriteString(w, `{"collections":["docs"],"count":1}`)
		case "/api/collections/docs/sources":
			_, _ = io.WriteString(w, `{"sources":[{"url":"https://example.com/a","update_interval":60,"last_update":""}],"count":1}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	})
	obs, err := e.Observe(context.Background(), collectionCR(collectionv1beta1.CollectionSource{URL: "https://example.com/a", UpdateIntervalMinutes: 60}))
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if !obs.ResourceExists || !obs.ResourceUpToDate {
		t.Errorf("observation = %+v, want existing and up to date", obs)
	}
}

func TestSourcesMatchDetectsExtraAndChangedURLs(t *testing.T) {
	have := []laiclient.CollectionSource{{URL: "https://example.com/a", UpdateInterval: 60}}
	if sourcesMatch([]collectionv1beta1.CollectionSource{{URL: "https://example.com/a"}, {URL: "https://example.com/b"}}, have) {
		t.Errorf("a missing URL matched, want drift")
	}
	if sourcesMatch([]collectionv1beta1.CollectionSource{{URL: "https://example.com/a", UpdateIntervalMinutes: 30}}, have) {
		t.Errorf("a changed interval matched, want drift")
	}
	if !sourcesMatch([]collectionv1beta1.CollectionSource{{URL: "https://example.com/a"}}, have) {
		t.Errorf("an unset interval should not be compared")
	}
}

func TestDeleteStopsSpecSourcesAndKeepsCollection(t *testing.T) {
	var removed []string
	e := collectionExternal(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == "/api/collections/docs/sources" {
			removed = append(removed, r.URL.Path)
			_, _ = io.WriteString(w, `{"status":"ok"}`)
			return
		}
		t.Errorf("unexpected request %s %s; Delete must not delete the collection", r.Method, r.URL.Path)
	})
	cr := collectionCR(collectionv1beta1.CollectionSource{URL: "https://example.com/a"})
	if _, err := e.Delete(context.Background(), cr); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if len(removed) != 1 {
		t.Errorf("removed %d source request(s), want 1", len(removed))
	}
}

// collectionRecorder captures the collection write requests a fake LocalAI
// receives: the collection create body and every source add or remove.
type collectionRecorder struct {
	created []string
	added   []map[string]any
	removed []string
}

func recordingCollectionHandler(t *testing.T, rec *collectionRecorder, have []string, failCreate bool) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/collections":
			if failCreate {
				http.Error(w, `{"error":"boom"}`, http.StatusInternalServerError)
				return
			}
			var b map[string]string
			if err := json.Unmarshal(body, &b); err != nil {
				t.Errorf("decode create body: %v", err)
			}
			rec.created = append(rec.created, b["name"])
			_, _ = io.WriteString(w, `{"status":"ok"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/collections/docs/sources":
			var b map[string]any
			if err := json.Unmarshal(body, &b); err != nil {
				t.Errorf("decode add body: %v", err)
			}
			rec.added = append(rec.added, b)
			_, _ = io.WriteString(w, `{"status":"ok"}`)
		case r.Method == http.MethodDelete && r.URL.Path == "/api/collections/docs/sources":
			var b map[string]string
			if err := json.Unmarshal(body, &b); err != nil {
				t.Errorf("decode remove body: %v", err)
			}
			rec.removed = append(rec.removed, b["url"])
			_, _ = io.WriteString(w, `{"status":"ok"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/collections/docs/sources":
			srcs := make([]map[string]any, 0, len(have))
			for _, u := range have {
				srcs = append(srcs, map[string]any{"url": u, "update_interval": 0})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"sources": srcs, "count": len(srcs)})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}
}

func TestCreateMakesCollectionAndAddsSources(t *testing.T) {
	rec := &collectionRecorder{}
	e := collectionExternal(t, recordingCollectionHandler(t, rec, nil, false))
	cr := collectionCR(
		collectionv1beta1.CollectionSource{URL: "https://example.com/a", UpdateIntervalMinutes: 30},
		collectionv1beta1.CollectionSource{URL: "https://example.com/b"},
	)
	if _, err := e.Create(context.Background(), cr); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if len(rec.created) != 1 || rec.created[0] != "docs" {
		t.Errorf("created = %v, want [docs]", rec.created)
	}
	if len(rec.added) != 2 {
		t.Fatalf("added %d source(s), want 2: %v", len(rec.added), rec.added)
	}
	if rec.added[0]["url"] != "https://example.com/a" || rec.added[0]["update_interval"] != float64(30) {
		t.Errorf("first source = %v", rec.added[0])
	}
	if _, ok := rec.added[1]["update_interval"]; ok {
		t.Errorf("unset interval must be omitted, got %v", rec.added[1])
	}
}

func TestCreateFailureIsReported(t *testing.T) {
	rec := &collectionRecorder{}
	e := collectionExternal(t, recordingCollectionHandler(t, rec, nil, true))
	if _, err := e.Create(context.Background(), collectionCR()); err == nil {
		t.Fatal("Create with a failing collection create: want error, got nil")
	}
	if len(rec.added) != 0 {
		t.Errorf("sources added after a failed create: %v", rec.added)
	}
}

func TestUpdateRemovesStaleAndAddsNewSources(t *testing.T) {
	rec := &collectionRecorder{}
	// LocalAI follows a and b; the spec wants a and c.
	e := collectionExternal(t, recordingCollectionHandler(t, rec, []string{"https://example.com/a", "https://example.com/b"}, false))
	cr := collectionCR(
		collectionv1beta1.CollectionSource{URL: "https://example.com/a"},
		collectionv1beta1.CollectionSource{URL: "https://example.com/c"},
	)
	if _, err := e.Update(context.Background(), cr); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if len(rec.removed) != 1 || rec.removed[0] != "https://example.com/b" {
		t.Errorf("removed = %v, want only the stale b", rec.removed)
	}
	if len(rec.added) != 1 || rec.added[0]["url"] != "https://example.com/c" {
		t.Errorf("added = %v, want only c", rec.added)
	}
}

func TestUpdateRestartsSourceWhoseIntervalChanged(t *testing.T) {
	rec := &collectionRecorder{}
	e := collectionExternal(t, recordingCollectionHandler(t, rec, []string{"https://example.com/a"}, false))
	cr := collectionCR(collectionv1beta1.CollectionSource{URL: "https://example.com/a", UpdateIntervalMinutes: 30})
	if _, err := e.Update(context.Background(), cr); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if len(rec.removed) != 1 || rec.removed[0] != "https://example.com/a" {
		t.Errorf("removed = %v, want a stopped to change its interval", rec.removed)
	}
	if len(rec.added) != 1 || rec.added[0]["update_interval"] != float64(30) {
		t.Errorf("added = %v, want a restarted with interval 30", rec.added)
	}
}

func connectKube(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	s := runtime.NewScheme()
	if err := corev1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	if err := v1beta1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	return fake.NewClientBuilder().WithScheme(s).WithObjects(objs...).Build()
}

func TestConnectRejectsOtherKind(t *testing.T) {
	c := &connector{kube: connectKube(t)}
	_, err := c.Connect(context.Background(), &agentv1beta1.Agent{})
	if err == nil || err.Error() != errNotCollection {
		t.Fatalf("Connect with an Agent: error = %v, want %q", err, errNotCollection)
	}
}

func TestConnectRequiresProviderConfigRef(t *testing.T) {
	c := &connector{kube: connectKube(t)}
	if _, err := c.Connect(context.Background(), collectionCR()); err == nil {
		t.Fatal("Connect without spec.providerConfigRef: want error, got nil")
	}
}

func TestConnectWaitsForReadyProvider(t *testing.T) {
	pc := &v1beta1.ProviderConfig{
		ObjectMeta: metav1.ObjectMeta{Namespace: "tenant-a", Name: "localai"},
		Spec:       v1beta1.ProviderConfigSpec{BaseURL: "http://localai.invalid"},
	}
	pc.Status.SetConditions(xpv1.Unavailable())
	c := &connector{kube: connectKube(t, pc)}
	cr := collectionCR()
	cr.Spec.ProviderConfigReference = &xpv1.ProviderConfigReference{Name: "localai"}
	_, err := c.Connect(context.Background(), cr)
	if err == nil || err.Error() != "provider is not ready" {
		t.Fatalf("Connect with an unready ProviderConfig: error = %v", err)
	}
}

func TestConnectBuildsClientForReadyProvider(t *testing.T) {
	pc := &v1beta1.ProviderConfig{
		ObjectMeta: metav1.ObjectMeta{Namespace: "tenant-a", Name: "localai"},
		Spec:       v1beta1.ProviderConfigSpec{BaseURL: "http://localai.invalid"},
	}
	pc.Spec.Credentials = &v1beta1.ProviderCredentials{
		Source: xpv1.CredentialsSourceSecret,
		CommonCredentialSelectors: xpv1.CommonCredentialSelectors{
			SecretRef: &xpv1.SecretKeySelector{
				SecretReference: xpv1.SecretReference{Namespace: "tenant-a", Name: "creds"},
				Key:             "token",
			},
		},
	}
	pc.Status.SetConditions(xpv1.Available())
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: "tenant-a", Name: "creds"},
		Data:       map[string][]byte{"token": []byte("k")},
	}
	c := &connector{kube: connectKube(t, pc, secret)}
	cr := collectionCR()
	cr.Spec.ProviderConfigReference = &xpv1.ProviderConfigReference{Name: "localai"}
	ext, err := c.Connect(context.Background(), cr)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if ext == nil {
		t.Fatal("Connect returned a nil external client")
	}
}
