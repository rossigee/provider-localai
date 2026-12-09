// Package kubernetesconnection implements the KubernetesConnection managed
// resource: a LocalAI Kubernetes add-on connector binding managed with
// GitOps semantics.
//
// The binding holds one kubeconfig context as its sealed credential and
// names the cluster (<server>#context=<name>) as its resource. Agents use
// it through their own connection sets; like mail it is a tool-only kind, so
// it never listens and the server refuses enabled/accept_any on it. The
// binding belongs to the identity behind the ProviderConfig's API key, or
// to spec.forProvider.owner when set.
package kubernetesconnection

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/netip"
	"net/url"
	"sort"
	"strconv"
	"strings"

	xpcontroller "github.com/crossplane/crossplane-runtime/v2/pkg/controller"
	"github.com/crossplane/crossplane-runtime/v2/pkg/event"
	"github.com/crossplane/crossplane-runtime/v2/pkg/meta"
	"github.com/crossplane/crossplane-runtime/v2/pkg/reconciler/managed"
	"github.com/crossplane/crossplane-runtime/v2/pkg/resource"
	xpv1 "github.com/crossplane/crossplane/apis/v2/core/v2"

	"github.com/pkg/errors"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	laiclient "github.com/rossigee/localai-client/client"
	kubernetesconnectionv1beta1 "github.com/rossigee/provider-localai/apis/kubernetesconnection/v1beta1"
	"github.com/rossigee/provider-localai/internal/clients"
	"github.com/rossigee/provider-localai/internal/controller/shared"
)

const (
	errNotKubernetesConnection = "managed resource is not a KubernetesConnection"
	errProviderNotReady        = "provider is not ready"
	errGetSecret               = "cannot read the kubeconfig secret"
	errBuildCredential         = "cannot build the kubernetes credential"
	errGetConnection           = "cannot get LocalAI kubernetes connection"
	errCreateConnection        = "cannot create LocalAI kubernetes connection"
	errUpdateConnection        = "cannot update LocalAI kubernetes connection"
	errDeleteConnection        = "cannot delete LocalAI kubernetes connection"

	controllerName = "kubernetesconnections.kubernetesconnection.localai.m.crossplane.io"

	// TestAnnotation, when set on the resource and changed, asks the
	// controller to run the connector's test (a kubeconfig shape check) and
	// record the outcome in status.lastTestResult.
	TestAnnotation = "localai.crossplane.io/test"

	kubernetesKind = "kubernetes"

	// contextMark separates the server from the context name in a binding's
	// resource key, the form the Kubernetes add-on keys clusters by.
	contextMark = "#context="
)

var (
	errNotHTTPS       = errors.New("the server must be an https URL with no path")
	errLocalServer    = errors.New("the server must not be a loopback, link-local, unspecified, multicast or cloud metadata address")
	errUnsafeKubeconf = errors.New("the kubeconfig cannot be used")
)

// Setup registers the KubernetesConnection controller.
func Setup(mgr ctrl.Manager, o xpcontroller.Options) error {
	opts := append(shared.ReconcilerOptions(o, "KubernetesConnection"),
		managed.WithExternalConnector(&connector{kube: mgr.GetClient()}),
		managed.WithRecorder(event.NewAPIRecorder(mgr.GetEventRecorder(controllerName))),
	)
	r := managed.NewReconciler(mgr,
		resource.ManagedKind(kubernetesconnectionv1beta1.SchemeGroupVersion.WithKind("KubernetesConnection")),
		opts...,
	)
	return ctrl.NewControllerManagedBy(mgr).
		Named(controllerName).
		WithOptions(o.ForControllerRuntime()).
		For(&kubernetesconnectionv1beta1.KubernetesConnection{}).
		Complete(r)
}

type connector struct{ kube client.Client }

func (c *connector) Connect(ctx context.Context, mg resource.Managed) (managed.ExternalClient, error) {
	cr, ok := mg.(*kubernetesconnectionv1beta1.KubernetesConnection)
	if !ok {
		return nil, errors.New(errNotKubernetesConnection)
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

func (e *external) kubeconfig(ctx context.Context, cr *kubernetesconnectionv1beta1.KubernetesConnection) (string, error) {
	ref := cr.Spec.ForProvider.KubeconfigSecretRef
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

// credential validates the kubeconfig, resolves the pinned context and
// returns its resource key (<server>#context=<name>) along with the SHA-256
// of the kubeconfig, which the controller stores in status to detect
// rotation. The kubeconfig itself is sent to LocalAI as the binding token
// and is never logged.
func credential(cr *kubernetesconnectionv1beta1.KubernetesConnection, kubeconfig string) (string, string, string, string, error) {
	p := &cr.Spec.ForProvider
	server, ctxName, err := resolveTarget(kubeconfig, p.Context)
	if err != nil {
		return "", "", "", "", errors.Wrap(err, errBuildCredential)
	}
	sum := sha256.Sum256([]byte(kubeconfig))
	return kubeconfig, hex.EncodeToString(sum[:]), server, server + contextMark + ctxName, nil
}

func desiredWriteMode(p *kubernetesconnectionv1beta1.KubernetesConnectionParameters) string {
	if p.WriteMode == "" {
		return "propose"
	}
	return p.WriteMode
}

// resolveTarget picks the context the binding pins (the requested one, else
// the kubeconfig's only or current one, as the add-on page does) and returns
// the normalized server of its cluster. It refuses the kubeconfig shapes
// the add-on refuses — file references, credential plugins, proxies,
// disabled TLS verification, passwords — so an unusable credential fails
// here with a named field instead of at LocalAI as an opaque refusal. No
// error carries a kubeconfig value.
func resolveTarget(kubeconfig, wantContext string) (string, string, error) {
	cfg, err := clientcmd.Load([]byte(kubeconfig))
	if err != nil {
		return "", "", fmt.Errorf("%w: it is not a readable kubeconfig", errUnsafeKubeconf)
	}
	names := make([]string, 0, len(cfg.Contexts))
	for name := range cfg.Contexts {
		names = append(names, name)
	}
	sort.Strings(names)

	ctxName := wantContext
	switch {
	case ctxName != "":
		if _, ok := cfg.Contexts[ctxName]; !ok {
			return "", "", fmt.Errorf("%w: the kubeconfig has no context %q", errUnsafeKubeconf, ctxName)
		}
	case len(names) == 1:
		ctxName = names[0]
	case cfg.CurrentContext != "" && cfg.Contexts[cfg.CurrentContext] != nil:
		ctxName = cfg.CurrentContext
	default:
		return "", "", fmt.Errorf("%w: the kubeconfig has %d contexts; set spec.forProvider.context", errUnsafeKubeconf, len(names))
	}

	ctx := cfg.Contexts[ctxName]
	cl, ok := cfg.Clusters[ctx.Cluster]
	if !ok || cl == nil {
		return "", "", fmt.Errorf("%w: the context names no cluster of the kubeconfig", errUnsafeKubeconf)
	}
	user, ok := cfg.AuthInfos[ctx.AuthInfo]
	if !ok || user == nil {
		user = &clientcmdapi.AuthInfo{}
	}
	switch {
	case cl.CertificateAuthority != "":
		return "", "", unsafeField("certificate-authority", "embed it as certificate-authority-data")
	case cl.ProxyURL != "":
		return "", "", unsafeField("proxy-url", "the add-on connects directly")
	case cl.InsecureSkipTLSVerify:
		return "", "", unsafeField("insecure-skip-tls-verify", "the server certificate must be checked")
	case user.ClientCertificate != "":
		return "", "", unsafeField("client-certificate", "embed it as client-certificate-data")
	case user.ClientKey != "":
		return "", "", unsafeField("client-key", "embed it as client-key-data")
	case user.TokenFile != "":
		return "", "", unsafeField("tokenFile", "embed the token")
	case user.Exec != nil:
		return "", "", unsafeField("exec", "the add-on runs no credential plugin; use a token")
	case user.AuthProvider != nil:
		return "", "", unsafeField("auth-provider", "the add-on runs no credential plugin; use a token")
	case user.Username != "" || user.Password != "":
		return "", "", unsafeField("username", "use a token or a client certificate")
	}

	server, err := normalizeServer(cl.Server)
	if err != nil {
		return "", "", fmt.Errorf("%w: %s", errUnsafeKubeconf, err.Error())
	}
	return server, ctxName, nil
}

func unsafeField(field, why string) error {
	return fmt.Errorf("%w: %s is not supported (%s)", errUnsafeKubeconf, field, why)
}

// normalizeServer writes a server URL the one way the Kubernetes add-on keys
// clusters by: https, host in lower case without trailing dots, an IP
// address in canonical form, the port as a number and omitted when 443, and
// no user, path, query or fragment. Loopback, link-local, unspecified,
// multicast and cloud metadata literal addresses are refused.
func normalizeServer(s string) (string, error) {
	if strings.ContainsAny(s, "?#") {
		return "", errNotHTTPS
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return "", errNotHTTPS
	}
	if u.Path != "" && u.Path != "/" {
		return "", errNotHTTPS
	}
	host := strings.TrimRight(strings.ToLower(u.Hostname()), ".")
	port := u.Port()
	if host == "" || (port == "" && strings.HasSuffix(u.Host, ":")) {
		return "", errNotHTTPS
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Zone() != "" {
			return "", errNotHTTPS
		}
		ip = ip.Unmap()
		if blockedAddr(ip) {
			return "", errLocalServer
		}
		host = ip.String()
	}
	if port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return "", errNotHTTPS
		}
		port = strconv.FormatUint(n, 10)
	}
	if port == "443" {
		port = ""
	}
	hp := host
	if strings.Contains(host, ":") {
		hp = "[" + host + "]"
	}
	if port != "" {
		hp += ":" + port
	}
	return "https://" + hp, nil
}

// blockedAddr reports an address the credential must not reach: the host's
// own or local-link addresses and the cloud metadata endpoints.
func blockedAddr(ip netip.Addr) bool {
	if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
		return true
	}
	switch ip.String() {
	case "100.100.100.200", "fd00:ec2::254":
		return true
	}
	// NAT64 well-known prefix 64:ff9b::/96 (and the local-use 64:ff9b:1::/48)
	// embedding a blocked IPv4 address.
	if isNAT64(ip) {
		return blockedAddr(ipv4Of(ip))
	}
	return false
}

func isNAT64(ip netip.Addr) bool {
	if !ip.Is6() || ip.Is4In6() {
		return false
	}
	b := ip.As16()
	// 64:ff9b::/96: 0064 ff9b 0000 0000 0000 0000 || ipv4
	if b[0] == 0x00 && b[1] == 0x64 && b[2] == 0xff && b[3] == 0x9b &&
		b[4] == 0 && b[5] == 0 && b[6] == 0 && b[7] == 0 && b[8] == 0 && b[9] == 0 && b[10] == 0 && b[11] == 0 {
		return true
	}
	// 64:ff9b:1::/48: 0064 ff9b 0001 || ipv4 in last 32 bits
	return b[0] == 0x00 && b[1] == 0x64 && b[2] == 0xff && b[3] == 0x9b && b[4] == 0x00 && b[5] == 0x01
}

func ipv4Of(ip netip.Addr) netip.Addr {
	b := ip.As16()
	return netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]})
}

func (e *external) Observe(ctx context.Context, mg resource.Managed) (managed.ExternalObservation, error) {
	cr := mg.(*kubernetesconnectionv1beta1.KubernetesConnection)
	id := meta.GetExternalName(cr)
	if id == "" {
		return managed.ExternalObservation{ResourceExists: false}, nil
	}

	kubeconfig, kcErr := e.kubeconfig(ctx, cr)
	var credHash, server, key string
	if kcErr == nil {
		_, credHash, server, key, kcErr = credential(cr, kubeconfig)
	}

	b, err := clients.GetConnector(ctx, e.raw, id, cr.Spec.ForProvider.Owner)
	if err != nil {
		if isNotFound(err) {
			return managed.ExternalObservation{ResourceExists: false}, nil
		}
		return managed.ExternalObservation{}, errors.Wrap(err, errGetConnection)
	}
	if b.Kind != kubernetesKind {
		return managed.ExternalObservation{}, errors.Errorf("connector %q is kind %q, not %q; not touching it", id, b.Kind, kubernetesKind)
	}

	p := &cr.Spec.ForProvider
	// Enabled is not compared: Kubernetes is tool-only and LocalAI refuses
	// enabled on write, so the observed flag is always false and never drift.
	// The kubeconfig hash (and with it the derived resource) is compared
	// only when the kubeconfig could be read and parsed, mirroring
	// MailConnection's password handling.
	upToDate := b.Name == p.Name &&
		b.WriteMode == desiredWriteMode(p) &&
		(kcErr != nil || cr.Status.AtProvider.CredentialHash == credHash) &&
		sameResources(b.Resources, key, kcErr == nil)

	cr.Status.AtProvider.BindingID = b.ID
	cr.Status.AtProvider.Enabled = b.Enabled
	cr.Status.AtProvider.WriteMode = b.WriteMode
	if server != "" {
		cr.Status.AtProvider.Server = server
	}
	if key != "" {
		if _, name, ok := strings.Cut(key, contextMark); ok {
			cr.Status.AtProvider.Context = name
		}
	}
	// CredentialHash is only written by Create/Update (it records what was
	// last applied). Observe only compares, so a kubeconfig rotation shows
	// up as drift instead of being silently adopted.

	e.maybeTest(ctx, cr, id)

	cr.Status.SetConditions(xpv1.Available())
	return managed.ExternalObservation{ResourceExists: true, ResourceUpToDate: upToDate}, nil
}

// sameResources reports whether the binding serves the derived resource.
// When the kubeconfig could not be parsed the derived key is unknown and
// the comparison is skipped, as with the credential hash.
func sameResources(got []string, want string, derived bool) bool {
	if !derived {
		return true
	}
	return len(got) == 1 && got[0] == want
}

// maybeTest runs the binding's connectivity test when the test annotation
// has changed since last run and records the outcome in status. A failed
// test is reported in status, not as an error: the binding may be fine and
// only the shape check (all the host can run for this kind) may have failed.
func (e *external) maybeTest(ctx context.Context, cr *kubernetesconnectionv1beta1.KubernetesConnection, id string) {
	want := cr.GetAnnotations()[TestAnnotation]
	if want == "" || want == cr.Status.AtProvider.LastTestTriggeredAt {
		return
	}
	cr.Status.AtProvider.LastTestTriggeredAt = want
	if _, err := clients.TestConnector(ctx, e.raw, id, cr.Spec.ForProvider.Owner); err != nil {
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
	cr := mg.(*kubernetesconnectionv1beta1.KubernetesConnection)
	kubeconfig, err := e.kubeconfig(ctx, cr)
	if err != nil {
		return managed.ExternalCreation{}, err
	}
	token, hash, server, key, err := credential(cr, kubeconfig)
	if err != nil {
		return managed.ExternalCreation{}, err
	}
	p := &cr.Spec.ForProvider
	created, err := clients.CreateConnector(ctx, e.raw, clients.ConnectorWrite{
		Name:      p.Name,
		Kind:      kubernetesKind,
		Token:     token,
		WriteMode: desiredWriteMode(p),
		Resources: []string{key},
		Owner:     p.Owner,
	})
	adopted := false
	if err != nil {
		if !clients.IsNameTaken(err) {
			return managed.ExternalCreation{}, errors.Wrap(err, errCreateConnection)
		}
		// A binding with the same name exists. Adopt it when it is a
		// kubernetes binding, then let the next reconcile push any spec
		// drift.
		existing, lerr := clients.LookupConnectorByName(ctx, e.raw, kubernetesKind, p.Name, p.Owner)
		if lerr != nil {
			return managed.ExternalCreation{}, errors.Wrap(lerr, errCreateConnection)
		}
		if existing == nil {
			return managed.ExternalCreation{}, errors.Wrap(err, errCreateConnection)
		}
		created = existing
		adopted = true
	}
	meta.SetExternalName(cr, created.ID)
	cr.Status.AtProvider.BindingID = created.ID
	cr.Status.AtProvider.Enabled = created.Enabled
	cr.Status.AtProvider.WriteMode = created.WriteMode
	cr.Status.AtProvider.Server = server
	if _, name, ok := strings.Cut(key, contextMark); ok {
		cr.Status.AtProvider.Context = name
	}
	// An adopted binding keeps whatever credential and resource it already
	// has: leave the hash unset so the next Observe reports drift and the
	// next Update pushes the spec's kubeconfig and resource.
	if !adopted {
		cr.Status.AtProvider.CredentialHash = hash
	}
	return managed.ExternalCreation{}, nil
}

func (e *external) Update(ctx context.Context, mg resource.Managed) (managed.ExternalUpdate, error) {
	cr := mg.(*kubernetesconnectionv1beta1.KubernetesConnection)
	id := meta.GetExternalName(cr)
	p := &cr.Spec.ForProvider

	kubeconfig, err := e.kubeconfig(ctx, cr)
	if err != nil {
		return managed.ExternalUpdate{}, err
	}
	token, hash, server, key, err := credential(cr, kubeconfig)
	if err != nil {
		return managed.ExternalUpdate{}, err
	}
	// Only resend the secret when it changed (or was never recorded).
	if cr.Status.AtProvider.CredentialHash == hash {
		token = ""
	}
	if err := clients.UpdateConnector(ctx, e.raw, id, clients.ConnectorWrite{
		Name:      p.Name,
		WriteMode: desiredWriteMode(p),
		Token:     token,
		Resources: []string{key},
		Owner:     p.Owner,
	}); err != nil {
		return managed.ExternalUpdate{}, errors.Wrap(err, errUpdateConnection)
	}
	cr.Status.AtProvider.CredentialHash = hash
	cr.Status.AtProvider.Server = server
	if _, name, ok := strings.Cut(key, contextMark); ok {
		cr.Status.AtProvider.Context = name
	}
	return managed.ExternalUpdate{}, nil
}

func (e *external) Delete(ctx context.Context, mg resource.Managed) (managed.ExternalDelete, error) {
	cr := mg.(*kubernetesconnectionv1beta1.KubernetesConnection)
	id := meta.GetExternalName(cr)
	if id == "" {
		return managed.ExternalDelete{}, nil
	}
	if err := clients.DeleteConnector(ctx, e.raw, id, cr.Spec.ForProvider.Owner); err != nil {
		return managed.ExternalDelete{}, errors.Wrap(err, errDeleteConnection)
	}
	return managed.ExternalDelete{}, nil
}

func isNotFound(err error) bool {
	return laiclient.IsNotFound(err)
}
