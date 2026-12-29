package settings

import (
	"context"
	"net/http"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestObserveDeletingSettingsIsGone(t *testing.T) {
	e := fakeLocalAI(t, http.StatusOK, nil)
	cr := settingsCR(`{"threads":8}`)
	if _, err := e.Create(context.Background(), cr); err != nil {
		t.Fatalf("Create: %v", err)
	}
	now := metav1.NewTime(time.Now())
	cr.DeletionTimestamp = &now
	obs, err := e.Observe(context.Background(), cr)
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if obs.ResourceExists {
		t.Error("deleting Settings still reports existing, so its finalizer is never removed")
	}
}
