package trigger

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	xpcontroller "github.com/crossplane/crossplane-runtime/v2/pkg/controller"
	"github.com/crossplane/crossplane-runtime/v2/pkg/event"
	"github.com/crossplane/crossplane-runtime/v2/pkg/meta"
	"github.com/crossplane/crossplane-runtime/v2/pkg/reconciler/managed"
	"github.com/crossplane/crossplane-runtime/v2/pkg/resource"
	"github.com/pkg/errors"
	corev1 "k8s.io/api/core/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	xpv1 "github.com/crossplane/crossplane/apis/v2/core/v2"
	laiclient "github.com/rossigee/localai-client/client"
	triggerv1beta1 "github.com/rossigee/provider-localai/apis/trigger/v1beta1"
	"github.com/rossigee/provider-localai/internal/clients"
	"github.com/rossigee/provider-localai/internal/controller/shared"
)

const (
	errNotTrigger    = "managed resource is not a Trigger"
	errGetTrigger    = "cannot get LocalAI trigger"
	errCreateTrigger = "cannot create LocalAI trigger"
	errUpdateTrigger = "cannot update LocalAI trigger"
	errDeleteTrigger = "cannot delete LocalAI trigger"

	controllerName = "triggers.trigger.localai.m.crossplane.io"
)

// Setup registers the Trigger controller.
func Setup(mgr ctrl.Manager, o xpcontroller.Options) error {
	opts := append(shared.ReconcilerOptions(o, "Trigger"),
		managed.WithExternalConnector(&connector{kube: mgr.GetClient()}),
		managed.WithRecorder(event.NewAPIRecorder(mgr.GetEventRecorder(controllerName))),
	)
	r := managed.NewReconciler(mgr,
		resource.ManagedKind(triggerv1beta1.SchemeGroupVersion.WithKind("Trigger")),
		opts...,
	)
	return ctrl.NewControllerManagedBy(mgr).
		Named(controllerName).
		WithOptions(o.ForControllerRuntime()).
		For(&triggerv1beta1.Trigger{}).
		Complete(r)
}

type connector struct{ kube client.Client }

func (c *connector) Connect(ctx context.Context, mg resource.Managed) (managed.ExternalClient, error) {
	cr, ok := mg.(*triggerv1beta1.Trigger)
	if !ok {
		return nil, errors.New(errNotTrigger)
	}
	pc, err := clients.GetProviderConfig(ctx, c.kube, cr.GetNamespace(), cr.GetProviderConfigReference())
	if err != nil {
		return nil, err
	}
	if pc.Status.GetCondition(xpv1.TypeReady).Status != corev1.ConditionTrue {
		return nil, errors.New("provider is not ready")
	}
	cfg, err := clients.GetLocalAIConfig(ctx, pc, c.kube)
	if err != nil {
		return nil, errors.Wrap(err, "cannot build LocalAI client config")
	}
	cs, err := clients.GetClientSet(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return &external{cfg: cfg, httpClient: cs.HTTP}, nil
}

type external struct {
	cfg        laiclient.Config
	httpClient *http.Client
}

func (e *external) Disconnect(_ context.Context) error { return nil }

// withOwner appends the owner impersonation, the same ?user_id= the Agent and
// MailConnection controllers send. An empty owner keeps the path as it is, so
// the ProviderConfig identity acts.
func withOwner(path, owner string) string {
	if owner == "" {
		return path
	}
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	return path + sep + "user_id=" + url.QueryEscape(owner)
}

// triggerBody is the body LocalAI expects for create and replace. It embeds
// the client library's type and adds acts and source_chat_id, which
// localai-client does not expose. Acts is a pointer so an explicit empty list
// is sent (clearing acts) while an unset field is omitted; SourceChatID is a
// pointer for the same reason: unset is omitted, so a full replace keeps the
// server's existing source chat instead of clearing it.
type triggerBody struct {
	laiclient.TriggerWrite
	Acts         *[]string `json:"acts,omitempty"`
	SourceChatID *string   `json:"source_chat_id,omitempty"`
}

// triggerState is the response LocalAI reports. It embeds the client library's
// type and adds acts and source_chat_id so Observe can detect drift on them.
type triggerState struct {
	laiclient.Trigger
	Acts         []string `json:"acts,omitempty"`
	SourceChatID string   `json:"source_chat_id,omitempty"`
}

// do makes an authenticated JSON request to the LocalAI API. It mirrors the
// unexported Client.do method on laiclient.Client, which cannot be reached
// from this package because localai-client has no trigger methods that carry
// acts or source_chat_id.
func (e *external) do(ctx context.Context, method, path string, body, out any) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return errors.Wrap(err, "cannot encode request body")
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(e.cfg.BaseURL, "/")+path, r)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if e.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+e.cfg.APIKey)
	}
	resp, err := e.httpClient.Do(req)
	if err != nil {
		return err
	}
	raw, err := io.ReadAll(resp.Body)
	closeErr := resp.Body.Close()
	if err != nil {
		return errors.Wrap(err, "cannot read response")
	}
	if closeErr != nil {
		return errors.Wrap(closeErr, "cannot close response body")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &laiclient.APIError{Method: method, Path: path, StatusCode: resp.StatusCode, Body: string(raw)}
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decode: %w: %s", err, string(raw))
		}
	}
	return nil
}

func (e *external) get(ctx context.Context, id, owner string) (*triggerState, error) {
	var t triggerState
	if err := e.do(ctx, http.MethodGet, withOwner("/api/chats/triggers/"+url.PathEscape(id), owner), nil, &t); err != nil {
		return nil, err
	}
	return &t, nil
}

// Observe looks the trigger up by its external name, the LocalAI ID recorded at
// creation. A trigger without an external name does not exist yet.
func (e *external) Observe(ctx context.Context, mg resource.Managed) (managed.ExternalObservation, error) {
	cr := mg.(*triggerv1beta1.Trigger)
	id := meta.GetExternalName(cr)
	if id == "" {
		return managed.ExternalObservation{ResourceExists: false}, nil
	}
	t, err := e.get(ctx, id, cr.Spec.ForProvider.Owner)
	if err != nil {
		if laiclient.IsNotFound(err) {
			return managed.ExternalObservation{ResourceExists: false}, nil
		}
		return managed.ExternalObservation{}, errors.Wrap(err, errGetTrigger)
	}
	cr.Status.AtProvider.ID = t.ID
	cr.Status.AtProvider.Owner = cr.Spec.ForProvider.Owner
	cr.Status.AtProvider.SourceChatID = t.SourceChatID
	cr.Status.SetConditions(xpv1.Available())
	upToDate := triggerUpToDate(cr, t)
	if upToDate && cr.Spec.ForProvider.ToolBudget != nil {
		inSync, err := e.budgetChatInSync(ctx, cr, t)
		if err != nil {
			return managed.ExternalObservation{}, err
		}
		upToDate = inSync
	}
	return managed.ExternalObservation{
		ResourceExists:   true,
		ResourceUpToDate: upToDate,
	}, nil
}

// triggerUpToDate compares the fields the spec manages with what LocalAI
// reports. An unset enabled flag is LocalAI's default, enabled, an unset daily
// cap is not compared, unset acts leave LocalAI's value alone, and an unset
// source chat is not compared. Acts are compared as a set: LocalAI does not
// promise to return them in spec order.
func triggerUpToDate(cr *triggerv1beta1.Trigger, t *triggerState) bool {
	p := cr.Spec.ForProvider
	if t.Name != p.Name || t.Prompt != p.Prompt || t.Kind != p.Kind ||
		t.Schedule != p.Schedule || t.TimeZone != p.TimeZone ||
		t.AgentID != p.AgentID || t.Model != p.Model {
		return false
	}
	if p.DailyCap != 0 && t.DailyCap != p.DailyCap {
		return false
	}
	// When ToolBudget is set the provider owns the source chat (it creates and
	// maintains it), so the spec's SourceChatID is not compared here; the
	// budget-chat check in Observe covers that source chat instead.
	if p.SourceChatID != "" && p.ToolBudget == nil && t.SourceChatID != p.SourceChatID {
		return false
	}
	if p.Acts != nil && !sameActs(p.Acts, t.Acts) {
		return false
	}
	want := true
	if p.Enabled != nil {
		want = *p.Enabled
	}
	return t.Enabled == want
}

// sameActs reports whether two act lists name the same acts, in any order.
func sameActs(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	counts := make(map[string]int, len(a))
	for _, v := range a {
		counts[v]++
	}
	for _, v := range b {
		counts[v]--
		if counts[v] < 0 {
			return false
		}
	}
	return true
}

// triggerWrite builds the body LocalAI expects from the spec.
func triggerWrite(cr *triggerv1beta1.Trigger) triggerBody {
	p := cr.Spec.ForProvider
	enabled := true
	if p.Enabled != nil {
		enabled = *p.Enabled
	}
	body := triggerBody{TriggerWrite: laiclient.TriggerWrite{
		Name:     p.Name,
		Prompt:   p.Prompt,
		Kind:     p.Kind,
		Schedule: p.Schedule,
		TimeZone: p.TimeZone,
		DailyCap: p.DailyCap,
		Enabled:  enabled,
		AgentID:  p.AgentID,
		Model:    p.Model,
	}}
	if p.Acts != nil {
		acts := make([]string, len(p.Acts))
		copy(acts, p.Acts)
		body.Acts = &acts
	}
	if p.SourceChatID != "" {
		sourceChatID := p.SourceChatID
		body.SourceChatID = &sourceChatID
	}
	return body
}

// Create saves the trigger and records its LocalAI ID as the external name.
func (e *external) Create(ctx context.Context, mg resource.Managed) (managed.ExternalCreation, error) {
	cr := mg.(*triggerv1beta1.Trigger)
	body := triggerWrite(cr)
	if cr.Spec.ForProvider.ToolBudget != nil {
		chatID, err := e.ensureBudgetChat(ctx, cr, "")
		if err != nil {
			return managed.ExternalCreation{}, err
		}
		body.SourceChatID = &chatID
	}
	var t triggerState
	if err := e.do(ctx, http.MethodPost, withOwner("/api/chats/triggers", cr.Spec.ForProvider.Owner), body, &t); err != nil {
		return managed.ExternalCreation{}, errors.Wrap(err, errCreateTrigger)
	}
	meta.SetExternalName(cr, t.ID)
	cr.Status.AtProvider.ID = t.ID
	cr.Status.AtProvider.SourceChatID = t.SourceChatID
	return managed.ExternalCreation{}, nil
}

// Update replaces the saved trigger. LocalAI's update replaces the whole
// trigger, so the full desired state is sent.
func (e *external) Update(ctx context.Context, mg resource.Managed) (managed.ExternalUpdate, error) {
	cr := mg.(*triggerv1beta1.Trigger)
	body := triggerWrite(cr)
	if cr.Spec.ForProvider.ToolBudget != nil {
		chatID, err := e.ensureBudgetChat(ctx, cr, cr.Status.AtProvider.SourceChatID)
		if err != nil {
			return managed.ExternalUpdate{}, err
		}
		body.SourceChatID = &chatID
	}
	path := withOwner("/api/chats/triggers/"+url.PathEscape(meta.GetExternalName(cr)), cr.Spec.ForProvider.Owner)
	if err := e.do(ctx, http.MethodPut, path, body, nil); err != nil {
		return managed.ExternalUpdate{}, errors.Wrap(err, errUpdateTrigger)
	}
	return managed.ExternalUpdate{}, nil
}

// Delete removes the trigger. A trigger that is already gone is not an error.
func (e *external) Delete(ctx context.Context, mg resource.Managed) (managed.ExternalDelete, error) {
	cr := mg.(*triggerv1beta1.Trigger)
	id := meta.GetExternalName(cr)
	if id == "" {
		return managed.ExternalDelete{}, nil
	}
	err := e.do(ctx, http.MethodDelete, withOwner("/api/chats/triggers/"+url.PathEscape(id), cr.Spec.ForProvider.Owner), nil, nil)
	if err != nil && !laiclient.IsNotFound(err) {
		return managed.ExternalDelete{}, errors.Wrap(err, errDeleteTrigger)
	}
	// Remove the managed budget chat too, so deleting the trigger does not
	// leak it. Best-effort ordering: the trigger is already gone, and a failed
	// chat delete is retried on the next Delete (the trigger DELETE is a 404
	// no-op by then).
	if cr.Spec.ForProvider.ToolBudget != nil {
		if err := e.deleteBudgetChat(ctx, cr.Spec.ForProvider.Owner, cr.Status.AtProvider.SourceChatID); err != nil {
			return managed.ExternalDelete{}, err
		}
	}
	return managed.ExternalDelete{}, nil
}
