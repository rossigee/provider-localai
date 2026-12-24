package providerconfig

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	xpv1 "github.com/crossplane/crossplane/apis/v2/core/v2"
	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	v1beta1 "github.com/rossigee/provider-localai/apis/v1beta1"
)

// checkAgainst builds a ProviderConfig whose API key is "good-key" and a
// fake LocalAI that accepts only that key.
func checkAgainst(t *testing.T, presentedKey string) error {
	t.Helper()
	kube, pc := newFixture(t, presentedKey)
	r := &reconciler{kube: kube}
	return r.check(context.Background(), pc)
}

// newFixture returns a fake cluster holding the ProviderConfig (with the
// status subresource enabled) and the credentials Secret, plus the stored
// ProviderConfig. The fake LocalAI behind it accepts only "good-key".
func newFixture(t *testing.T, presentedKey string) (client.Client, *v1beta1.ProviderConfig) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer good-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	t.Cleanup(srv.Close)

	s := runtime.NewScheme()
	if err := corev1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	if err := v1beta1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	kube := fake.NewClientBuilder().WithScheme(s).WithStatusSubresource(&v1beta1.ProviderConfig{}).WithObjects(
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Namespace: "crossplane-system", Name: "creds"},
			Data:       map[string][]byte{"token": []byte(presentedKey)},
		},
	).Build()

	pc := &v1beta1.ProviderConfig{
		ObjectMeta: metav1.ObjectMeta{Namespace: "crossplane-system", Name: "localai"},
		Spec: v1beta1.ProviderConfigSpec{
			BaseURL: srv.URL,
			Credentials: &v1beta1.ProviderCredentials{
				Source: xpv1.CredentialsSourceSecret,
				CommonCredentialSelectors: xpv1.CommonCredentialSelectors{
					SecretRef: &xpv1.SecretKeySelector{
						SecretReference: xpv1.SecretReference{Namespace: "crossplane-system", Name: "creds"},
						Key:             "token",
					},
				},
			},
		},
	}
	if err := kube.Create(context.Background(), pc); err != nil {
		t.Fatalf("create ProviderConfig: %v", err)
	}
	return kube, pc
}

func reconcileAgainst(t *testing.T, presentedKey string) (*v1beta1.ProviderConfig, reconcile.Result, error) {
	t.Helper()
	kube, pc := newFixture(t, presentedKey)
	r := &reconciler{kube: kube, logger: logr.Discard()}
	res, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: client.ObjectKeyFromObject(pc)})
	if err != nil {
		return nil, res, err
	}
	stored := &v1beta1.ProviderConfig{}
	if err := kube.Get(context.Background(), client.ObjectKeyFromObject(pc), stored); err != nil {
		t.Fatalf("get ProviderConfig: %v", err)
	}
	return stored, res, nil
}

func TestReconcileMarksReadyWhenKeyAccepted(t *testing.T) {
	pc, res, err := reconcileAgainst(t, "good-key")
	if err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if got := pc.Status.GetCondition(xpv1.TypeReady).Status; got != corev1.ConditionTrue {
		t.Errorf("Ready = %v, want True", got)
	}
	if res.RequeueAfter != healthyRequeue {
		t.Errorf("RequeueAfter = %v, want %v", res.RequeueAfter, healthyRequeue)
	}
}

func TestReconcileMarksUnavailableWhenKeyRejected(t *testing.T) {
	pc, res, err := reconcileAgainst(t, "stale-key")
	if err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	cond := pc.Status.GetCondition(xpv1.TypeReady)
	if cond.Status != corev1.ConditionFalse {
		t.Errorf("Ready = %v, want False", cond.Status)
	}
	if cond.Message == "" {
		t.Error("Ready condition carries no failure message")
	}
	if res.RequeueAfter != unhealthyRequeue {
		t.Errorf("RequeueAfter = %v, want %v", res.RequeueAfter, unhealthyRequeue)
	}
}

func TestReconcileMissingObjectIsNoop(t *testing.T) {
	kube, _ := newFixture(t, "good-key")
	r := &reconciler{kube: kube, logger: logr.Discard()}
	res, err := r.Reconcile(context.Background(), reconcile.Request{
		NamespacedName: client.ObjectKey{Namespace: "crossplane-system", Name: "absent"},
	})
	if err != nil {
		t.Fatalf("Reconcile of a deleted ProviderConfig: %v", err)
	}
	if res.RequeueAfter != 0 {
		t.Errorf("RequeueAfter = %v, want none", res.RequeueAfter)
	}
}

func TestCheckSucceedsWithAcceptedKey(t *testing.T) {
	if err := checkAgainst(t, "good-key"); err != nil {
		t.Fatalf("check: %v", err)
	}
}

func TestCheckFailsWithRejectedKey(t *testing.T) {
	if err := checkAgainst(t, "stale-key"); err == nil {
		t.Fatal("check passed although LocalAI rejected the key")
	}
}
