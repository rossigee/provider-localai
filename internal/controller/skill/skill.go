package skill

import (
	"context"
	"net/url"
	"strings"

	xpcontroller "github.com/crossplane/crossplane-runtime/v2/pkg/controller"
	"github.com/crossplane/crossplane-runtime/v2/pkg/event"
	"github.com/crossplane/crossplane-runtime/v2/pkg/reconciler/managed"
	"github.com/crossplane/crossplane-runtime/v2/pkg/resource"
	"github.com/pkg/errors"
	corev1 "k8s.io/api/core/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	xpv1 "github.com/crossplane/crossplane/apis/v2/core/v2"
	laiclient "github.com/rossigee/localai-client/client"
	skillv1beta1 "github.com/rossigee/provider-localai/apis/skill/v1beta1"
	"github.com/rossigee/provider-localai/internal/clients"
	"github.com/rossigee/provider-localai/internal/controller/shared"
)

const (
	errNotSkill    = "managed resource is not a Skill"
	errGetSkill    = "cannot get LocalAI skill"
	errCreateSkill = "cannot create LocalAI skill"
	errUpdateSkill = "cannot update LocalAI skill"
	errDeleteSkill = "cannot delete LocalAI skill"
	errProjectID   = "spec.forProvider.projectId is required for a project-layer skill"

	controllerName = "skills.skill.localai.m.crossplane.io"
)

// Setup registers the Skill controller.
func Setup(mgr ctrl.Manager, o xpcontroller.Options) error {
	opts := append(shared.ReconcilerOptions(o, "Skill"),
		managed.WithExternalConnector(&connector{kube: mgr.GetClient()}),
		managed.WithRecorder(event.NewAPIRecorder(mgr.GetEventRecorder(controllerName))),
	)
	r := managed.NewReconciler(mgr,
		resource.ManagedKind(skillv1beta1.SchemeGroupVersion.WithKind("Skill")),
		opts...,
	)
	return ctrl.NewControllerManagedBy(mgr).
		Named(controllerName).
		WithOptions(o.ForControllerRuntime()).
		For(&skillv1beta1.Skill{}).
		Complete(r)
}

type connector struct{ kube client.Client }

func (c *connector) Connect(ctx context.Context, mg resource.Managed) (managed.ExternalClient, error) {
	cr, ok := mg.(*skillv1beta1.Skill)
	if !ok {
		return nil, errors.New(errNotSkill)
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
	return &external{client: cs.LocalAI, raw: cs.Raw}, nil
}

type external struct {
	client *laiclient.Client
	raw    *clients.RawClient
}

func (e *external) Disconnect(_ context.Context) error { return nil }

// skillPath builds the skill URL. A project-layer skill carries its project
// as a query parameter; localai-client has no project support, so those calls
// go through the raw client. When Owner is set, user_id impersonates that
// user (same mechanism as the connector bindings), which project-layer
// skills require under a service-account key: the project belongs to its
// owner, so without impersonation it is invisible ("project not found").
func skillPath(p skillv1beta1.SkillParameters) string {
	path := "/api/chats/skills/" + url.PathEscape(p.Layer) + "/" + url.PathEscape(p.Name)
	q := url.Values{}
	if p.Layer == "project" && p.ProjectID != "" {
		q.Set("project", p.ProjectID)
	}
	if p.Owner != "" {
		q.Set("user_id", p.Owner)
	}
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	return path
}

// skillsCollectionPath is the create endpoint, with owner impersonation.
func skillsCollectionPath(p skillv1beta1.SkillParameters) string {
	path := "/api/chats/skills"
	if p.Owner != "" {
		path += "?user_id=" + url.QueryEscape(p.Owner)
	}
	return path
}

// useRaw is true when localai-client cannot carry the request: project-layer
// needs ?project=, and any Owner needs ?user_id= (the typed client has neither).
func useRaw(p skillv1beta1.SkillParameters) bool {
	return p.Layer == "project" || p.Owner != ""
}

func requireProjectID(p skillv1beta1.SkillParameters) error {
	if p.Layer == "project" && p.ProjectID == "" {
		return errors.New(errProjectID)
	}
	return nil
}

// Observe looks the skill up by its layer and name.
func (e *external) Observe(ctx context.Context, mg resource.Managed) (managed.ExternalObservation, error) {
	cr := mg.(*skillv1beta1.Skill)
	p := cr.Spec.ForProvider
	var s laiclient.SkillDetail
	if useRaw(p) {
		if err := requireProjectID(p); err != nil {
			return managed.ExternalObservation{}, err
		}
		if err := e.raw.Do(ctx, "GET", skillPath(p), nil, &s); err != nil {
			if laiclient.IsNotFound(err) {
				return managed.ExternalObservation{ResourceExists: false}, nil
			}
			return managed.ExternalObservation{}, errors.Wrap(err, errGetSkill)
		}
	} else {
		got, err := e.client.GetSkill(ctx, p.Layer, p.Name)
		if err != nil {
			if laiclient.IsNotFound(err) {
				return managed.ExternalObservation{ResourceExists: false}, nil
			}
			return managed.ExternalObservation{}, errors.Wrap(err, errGetSkill)
		}
		s = *got
	}
	cr.Status.AtProvider.Layer = s.Layer
	cr.Status.AtProvider.Name = s.Name
	cr.Status.AtProvider.ProjectID = p.ProjectID
	cr.Status.SetConditions(xpv1.Available())
	upToDate := bodyOf(s.Body) == bodyOf(p.Content) && s.Description == p.Description
	return managed.ExternalObservation{ResourceExists: true, ResourceUpToDate: upToDate}, nil
}

// bodyOf is a skill body as LocalAI reports it: with LF line ends and without
// the whitespace around it. A YAML block scalar ends in a newline, so an exact
// comparison would never match and every poll would write the skill again.
func bodyOf(s string) string {
	return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
}

// Create saves the skill in its layer.
func (e *external) Create(ctx context.Context, mg resource.Managed) (managed.ExternalCreation, error) {
	cr := mg.(*skillv1beta1.Skill)
	p := cr.Spec.ForProvider
	if useRaw(p) {
		if err := requireProjectID(p); err != nil {
			return managed.ExternalCreation{}, err
		}
		body := map[string]any{
			"layer": p.Layer, "name": p.Name,
			"description": p.Description, "body": p.Content,
		}
		if p.Layer == "project" {
			body["project"] = p.ProjectID
		}
		if err := e.raw.Do(ctx, "POST", skillsCollectionPath(p), body, nil); err != nil {
			return managed.ExternalCreation{}, errors.Wrap(err, errCreateSkill)
		}
		return managed.ExternalCreation{}, nil
	}
	if _, err := e.client.CreateSkill(ctx, laiclient.SkillWrite{
		Layer:       p.Layer,
		Name:        p.Name,
		Description: p.Description,
		Body:        p.Content,
	}); err != nil {
		return managed.ExternalCreation{}, errors.Wrap(err, errCreateSkill)
	}
	return managed.ExternalCreation{}, nil
}

// Update replaces the skill's description and body.
func (e *external) Update(ctx context.Context, mg resource.Managed) (managed.ExternalUpdate, error) {
	cr := mg.(*skillv1beta1.Skill)
	p := cr.Spec.ForProvider
	body := laiclient.SkillUpdate{Description: p.Description, Body: p.Content}
	if useRaw(p) {
		if err := requireProjectID(p); err != nil {
			return managed.ExternalUpdate{}, err
		}
		if err := e.raw.Do(ctx, "PUT", skillPath(p), body, nil); err != nil {
			return managed.ExternalUpdate{}, errors.Wrap(err, errUpdateSkill)
		}
		return managed.ExternalUpdate{}, nil
	}
	if _, err := e.client.UpdateSkill(ctx, p.Layer, p.Name, body); err != nil {
		return managed.ExternalUpdate{}, errors.Wrap(err, errUpdateSkill)
	}
	return managed.ExternalUpdate{}, nil
}

// Delete removes the skill. A skill that is already gone is not an error.
func (e *external) Delete(ctx context.Context, mg resource.Managed) (managed.ExternalDelete, error) {
	cr := mg.(*skillv1beta1.Skill)
	p := cr.Spec.ForProvider
	var delErr error
	if useRaw(p) {
		if err := requireProjectID(p); err != nil {
			return managed.ExternalDelete{}, err
		}
		delErr = e.raw.Do(ctx, "DELETE", skillPath(p), nil, nil)
	} else {
		delErr = e.client.DeleteSkill(ctx, p.Layer, p.Name)
	}
	if delErr != nil && !laiclient.IsNotFound(delErr) {
		return managed.ExternalDelete{}, errors.Wrap(delErr, errDeleteSkill)
	}
	return managed.ExternalDelete{}, nil
}
