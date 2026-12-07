// Package mailconnection implements the MailConnection managed resource: a
// LocalAI Mail add-on connector binding managed with GitOps semantics.
//
// The binding belongs to the identity behind the ProviderConfig's API key.
// Saved agents owned by that identity reference it by name in their
// connections; other users cannot see or use it (granting them use is a
// deliberate act in the UI and is out of scope for this controller).
package mailconnection

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	xpcontroller "github.com/crossplane/crossplane-runtime/v2/pkg/controller"
	"github.com/crossplane/crossplane-runtime/v2/pkg/event"
	"github.com/crossplane/crossplane-runtime/v2/pkg/meta"
	"github.com/crossplane/crossplane-runtime/v2/pkg/reconciler/managed"
	"github.com/crossplane/crossplane-runtime/v2/pkg/resource"
	xpv1 "github.com/crossplane/crossplane/apis/v2/core/v2"

	"github.com/pkg/errors"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	laiclient "github.com/rossigee/localai-client/client"
	mailconnectionv1beta1 "github.com/rossigee/provider-localai/apis/mailconnection/v1beta1"
	"github.com/rossigee/provider-localai/internal/clients"
	"github.com/rossigee/provider-localai/internal/controller/shared"
)

const (
	errNotMailConnection = "managed resource is not a MailConnection"
	errProviderNotReady  = "provider is not ready"
	errGetSecret         = "cannot read the mailbox password secret"
	errBuildCredential   = "cannot build the mail credential"
	errGetConnection     = "cannot get LocalAI mail connection"
	errCreateConnection  = "cannot create LocalAI mail connection"
	errUpdateConnection  = "cannot update LocalAI mail connection"
	errDeleteConnection  = "cannot delete LocalAI mail connection"

	controllerName = "mailconnections.mailconnection.localai.m.crossplane.io"

	// TestAnnotation, when set on the resource and changed, asks the
	// controller to run the connector's authentication test (IMAP+SMTP login)
	// and record the outcome in status.lastTestResult.
	TestAnnotation = "localai.crossplane.io/test"

	mailKind       = "mail"
	defaultEnabled = true
)

// Setup registers the MailConnection controller.
func Setup(mgr ctrl.Manager, o xpcontroller.Options) error {
	opts := append(shared.ReconcilerOptions(o, "MailConnection"),
		managed.WithExternalConnector(&connector{kube: mgr.GetClient()}),
		managed.WithRecorder(event.NewAPIRecorder(mgr.GetEventRecorder(controllerName))),
	)
	r := managed.NewReconciler(mgr,
		resource.ManagedKind(mailconnectionv1beta1.SchemeGroupVersion.WithKind("MailConnection")),
		opts...,
	)
	return ctrl.NewControllerManagedBy(mgr).
		Named(controllerName).
		WithOptions(o.ForControllerRuntime()).
		For(&mailconnectionv1beta1.MailConnection{}).
		Complete(r)
}

type connector struct{ kube client.Client }

func (c *connector) Connect(ctx context.Context, mg resource.Managed) (managed.ExternalClient, error) {
	cr, ok := mg.(*mailconnectionv1beta1.MailConnection)
	if !ok {
		return nil, errors.New(errNotMailConnection)
	}
	pc, err := clients.GetProviderConfig(ctx, c.kube, cr.GetNamespace(), cr.GetProviderConfigReference())
	if err != nil {
		return nil, err
	}
	if pc.Status.GetCondition(xpv1.TypeReady).Status != corev1.ConditionTrue {
		return nil, errors.New(errProviderNotReady)
	}
	cfg, err := clients.GetLocalAIConfig(ctx, pc, c.kube)
	if err != nil {
		return nil, err
	}
	raw, err := clients.NewRawClient(cfg)
	if err != nil {
		return nil, err
	}
	return &external{cfg: cfg, raw: raw, kube: c.kube}, nil
}

type external struct {
	cfg  laiclient.Config
	raw  *clients.RawClient
	kube client.Client
}

func (e *external) Disconnect(_ context.Context) error { return nil }

// mailEndpointJSON is the wire format of one endpoint in the add-on's account
// record.
type mailEndpointJSON struct {
	Host     string `json:"host"`
	Port     int32  `json:"port"`
	Security string `json:"security"`
}

// mailAccountJSON is the credential record the add-on stores sealed. Field
// order is fixed so the credential hash is stable across reconciles.
type mailAccountJSON struct {
	V            int              `json:"v"`
	Address      string           `json:"address"`
	Name         string           `json:"name,omitempty"`
	Username     string           `json:"username"`
	Password     string           `json:"password"`
	IMAP         mailEndpointJSON `json:"imap"`
	SMTP         mailEndpointJSON `json:"smtp"`
	Folders      []string         `json:"folders,omitempty"`
	DraftsFolder string           `json:"draftsFolder,omitempty"`
}

func endpointOf(e mailconnectionv1beta1.MailEndpoint) mailEndpointJSON {
	return mailEndpointJSON{Host: e.Host, Port: e.Port, Security: e.Security}
}

func (e *external) password(ctx context.Context, cr *mailconnectionv1beta1.MailConnection) (string, error) {
	ref := cr.Spec.ForProvider.PasswordSecretRef
	ns := ref.Namespace
	if ns == "" {
		ns = cr.GetNamespace()
	}
	var s corev1.Secret
	if err := e.kube.Get(ctx, types.NamespacedName{Namespace: ns, Name: ref.Name}, &s); err != nil {
		return "", errors.Wrap(err, errGetSecret)
	}
	v, ok := s.Data[ref.Key]
	if !ok {
		return "", errors.Errorf("%s: key %q not present in secret %s/%s", errGetSecret, ref.Key, ns, ref.Name)
	}
	return string(v), nil
}

// credential renders the mail account record and returns it along with its
// SHA-256, which the controller stores in status to detect rotation.
func credential(cr *mailconnectionv1beta1.MailConnection, password string) (string, string, error) {
	p := cr.Spec.ForProvider
	username := p.Username
	if username == "" {
		username = p.Address
	}
	acct := mailAccountJSON{
		V:            1,
		Address:      p.Address,
		Name:         p.DisplayName,
		Username:     username,
		Password:     password,
		IMAP:         endpointOf(p.IMAP),
		SMTP:         endpointOf(p.SMTP),
		Folders:      p.Folders,
		DraftsFolder: p.DraftsFolder,
	}
	raw, err := json.Marshal(acct)
	if err != nil {
		return "", "", errors.Wrap(err, errBuildCredential)
	}
	sum := sha256.Sum256(raw)
	return string(raw), hex.EncodeToString(sum[:]), nil
}

func desiredEnabled(p *mailconnectionv1beta1.MailConnectionParameters) bool {
	if p.Enabled == nil {
		return defaultEnabled
	}
	return *p.Enabled
}

func desiredWriteMode(p *mailconnectionv1beta1.MailConnectionParameters) string {
	if p.WriteMode == "" {
		return "off"
	}
	return p.WriteMode
}

func (e *external) Observe(ctx context.Context, mg resource.Managed) (managed.ExternalObservation, error) {
	cr := mg.(*mailconnectionv1beta1.MailConnection)
	id := meta.GetExternalName(cr)
	if id == "" {
		return managed.ExternalObservation{ResourceExists: false}, nil
	}

	password, pwErr := e.password(ctx, cr)
	var credHash string
	if pwErr == nil {
		_, credHash, pwErr = credential(cr, password)
	}

	b, err := clients.GetConnector(ctx, e.raw, id)
	if err != nil {
		if isNotFound(err) {
			return managed.ExternalObservation{ResourceExists: false}, nil
		}
		return managed.ExternalObservation{}, errors.Wrap(err, errGetConnection)
	}
	if b.Kind != mailKind {
		return managed.ExternalObservation{}, errors.Errorf("connector %q is kind %q, not %q; not touching it", id, b.Kind, mailKind)
	}

	p := &cr.Spec.ForProvider
	upToDate := b.Name == p.Name &&
		b.Enabled == desiredEnabled(p) &&
		b.WriteMode == desiredWriteMode(p) &&
		(pwErr != nil || cr.Status.AtProvider.CredentialHash == credHash)

	cr.Status.AtProvider.BindingID = b.ID
	cr.Status.AtProvider.Enabled = b.Enabled
	cr.Status.AtProvider.WriteMode = b.WriteMode
	// CredentialHash is only written by Create/Update (it records what was
	// last applied). Observe only compares, so a password rotation shows up
	// as drift instead of being silently adopted.

	e.maybeTest(ctx, cr, id)

	cr.Status.SetConditions(xpv1.Available())
	return managed.ExternalObservation{ResourceExists: true, ResourceUpToDate: upToDate}, nil
}

// maybeTest runs the binding's authentication test when the test annotation
// has changed since last run and records the outcome in status. A failed test
// is reported in status, not as an error: the binding may be fine and the
// mail server only temporarily unreachable.
func (e *external) maybeTest(ctx context.Context, cr *mailconnectionv1beta1.MailConnection, id string) {
	want := cr.GetAnnotations()[TestAnnotation]
	if want == "" || want == cr.Status.AtProvider.LastTestTriggeredAt {
		return
	}
	cr.Status.AtProvider.LastTestTriggeredAt = want
	if _, err := clients.TestConnector(ctx, e.raw, id); err != nil {
		cr.Status.AtProvider.LastTestResult = "error: " + truncate(err.Error(), 200)
		return
	}
	cr.Status.AtProvider.LastTestResult = "ok"
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func (e *external) Create(ctx context.Context, mg resource.Managed) (managed.ExternalCreation, error) {
	cr := mg.(*mailconnectionv1beta1.MailConnection)
	password, err := e.password(ctx, cr)
	if err != nil {
		return managed.ExternalCreation{}, err
	}
	token, hash, err := credential(cr, password)
	if err != nil {
		return managed.ExternalCreation{}, err
	}
	p := &cr.Spec.ForProvider
	created, err := clients.CreateConnector(ctx, e.raw, clients.ConnectorWrite{
		Name:      p.Name,
		Kind:      mailKind,
		Token:     token,
		Enabled:   desiredEnabled(p),
		WriteMode: desiredWriteMode(p),
	})
	if err != nil {
		if !clients.IsConflict(err) {
			return managed.ExternalCreation{}, errors.Wrap(err, errCreateConnection)
		}
		// A binding with the same name exists. Adopt it when it is a mail
		// binding, then let the next reconcile push any spec drift.
		existing, lerr := clients.LookupConnectorByName(ctx, e.raw, mailKind, p.Name)
		if lerr != nil {
			return managed.ExternalCreation{}, errors.Wrap(lerr, errCreateConnection)
		}
		if existing == nil {
			return managed.ExternalCreation{}, errors.Wrap(err, errCreateConnection)
		}
		created = existing
	}
	meta.SetExternalName(cr, created.ID)
	cr.Status.AtProvider.BindingID = created.ID
	cr.Status.AtProvider.Enabled = created.Enabled
	cr.Status.AtProvider.WriteMode = created.WriteMode
	cr.Status.AtProvider.CredentialHash = hash
	return managed.ExternalCreation{}, nil
}

func (e *external) Update(ctx context.Context, mg resource.Managed) (managed.ExternalUpdate, error) {
	cr := mg.(*mailconnectionv1beta1.MailConnection)
	id := meta.GetExternalName(cr)
	p := &cr.Spec.ForProvider

	password, err := e.password(ctx, cr)
	if err != nil {
		return managed.ExternalUpdate{}, err
	}
	token, hash, err := credential(cr, password)
	if err != nil {
		return managed.ExternalUpdate{}, err
	}
	// Only resend the secret when it changed (or was never recorded).
	if cr.Status.AtProvider.CredentialHash == hash {
		token = ""
	}
	if err := clients.UpdateConnector(ctx, e.raw, id, clients.ConnectorWrite{
		Name:      p.Name,
		Enabled:   desiredEnabled(p),
		WriteMode: desiredWriteMode(p),
		Token:     token,
	}); err != nil {
		return managed.ExternalUpdate{}, errors.Wrap(err, errUpdateConnection)
	}
	cr.Status.AtProvider.CredentialHash = hash
	return managed.ExternalUpdate{}, nil
}

func (e *external) Delete(ctx context.Context, mg resource.Managed) (managed.ExternalDelete, error) {
	cr := mg.(*mailconnectionv1beta1.MailConnection)
	id := meta.GetExternalName(cr)
	if id == "" {
		return managed.ExternalDelete{}, nil
	}
	if err := clients.DeleteConnector(ctx, e.raw, id); err != nil {
		return managed.ExternalDelete{}, errors.Wrap(err, errDeleteConnection)
	}
	return managed.ExternalDelete{}, nil
}

func isNotFound(err error) bool {
	return laiclient.IsNotFound(err)
}
