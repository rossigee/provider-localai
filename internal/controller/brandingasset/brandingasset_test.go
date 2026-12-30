package brandingasset

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	brandingassetv1beta1 "github.com/rossigee/provider-localai/apis/brandingasset/v1beta1"
	"github.com/rossigee/provider-localai/internal/clients"
)

const (
	testNamespace = "crossplane-system"
	testSVG       = `<svg xmlns="http://www.w3.org/2000/svg"/>`
)

// fakeLocalAI behaves like LocalAI's branding endpoints: an upload stores the
// image and sets the file name, a delete clears both.
type fakeLocalAI struct {
	files   map[string]string // kind -> name in the settings
	images  map[string][]byte // kind -> bytes served
	uploads int
	deletes int
	status  int // when set, uploads and deletes fail with it
}

func (f *fakeLocalAI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer test-key" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	kind := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/api/settings":
		out := map[string]any{"api_keys": []string{"not-for-us"}}
		for k, v := range f.files {
			out[k+"_file"] = v
		}
		_ = json.NewEncoder(w).Encode(out)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/branding/asset/"):
		img, ok := f.images[kind]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(img)
	case f.status != 0:
		w.WriteHeader(f.status)
	case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/branding/asset/"):
		file, header, err := r.FormFile("file")
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		data, _ := io.ReadAll(file)
		ext := map[string]string{"image/svg+xml": ".svg", "image/png": ".png", "image/jpeg": ".jpg", "image/webp": ".webp", "image/x-icon": ".ico"}[header.Header.Get("Content-Type")]
		if ext == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.uploads++
		f.files[kind], f.images[kind] = kind+ext, data
		_, _ = io.WriteString(w, `{"instance_name":"Example"}`)
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/branding/asset/"):
		f.deletes++
		delete(f.files, kind)
		delete(f.images, kind)
		_, _ = io.WriteString(w, `{"instance_name":"Example"}`)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func setup(t *testing.T, cms ...*corev1.ConfigMap) (*external, *fakeLocalAI) {
	t.Helper()
	f := &fakeLocalAI{files: map[string]string{}, images: map[string][]byte{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	s := runtime.NewScheme()
	if err := corev1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	b := fake.NewClientBuilder().WithScheme(s)
	for _, cm := range cms {
		b = b.WithObjects(cm)
	}
	return &external{
		raw:        &clients.RawClient{BaseURL: srv.URL, APIKey: "test-key", HTTP: srv.Client()},
		configMaps: b.Build(),
	}, f
}

func configMap(namespace string) *corev1.ConfigMap {
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: "branding"},
		Data:       map[string]string{"logo.svg": testSVG, "empty.svg": "", "logo.html": "<html>"},
		BinaryData: map[string][]byte{"favicon.ico": {0, 0, 1, 0, 0xff}, "logo.jpeg": {0xff, 0xd8, 0xff}},
	}
}

func asset(kind, key string) *brandingassetv1beta1.BrandingAsset {
	return &brandingassetv1beta1.BrandingAsset{
		ObjectMeta: metav1.ObjectMeta{Namespace: testNamespace, Name: "example"},
		Spec: brandingassetv1beta1.BrandingAssetSpec{ForProvider: brandingassetv1beta1.BrandingAssetParameters{
			Kind:         kind,
			ConfigMapRef: brandingassetv1beta1.ConfigMapKeyReference{Name: "branding", Key: key},
		}},
	}
}

func observe(t *testing.T, e *external, cr *brandingassetv1beta1.BrandingAsset, exists, upToDate bool) {
	t.Helper()
	obs, err := e.Observe(context.Background(), cr)
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if obs.ResourceExists != exists || obs.ResourceUpToDate != upToDate {
		t.Fatalf("Observe = exists %v upToDate %v, want %v %v", obs.ResourceExists, obs.ResourceUpToDate, exists, upToDate)
	}
}

func TestLifecycle(t *testing.T) {
	for _, tc := range []struct{ kind, key, file string }{
		{"logo", "logo.svg", "logo.svg"},
		{"logo_horizontal", "logo.jpeg", "logo_horizontal.jpg"},
		{"favicon", "favicon.ico", "favicon.ico"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			e, f := setup(t, configMap(testNamespace))
			cr := asset(tc.kind, tc.key)
			observe(t, e, cr, false, false)
			if _, err := e.Create(context.Background(), cr); err != nil {
				t.Fatalf("Create: %v", err)
			}
			// Repeated observes must stay up to date, or the image would be
			// uploaded again on every poll.
			observe(t, e, cr, true, true)
			observe(t, e, cr, true, true)
			if cr.Status.AtProvider.File != tc.file || len(cr.Status.AtProvider.SHA256) != 64 {
				t.Errorf("status = %+v, want file %q and a digest", cr.Status.AtProvider, tc.file)
			}
			if _, err := e.Delete(context.Background(), cr); err != nil {
				t.Fatalf("Delete: %v", err)
			}
			observe(t, e, cr, false, false)
			if f.uploads != 1 || f.deletes != 1 {
				t.Errorf("uploads = %d, deletes = %d, want 1 and 1", f.uploads, f.deletes)
			}
		})
	}
}

func TestUpdateRepairsDrift(t *testing.T) {
	for name, drift := range map[string]func(f *fakeLocalAI){
		"different image":  func(f *fakeLocalAI) { f.images["logo"] = []byte("other") },
		"file lost":        func(f *fakeLocalAI) { delete(f.images, "logo") },
		"other image type": func(f *fakeLocalAI) { f.files["logo"] = "logo.png" },
	} {
		t.Run(name, func(t *testing.T) {
			e, f := setup(t, configMap(testNamespace))
			cr := asset("logo", "logo.svg")
			if _, err := e.Create(context.Background(), cr); err != nil {
				t.Fatalf("Create: %v", err)
			}
			drift(f)
			observe(t, e, cr, true, false)
			if _, err := e.Update(context.Background(), cr); err != nil {
				t.Fatalf("Update: %v", err)
			}
			observe(t, e, cr, true, true)
		})
	}
}

// LocalAI serves an add-on's image at the same address. That is not an upload,
// even when the bytes match.
func TestObserveIgnoresAddonImage(t *testing.T) {
	e, f := setup(t, configMap(testNamespace))
	f.images["logo"] = []byte(testSVG)
	observe(t, e, asset("logo", "logo.svg"), false, false)
}

// A resource must stay deletable after its ConfigMap is gone.
func TestDeleteWithoutConfigMap(t *testing.T) {
	e, f := setup(t)
	f.files["logo"], f.images["logo"] = "logo.svg", []byte(testSVG)
	cr := asset("logo", "logo.svg")
	now := metav1.NewTime(time.Now())
	cr.DeletionTimestamp = &now
	observe(t, e, cr, true, true)
	if _, err := e.Delete(context.Background(), cr); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	observe(t, e, cr, false, false)
}

func TestImageErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		cm   *corev1.ConfigMap
		key  string
		want string
	}{
		"no ConfigMap":             {nil, "logo.svg", "not found"},
		"ConfigMap in other place": {configMap("other"), "logo.svg", "not found"},
		"missing key":              {configMap(testNamespace), "absent.svg", "missing or empty"},
		"empty image":              {configMap(testNamespace), "empty.svg", "missing or empty"},
		"not an image":             {configMap(testNamespace), "logo.html", "must end in"},
	} {
		t.Run(name, func(t *testing.T) {
			var cms []*corev1.ConfigMap
			if tc.cm != nil {
				cms = append(cms, tc.cm)
			}
			e, f := setup(t, cms...)
			if _, err := e.Create(context.Background(), asset("logo", tc.key)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Create error = %v, want one containing %q", err, tc.want)
			}
			if f.uploads != 0 {
				t.Error("an upload was made without a valid image")
			}
		})
	}
}

func TestLocalAIErrorsAreReported(t *testing.T) {
	e, f := setup(t, configMap(testNamespace))
	f.status = http.StatusForbidden
	cr := asset("logo", "logo.svg")
	if _, err := e.Create(context.Background(), cr); err == nil || !strings.Contains(err.Error(), errUploadAsset) {
		t.Errorf("Create error = %v, want %q", err, errUploadAsset)
	}
	if _, err := e.Delete(context.Background(), cr); err == nil || !strings.Contains(err.Error(), errDeleteAsset) {
		t.Errorf("Delete error = %v, want %q", err, errDeleteAsset)
	}
	e.raw.APIKey = "wrong"
	if _, err := e.Observe(context.Background(), cr); err == nil || !strings.Contains(err.Error(), errGetAsset) {
		t.Errorf("Observe error = %v, want %q", err, errGetAsset)
	}
}
