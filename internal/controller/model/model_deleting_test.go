package model

import (
	"context"
	"io"
	"net/http"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/rossigee/provider-localai/internal/clients"
)

func TestObserveDeletingModel(t *testing.T) {
	for name, tc := range map[string]struct {
		ownership  string
		wantExists bool
	}{
		"adopted model is let go":              {clients.OwnershipAdopted, false},
		"created model is awaited until gone":  {clients.OwnershipCreated, true},
		"model from before ownership is owned": {"", true},
	} {
		t.Run(name, func(t *testing.T) {
			e, srv := testExternal(t, func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"m1","object":"model"}]}`)
			})
			defer srv.Close()
			cr := newModelCR("m1")
			cr.Status.AtProvider.Name = "m1"
			cr.Status.AtProvider.Ownership = tc.ownership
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
