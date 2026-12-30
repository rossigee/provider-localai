// Package brandingasset implements the BrandingAsset managed resource: one image
// of a LocalAI instance's branding, uploaded from a ConfigMap.
//
// LocalAI takes these images only through /api/branding/asset/<kind>. It ignores
// logo_file, logo_horizontal_file and favicon_file in POST /api/settings, so a
// Settings resource cannot manage them.
package brandingasset

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"path"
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
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	laiclient "github.com/rossigee/localai-client/client"
	brandingassetv1beta1 "github.com/rossigee/provider-localai/apis/brandingasset/v1beta1"
	"github.com/rossigee/provider-localai/internal/clients"
	"github.com/rossigee/provider-localai/internal/controller/shared"
)

const (
	errNotBrandingAsset = "managed resource is not a BrandingAsset"
	errProviderNotReady = "provider is not ready"
	errGetImage         = "cannot read the image"
	errGetAsset         = "cannot get LocalAI branding asset"
	errUploadAsset      = "cannot upload LocalAI branding asset"
	errDeleteAsset      = "cannot delete LocalAI branding asset"

	controllerName = "brandingassets.brandingasset.localai.m.crossplane.io"
)

// imageType is the media type to upload an image with, and the extension
// LocalAI gives the stored file for it.
type imageType struct{ media, ext string }

var imageTypes = map[string]imageType{
	".svg":  {"image/svg+xml", ".svg"},
	".png":  {"image/png", ".png"},
	".jpg":  {"image/jpeg", ".jpg"},
	".jpeg": {"image/jpeg", ".jpg"},
	".webp": {"image/webp", ".webp"},
	".ico":  {"image/x-icon", ".ico"},
}

// Setup registers the BrandingAsset controller.
func Setup(mgr ctrl.Manager, o xpcontroller.Options) error {
	opts := append(shared.ReconcilerOptions(o, "BrandingAsset"),
		managed.WithExternalConnector(&connector{kube: mgr.GetClient(), configMaps: mgr.GetAPIReader()}),
		managed.WithRecorder(event.NewAPIRecorder(mgr.GetEventRecorder(controllerName))),
	)
	r := managed.NewReconciler(mgr,
		resource.ManagedKind(brandingassetv1beta1.SchemeGroupVersion.WithKind("BrandingAsset")),
		opts...,
	)
	return ctrl.NewControllerManagedBy(mgr).
		Named(controllerName).
		WithOptions(o.ForControllerRuntime()).
		For(&brandingassetv1beta1.BrandingAsset{}).
		Complete(r)
}

type connector struct {
	kube client.Client
	// configMaps reads straight from the API server. The manager's client would
	// start a cache of every ConfigMap in the cluster.
	configMaps client.Reader
}

func (c *connector) Connect(ctx context.Context, mg resource.Managed) (managed.ExternalClient, error) {
	cr, ok := mg.(*brandingassetv1beta1.BrandingAsset)
	if !ok {
		return nil, errors.New(errNotBrandingAsset)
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
	cs, err := clients.GetClientSet(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return &external{raw: cs.Raw, configMaps: c.configMaps}, nil
}

type external struct {
	raw        *clients.RawClient
	configMaps client.Reader
}

func (e *external) Disconnect(_ context.Context) error { return nil }

// image reads the desired image. The ConfigMap is always read from the
// resource's own namespace, so a tenant cannot publish another tenant's data.
func (e *external) image(ctx context.Context, cr *brandingassetv1beta1.BrandingAsset) ([]byte, imageType, error) {
	ref := cr.Spec.ForProvider.ConfigMapRef
	t, ok := imageTypes[strings.ToLower(path.Ext(ref.Key))]
	if !ok {
		return nil, t, errors.Errorf("%s: key %q must end in .svg, .png, .jpg, .jpeg, .webp or .ico", errGetImage, ref.Key)
	}
	cm := &corev1.ConfigMap{}
	if err := e.configMaps.Get(ctx, types.NamespacedName{Namespace: cr.GetNamespace(), Name: ref.Name}, cm); err != nil {
		return nil, t, errors.Wrap(err, errGetImage)
	}
	data, ok := cm.BinaryData[ref.Key]
	if !ok {
		data = []byte(cm.Data[ref.Key])
	}
	if len(data) == 0 {
		return nil, t, errors.Errorf("%s: key %q is missing or empty in ConfigMap %s/%s", errGetImage, ref.Key, cr.GetNamespace(), ref.Name)
	}
	return data, t, nil
}

func (e *external) Observe(ctx context.Context, mg resource.Managed) (managed.ExternalObservation, error) {
	cr := mg.(*brandingassetv1beta1.BrandingAsset)
	kind := cr.Spec.ForProvider.Kind
	file, err := clients.GetBrandingFile(ctx, e.raw, kind)
	if err != nil {
		return managed.ExternalObservation{}, errors.Wrap(err, errGetAsset)
	}
	cr.Status.AtProvider = brandingassetv1beta1.BrandingAssetObservation{File: file}
	if file == "" {
		return managed.ExternalObservation{ResourceExists: false}, nil
	}
	if meta.WasDeleted(cr) {
		// The ConfigMap may already be gone, and Delete does not need it.
		return managed.ExternalObservation{ResourceExists: true, ResourceUpToDate: true}, nil
	}
	want, t, err := e.image(ctx, cr)
	if err != nil {
		return managed.ExternalObservation{}, err
	}
	served, err := clients.GetBrandingAsset(ctx, e.raw, kind)
	if laiclient.IsNotFound(err) {
		// The setting names a file that LocalAI has lost. Upload it again.
		cr.Status.SetConditions(xpv1.Unavailable())
		return managed.ExternalObservation{ResourceExists: true, ResourceUpToDate: false}, nil
	}
	if err != nil {
		return managed.ExternalObservation{}, errors.Wrap(err, errGetAsset)
	}
	sum := sha256.Sum256(served)
	cr.Status.AtProvider.SHA256 = hex.EncodeToString(sum[:])
	cr.Status.SetConditions(xpv1.Available())
	return managed.ExternalObservation{
		ResourceExists:   true,
		ResourceUpToDate: file == kind+t.ext && bytes.Equal(served, want),
	}, nil
}

func (e *external) upload(ctx context.Context, cr *brandingassetv1beta1.BrandingAsset) error {
	data, t, err := e.image(ctx, cr)
	if err != nil {
		return err
	}
	kind := cr.Spec.ForProvider.Kind
	return errors.Wrap(clients.UploadBrandingAsset(ctx, e.raw, kind, kind+t.ext, t.media, data), errUploadAsset)
}

func (e *external) Create(ctx context.Context, mg resource.Managed) (managed.ExternalCreation, error) {
	return managed.ExternalCreation{}, e.upload(ctx, mg.(*brandingassetv1beta1.BrandingAsset))
}

func (e *external) Update(ctx context.Context, mg resource.Managed) (managed.ExternalUpdate, error) {
	return managed.ExternalUpdate{}, e.upload(ctx, mg.(*brandingassetv1beta1.BrandingAsset))
}

// Delete returns LocalAI to its default image.
func (e *external) Delete(ctx context.Context, mg resource.Managed) (managed.ExternalDelete, error) {
	cr := mg.(*brandingassetv1beta1.BrandingAsset)
	return managed.ExternalDelete{}, errors.Wrap(clients.DeleteBrandingAsset(ctx, e.raw, cr.Spec.ForProvider.Kind), errDeleteAsset)
}
