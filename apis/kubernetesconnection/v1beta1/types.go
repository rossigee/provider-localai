package v1beta1

import (
	"github.com/crossplane/crossplane-runtime/v2/pkg/resource"
	xpv1 "github.com/crossplane/crossplane/apis/v2/core/v2"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// KubernetesConnectionParameters define the desired state of a LocalAI
// kubernetes connector binding. The binding belongs to the identity behind
// the ProviderConfig's API key unless Owner is set. Saved agents of that
// identity reference it in their connections (spec.forProvider.connections
// under the "kubernetes" add-on), and the add-on requires the connection and
// the agent to share an owner.
type KubernetesConnectionParameters struct {
	// Name is the connection name in LocalAI, unique per owner. It is what
	// agents and people pick from the connection list.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=100
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9][A-Za-z0-9 ._-]*$`
	Name string `json:"name"`

	// KubeconfigSecretRef references the key holding the kubeconfig: one
	// context, all data embedded (certificate-authority-data and token or
	// client-certificate-data/client-key-data), at most 16 KiB. The value is
	// never logged nor reported in status. The reference is resolved in the
	// resource's own namespace unless namespace is set.
	// +kubebuilder:validation:Required
	KubeconfigSecretRef xpv1.SecretKeySelector `json:"kubeconfigSecretRef"`

	// Context names the kubeconfig context the binding pins. Empty uses the
	// kubeconfig's only context, or its current context when it has several.
	// The cluster the context names becomes the binding's resource
	// (<server>#context=<name>); the add-on refuses a resource whose server
	// differs from the context's server.
	// +optional
	Context string `json:"context,omitempty"`

	// WriteMode decides whether write tools need confirmation. "off" allows
	// no write; "propose" stores each write as a proposal the person
	// confirms; "auto" lets writes run at once. Defaults to "propose", the
	// Kubernetes add-on page's default for a new connection.
	// +kubebuilder:validation:Enum=off;propose;auto
	// +optional
	WriteMode string `json:"writeMode,omitempty"`

	// Owner is the LocalAI user id the binding belongs to. Set it to the
	// owner of the agents that use the connection: the add-on requires the
	// connection and the agent to share an owner, and the provider then acts
	// as that user (?user_id=) when it manages the binding. Empty creates the
	// binding as the identity behind the ProviderConfig's API key.
	// +optional
	Owner string `json:"owner,omitempty"`

	// Enabled is ignored. Kubernetes is a tool-only LocalAI connection kind:
	// the server refuses enabled (and accept_any) with 400 "a tool-only
	// connection does not listen". The field is retained for symmetry with
	// MailConnection; the controller never sends it to LocalAI.
	// +optional
	Enabled *bool `json:"enabled,omitempty"`
}

// KubernetesConnectionObservation reflects the state LocalAI reports for the
// binding.
type KubernetesConnectionObservation struct {
	// BindingID is the ID LocalAI assigned to the binding. It is also the
	// external name of this resource. Agents name the binding by this ID in
	// their connection sets.
	BindingID string `json:"bindingId,omitempty"`

	// Enabled is the binding's current enabled flag. For kubernetes
	// (tool-only) this is always false.
	Enabled bool `json:"enabled,omitempty"`

	// WriteMode is the binding's current write mode.
	WriteMode string `json:"writeMode,omitempty"`

	// Server is the API server of the pinned context, in the add-on's
	// normalized form (https, lower-case host, default port omitted).
	Server string `json:"server,omitempty"`

	// Context is the kubeconfig context the binding pins.
	Context string `json:"context,omitempty"`

	// CredentialHash is the SHA-256 of the kubeconfig as last applied. It
	// detects kubeconfig rotation without ever storing the kubeconfig.
	CredentialHash string `json:"credentialHash,omitempty"`

	// LastTestTriggeredAt records the value of the localai.crossplane.io/test
	// annotation that was last acted upon.
	// +optional
	LastTestTriggeredAt string `json:"lastTestTriggeredAt,omitempty"`

	// LastTestResult summarizes the outcome of the last connector test
	// triggered by the annotation ("ok" or the error). Empty when never tested.
	// +optional
	LastTestResult string `json:"lastTestResult,omitempty"`
}

type KubernetesConnectionSpec struct {
	xpv1.ManagedResourceSpec `json:",inline"`
	ForProvider              KubernetesConnectionParameters `json:"forProvider"`
}

type KubernetesConnectionStatus struct {
	xpv1.ManagedResourceStatus `json:",inline"`
	AtProvider                 KubernetesConnectionObservation `json:"atProvider,omitempty"`
}

// A KubernetesConnection manages a LocalAI Kubernetes add-on connector
// binding as a managed resource: one cluster context, held as a sealed
// kubeconfig, that saved agents use through their connection sets.
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,categories={crossplane,managed,localai},shortName=kc
// +kubebuilder:printcolumn:name="BINDING",type=string,JSONPath=".spec.forProvider.name"
// +kubebuilder:printcolumn:name="SERVER",type=string,JSONPath=".status.atProvider.server"
// +kubebuilder:printcolumn:name="WRITE",type=string,JSONPath=".status.atProvider.writeMode"
// +kubebuilder:printcolumn:name="READY",type=string,JSONPath=".status.conditions[?(@.type=='Ready')].status"
// +kubebuilder:printcolumn:name="SYNCED",type=string,JSONPath=".status.conditions[?(@.type=='Synced')].status"
// +kubebuilder:printcolumn:name="AGE",type=date,JSONPath=".metadata.creationTimestamp"
type KubernetesConnection struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              KubernetesConnectionSpec   `json:"spec"`
	Status            KubernetesConnectionStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type KubernetesConnectionList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []KubernetesConnection `json:"items"`
}

// GetItems returns the KubernetesConnections as managed resources.
func (l *KubernetesConnectionList) GetItems() []resource.Managed {
	out := make([]resource.Managed, 0, len(l.Items))
	for i := range l.Items {
		out = append(out, &l.Items[i])
	}
	return out
}
