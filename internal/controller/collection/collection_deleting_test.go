package collection

import (
	"context"
	"io"
	"net/http"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	collectionv1beta1 "github.com/rossigee/provider-localai/apis/collection/v1beta1"
)

func TestObserveDeletingCollection(t *testing.T) {
	for name, tc := range map[string]struct {
		sources    string
		wantExists bool
	}{
		"spec source still followed":   {`{"sources":[{"url":"https://example.com/a","update_interval":60,"last_update":""}],"count":1}`, true},
		"no sources left":              {`{"sources":[],"count":0}`, false},
		"only sources added by others": {`{"sources":[{"url":"https://example.com/z","update_interval":60,"last_update":""}],"count":1}`, false},
	} {
		t.Run(name, func(t *testing.T) {
			e := collectionExternal(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/collections" {
					_, _ = io.WriteString(w, `{"collections":["docs"],"count":1}`)
					return
				}
				_, _ = io.WriteString(w, tc.sources)
			})
			cr := collectionCR(collectionv1beta1.CollectionSource{URL: "https://example.com/a"})
			now := metav1.NewTime(time.Now())
			cr.DeletionTimestamp = &now
			obs, err := e.Observe(context.Background(), cr)
			if err != nil {
				t.Fatalf("Observe: %v", err)
			}
			if obs.ResourceExists != tc.wantExists {
				t.Errorf("ResourceExists = %v, want %v", obs.ResourceExists, tc.wantExists)
			}
		})
	}
}
