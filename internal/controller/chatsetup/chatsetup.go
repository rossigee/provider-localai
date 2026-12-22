package chatsetup

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"sort"
	"strconv"
	"strings"

	xpcontroller "github.com/crossplane/crossplane-runtime/v2/pkg/controller"
	"github.com/crossplane/crossplane-runtime/v2/pkg/event"
	"github.com/crossplane/crossplane-runtime/v2/pkg/reconciler/managed"
	"github.com/crossplane/crossplane-runtime/v2/pkg/resource"
	xpv1 "github.com/crossplane/crossplane/apis/v2/core/v2"
	"github.com/pkg/errors"
	corev1 "k8s.io/api/core/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	laiclient "github.com/rossigee/localai-client/client"
	chatsetupv1beta1 "github.com/rossigee/provider-localai/apis/chatsetup/v1beta1"
	"github.com/rossigee/provider-localai/internal/clients"
	"github.com/rossigee/provider-localai/internal/controller/shared"
)

const (
	errNotChatSetup     = "managed resource is not a ChatSetup"
	errProviderNotReady = "provider is not ready"
	errGetSetups        = "cannot read LocalAI chat setups"
	errWriteSetups      = "cannot write LocalAI chat setups"

	controllerName = "chatsetup.chatsetup.localai.m.crossplane.io"

	// setupsPath is the well-known file of a user's saved new-chat setups.
	setupsPath = "/api/chats/wellknown/setups"
	// skillsPath and connectorsPath are the owner's live tool library, read
	// to expand the all-off policies.
	skillsPath     = "/api/chats/skills"
	connectorsPath = "/api/chats/mcp-connectors"

	// maxSetups is the file schema's limit of named setups.
	maxSetups = 50

	// maxResponseBytes bounds how much of a LocalAI response is read. The
	// setups file itself is capped at 64 KiB by LocalAI.
	maxResponseBytes = 128 << 10
)

// Setup registers the ChatSetup controller.
func Setup(mgr ctrl.Manager, o xpcontroller.Options) error {
	opts := append(shared.ReconcilerOptions(o, "ChatSetup"),
		managed.WithExternalConnector(&connector{kube: mgr.GetClient()}),
		managed.WithRecorder(event.NewAPIRecorder(mgr.GetEventRecorder(controllerName))),
	)
	r := managed.NewReconciler(mgr,
		resource.ManagedKind(chatsetupv1beta1.SchemeGroupVersion.WithKind("ChatSetup")),
		opts...,
	)
	return ctrl.NewControllerManagedBy(mgr).Named(controllerName).WithOptions(o.ForControllerRuntime()).For(&chatsetupv1beta1.ChatSetup{}).Complete(r)
}

type connector struct{ kube client.Client }

func (c *connector) Connect(ctx context.Context, mg resource.Managed) (managed.ExternalClient, error) {
	cr, ok := mg.(*chatsetupv1beta1.ChatSetup)
	if !ok {
		return nil, errors.New(errNotChatSetup)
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
		return nil, errors.Wrap(err, "cannot build LocalAI client config")
	}
	cs, err := clients.GetClientSet(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return &external{cfg: cfg, httpClient: cs.HTTP}, nil
}

// setupTools is the wire shape of a setup's tool switches. LocalAI stores
// snake_case keys; empty lists are omitted.
type setupTools struct {
	BuiltinsOff []string `json:"builtins_off,omitempty"`
	BuiltinsOn  []string `json:"builtins_on,omitempty"`
	AddonsOff   []string `json:"addons_off,omitempty"`
	MCPOff      []string `json:"mcp_off,omitempty"`
	SkillsOff   []string `json:"skills_off,omitempty"`
}

// setupEntry is one named setup in the file.
type setupEntry struct {
	ID     string      `json:"id"`
	Name   string      `json:"name"`
	Model  string      `json:"model,omitempty"`
	Effort string      `json:"effort,omitempty"`
	Tools  *setupTools `json:"tools,omitempty"`
}

// setupDoc is the whole LocalAI/setups.json document.
type setupDoc struct {
	Default string       `json:"default,omitempty"`
	Setups  []setupEntry `json:"setups"`
}

// wellKnownFile is the API's wrapper around a well-known file.
type wellKnownFile struct {
	Exists  bool            `json:"exists"`
	Version int64           `json:"version"`
	Valid   *bool           `json:"valid"`
	Errors  []string        `json:"errors"`
	Data    json.RawMessage `json:"data"`
}

// skillEntry is one skill in LocalAI's layered library.
type skillEntry struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Layer string `json:"layer"`
}

type skillsList struct {
	Skills []skillEntry `json:"skills"`
}

// connectorEntry is one per-user MCP connector.
type connectorEntry struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type connectorsList struct {
	Connectors []connectorEntry `json:"connectors"`
}

type external struct {
	cfg        laiclient.Config
	httpClient *http.Client
}

func (e *external) Disconnect(_ context.Context) error { return nil }

// ownerPath appends the owner impersonation, the same ?user_id= the project
// and connector routes take. LocalAI accepts it from an administrator and
// scopes the call to that user.
func ownerPath(path, owner string) string {
	if owner == "" {
		return path
	}
	return path + "?user_id=" + url.QueryEscape(owner)
}

// do performs one API call. ifMatch >= 0 sends it as the If-Match version.
func (e *external) do(ctx context.Context, method, path string, body any, ifMatch int64, out any) error {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return errors.Wrap(err, "cannot encode request")
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(e.cfg.BaseURL, "/")+path, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if e.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+e.cfg.APIKey)
	}
	if ifMatch >= 0 {
		req.Header.Set("If-Match", strconv.Quote(strconv.FormatInt(ifMatch, 10)))
	}
	resp, err := e.httpClient.Do(req)
	if err != nil {
		return err
	}
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	closeErr := resp.Body.Close()
	if readErr != nil {
		return errors.Wrap(readErr, "cannot read LocalAI response")
	}
	if closeErr != nil {
		return errors.Wrap(closeErr, "cannot close LocalAI response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return errors.Errorf("LocalAI returned %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return errors.Wrap(err, "cannot decode LocalAI response")
		}
	}
	return nil
}

// get reads the owner's setups file. exists is false when the file is not
// there. An invalid file is an error: it is never overwritten.
func (e *external) get(ctx context.Context, owner string) (doc setupDoc, version int64, exists bool, err error) {
	var file wellKnownFile
	if err := e.do(ctx, http.MethodGet, ownerPath(setupsPath, owner), nil, -1, &file); err != nil {
		return setupDoc{}, 0, false, err
	}
	if !file.Exists {
		return setupDoc{}, file.Version, false, nil
	}
	if file.Valid != nil && !*file.Valid {
		return setupDoc{}, file.Version, false, errors.Errorf("the setups file is invalid: %s", strings.Join(file.Errors, "; "))
	}
	if len(file.Data) > 0 && string(file.Data) != "null" {
		if err := json.Unmarshal(file.Data, &doc); err != nil {
			return setupDoc{}, file.Version, false, errors.Wrap(err, "cannot decode setups")
		}
	}
	return doc, file.Version, true, nil
}

// put replaces the owner's setups file with doc at the given version.
func (e *external) put(ctx context.Context, owner string, doc setupDoc, version int64) error {
	return e.do(ctx, http.MethodPut, ownerPath(setupsPath, owner),
		map[string]any{"replace": true, "values": doc}, version, nil)
}

// sortedSet returns the values as a sorted, de-duplicated set, with empty
// entries dropped. A nil result means no entries.
func sortedSet(in []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, v := range in {
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

func normalizeTools(t *setupTools) setupTools {
	if t == nil {
		return setupTools{}
	}
	return setupTools{
		BuiltinsOff: sortedSet(t.BuiltinsOff),
		BuiltinsOn:  sortedSet(t.BuiltinsOn),
		AddonsOff:   sortedSet(t.AddonsOff),
		MCPOff:      sortedSet(t.MCPOff),
		SkillsOff:   sortedSet(t.SkillsOff),
	}
}

// expandTools resolves the all-off policies against the owner's live tool
// library. The result is sorted and de-duplicated. SkillsOn and MCPOn are
// exceptions to their policy only.
func (e *external) expandTools(ctx context.Context, owner string, t *chatsetupv1beta1.ChatSetupTools) (*setupTools, error) {
	if t == nil {
		return nil, nil
	}
	out := setupTools{
		BuiltinsOff: sortedSet(t.BuiltinsOff),
		BuiltinsOn:  sortedSet(t.BuiltinsOn),
		AddonsOff:   sortedSet(t.AddonsOff),
		MCPOff:      sortedSet(t.MCPOff),
		SkillsOff:   sortedSet(t.SkillsOff),
	}
	if t.SkillsOffAll {
		var list skillsList
		if err := e.do(ctx, http.MethodGet, ownerPath(skillsPath, owner), nil, -1, &list); err != nil {
			return nil, errors.Wrap(err, "cannot list LocalAI skills")
		}
		keep := map[string]bool{}
		for _, n := range t.SkillsOn {
			keep[n] = true
		}
		for _, s := range list.Skills {
			if s.Layer == "builtin" || keep[s.ID] || keep[s.Name] {
				continue
			}
			out.SkillsOff = append(out.SkillsOff, s.ID)
		}
	}
	if t.MCPOffAll {
		var list connectorsList
		if err := e.do(ctx, http.MethodGet, ownerPath(connectorsPath, owner), nil, -1, &list); err != nil {
			return nil, errors.Wrap(err, "cannot list LocalAI MCP connectors")
		}
		keep := map[string]bool{}
		for _, n := range t.MCPOn {
			keep[n] = true
		}
		for _, c := range list.Connectors {
			if keep[c.ID] || keep[c.Name] || keep["connector:"+c.ID] {
				continue
			}
			out.MCPOff = append(out.MCPOff, "connector:"+c.ID)
		}
	}
	out.SkillsOff = sortedSet(out.SkillsOff)
	out.MCPOff = sortedSet(out.MCPOff)
	return &out, nil
}

// toEntry converts the desired parameters and their expanded tools to the
// wire shape.
func toEntry(p chatsetupv1beta1.ChatSetupParameters, tools *setupTools) setupEntry {
	out := setupEntry{ID: p.ID, Name: p.Name, Model: p.Model, Effort: p.Effort}
	if t := normalizeTools(tools); !reflect.DeepEqual(t, setupTools{}) {
		out.Tools = &t
	}
	return out
}

func findSetup(doc setupDoc, id string) (setupEntry, bool) {
	for _, s := range doc.Setups {
		if s.ID == id {
			return s, true
		}
	}
	return setupEntry{}, false
}

// setupMatches compares the desired parameters with the stored setup.
func setupMatches(p chatsetupv1beta1.ChatSetupParameters, got setupEntry, tools *setupTools) bool {
	want := toEntry(p, tools)
	return want.ID == got.ID && want.Name == got.Name && want.Model == got.Model &&
		want.Effort == got.Effort && reflect.DeepEqual(normalizeTools(want.Tools), normalizeTools(got.Tools))
}

// upsert writes the desired setup into doc, preserving the other setups and
// keeping the file's default consistent with the spec.
func upsert(doc setupDoc, p chatsetupv1beta1.ChatSetupParameters, tools *setupTools) (setupDoc, error) {
	entry := toEntry(p, tools)
	found := false
	for i := range doc.Setups {
		if doc.Setups[i].ID == p.ID {
			doc.Setups[i] = entry
			found = true
			break
		}
	}
	if !found {
		if len(doc.Setups) >= maxSetups {
			return doc, errors.Errorf("the setups file already holds %d setups", maxSetups)
		}
		doc.Setups = append(doc.Setups, entry)
	}
	if p.Default {
		doc.Default = p.ID
	} else if doc.Default == p.ID {
		doc.Default = ""
	}
	return doc, nil
}

func (e *external) Observe(ctx context.Context, mg resource.Managed) (managed.ExternalObservation, error) {
	cr, ok := mg.(*chatsetupv1beta1.ChatSetup)
	if !ok {
		return managed.ExternalObservation{}, errors.New(errNotChatSetup)
	}
	want := cr.Spec.ForProvider
	doc, version, exists, err := e.get(ctx, want.Owner)
	if err != nil {
		return managed.ExternalObservation{}, errors.Wrap(err, errGetSetups)
	}
	cr.Status.AtProvider = chatsetupv1beta1.ChatSetupObservation{
		Owner: want.Owner, ID: want.ID, DefaultID: doc.Default, Version: version,
	}
	if !exists {
		return managed.ExternalObservation{ResourceExists: false}, nil
	}
	got, found := findSetup(doc, want.ID)
	if !found {
		return managed.ExternalObservation{ResourceExists: false}, nil
	}
	tools, err := e.expandTools(ctx, want.Owner, want.Tools)
	if err != nil {
		return managed.ExternalObservation{}, err
	}
	cr.Status.SetConditions(xpv1.Available())
	upToDate := setupMatches(want, got, tools) && (doc.Default == want.ID) == want.Default
	return managed.ExternalObservation{ResourceExists: true, ResourceUpToDate: upToDate}, nil
}

func (e *external) apply(ctx context.Context, cr *chatsetupv1beta1.ChatSetup) error {
	want := cr.Spec.ForProvider
	doc, version, _, err := e.get(ctx, want.Owner)
	if err != nil {
		return errors.Wrap(err, errGetSetups)
	}
	tools, err := e.expandTools(ctx, want.Owner, want.Tools)
	if err != nil {
		return err
	}
	doc, err = upsert(doc, want, tools)
	if err != nil {
		return err
	}
	if err := e.put(ctx, want.Owner, doc, version); err != nil {
		return errors.Wrap(err, errWriteSetups)
	}
	return nil
}

func (e *external) Create(ctx context.Context, mg resource.Managed) (managed.ExternalCreation, error) {
	cr, ok := mg.(*chatsetupv1beta1.ChatSetup)
	if !ok {
		return managed.ExternalCreation{}, errors.New(errNotChatSetup)
	}
	return managed.ExternalCreation{}, e.apply(ctx, cr)
}

func (e *external) Update(ctx context.Context, mg resource.Managed) (managed.ExternalUpdate, error) {
	cr, ok := mg.(*chatsetupv1beta1.ChatSetup)
	if !ok {
		return managed.ExternalUpdate{}, errors.New(errNotChatSetup)
	}
	return managed.ExternalUpdate{}, e.apply(ctx, cr)
}

// Delete removes the managed setup from the file and clears the default when
// it pointed at it. Other setups are kept; an absent file or setup is a no-op.
func (e *external) Delete(ctx context.Context, mg resource.Managed) (managed.ExternalDelete, error) {
	cr, ok := mg.(*chatsetupv1beta1.ChatSetup)
	if !ok {
		return managed.ExternalDelete{}, errors.New(errNotChatSetup)
	}
	want := cr.Spec.ForProvider
	doc, version, exists, err := e.get(ctx, want.Owner)
	if err != nil {
		return managed.ExternalDelete{}, errors.Wrap(err, errGetSetups)
	}
	if !exists {
		return managed.ExternalDelete{}, nil
	}
	for i := range doc.Setups {
		if doc.Setups[i].ID != want.ID {
			continue
		}
		doc.Setups = append(doc.Setups[:i], doc.Setups[i+1:]...)
		if doc.Default == want.ID {
			doc.Default = ""
		}
		if err := e.put(ctx, want.Owner, doc, version); err != nil {
			return managed.ExternalDelete{}, errors.Wrap(err, errWriteSetups)
		}
		break
	}
	return managed.ExternalDelete{}, nil
}
