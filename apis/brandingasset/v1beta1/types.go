package v1beta1

import (
	"github.com/crossplane/crossplane-runtime/v2/pkg/resource"
	xpv1 "github.com/crossplane/crossplane/apis/v2/core/v2"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ConfigMapKeyReference names a key of a ConfigMap in the namespace of the
// resource that holds the reference.
type ConfigMapKeyReference struct {
	// Name of the ConfigMap.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`

	// Key that holds the image, in data or binaryData. Its file extension gives
	// the image type: .svg, .png, .jpg, .jpeg, .webp or .ico.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:Pattern=`\.(svg|png|jpg|jpeg|webp|ico)$`
	Key string `json:"key"`
}

// BrandingAssetParameters define the desired image.
type BrandingAssetParameters struct {
	// Kind is the image this resource manages: logo, logo_horizontal or favicon.
	// A LocalAI instance has one image of each kind, so use one BrandingAsset
	// per kind and instance. It cannot be changed.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:Enum=logo;logo_horizontal;favicon
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="kind cannot be changed"
	Kind string `json:"kind"`

	// ConfigMapRef names the ConfigMap key that holds the image. The ConfigMap
	// must be in the namespace of this resource.
	// +kubebuilder:validation:Required
	ConfigMapRef ConfigMapKeyReference `json:"configMapRef"`
}

// BrandingAssetObservation is the observed state of the image in LocalAI.
type BrandingAssetObservation struct {
	// File is the name LocalAI stores the uploaded image under.
	File string `json:"file,omitempty"`

	// SHA256 is the digest of the image LocalAI serves.
	SHA256 string `json:"sha256,omitempty"`
}

type BrandingAssetSpec struct {
	xpv1.ManagedResourceSpec `json:",inline"`
	ForProvider              BrandingAssetParameters `json:"forProvider"`
}

type BrandingAssetStatus struct {
	xpv1.ManagedResourceStatus `json:",inline"`
	AtProvider                 BrandingAssetObservation `json:"atProvider,omitempty"`
}

// A BrandingAsset uploads one image of a LocalAI instance's branding and keeps
// it in place. Deleting it returns LocalAI to its default image.
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,categories={crossplane,managed,localai}
// +kubebuilder:printcolumn:name="KIND",type=string,JSONPath=".spec.forProvider.kind"
// +kubebuilder:printcolumn:name="READY",type=string,JSONPath=".status.conditions[?(@.type=='Ready')].status"
// +kubebuilder:printcolumn:name="SYNCED",type=string,JSONPath=".status.conditions[?(@.type=='Synced')].status"
// +kubebuilder:printcolumn:name="AGE",type=date,JSONPath=".metadata.creationTimestamp"
type BrandingAsset struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              BrandingAssetSpec   `json:"spec"`
	Status            BrandingAssetStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type BrandingAssetList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []BrandingAsset `json:"items"`
}

// GetItems returns the BrandingAssets as managed resources.
func (l *BrandingAssetList) GetItems() []resource.Managed {
	out := make([]resource.Managed, 0, len(l.Items))
	for i := range l.Items {
		out = append(out, &l.Items[i])
	}
	return out
}
