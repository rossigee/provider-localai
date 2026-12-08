package v1beta1

import (
	"github.com/crossplane/crossplane-runtime/v2/pkg/resource"
	xpv1 "github.com/crossplane/crossplane/apis/v2/core/v2"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// MailEndpoint is one of the two mail servers of a binding.
type MailEndpoint struct {
	// Host is the host name of the server. Must be a DNS name or IP literal.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	Host string `json:"host"`
	// Port is the TCP port (IMAP: 143 or 993; SMTP: 465 or 587).
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65535
	Port int32 `json:"port"`
	// Security is how the connection is protected: "tls" (implicit TLS, e.g.
	// IMAP 993 / SMTP 465), "starttls" (upgrade before login, e.g. IMAP 143 /
	// SMTP 587) or "none" (cleartext; refused by the add-on unless explicitly
	// accepted there).
	// +kubebuilder:validation:Enum=tls;starttls;none
	Security string `json:"security"`
}

// MailConnectionParameters define the desired state of a LocalAI mail
// connector binding. The binding belongs to the identity behind the
// ProviderConfig's API key (the provider service account). Saved agents of
// that identity reference it by name in their connection sets
// (spec.forProvider.mcpServers-like `connections` map via the agent's
// connections field); other users cannot see or use it unless the owning
// agent is shared with them.
type MailConnectionParameters struct {
	// Name is the connection name in LocalAI, unique per owner. It is what
	// agents and people pick from the connection list.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=100
	// +kubebuilder:validation:Pattern=`^[a-z0-9][a-z0-9 ._-]*$`
	Name string `json:"name"`

	// Address is the mailbox address. It is the From: of sent mail and the
	// key the add-on holds the connection under.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=3
	Address string `json:"address"`

	// DisplayName is the display name of the sender. Defaults to empty.
	// +optional
	DisplayName string `json:"displayName,omitempty"`

	// Username is the login for both servers. Defaults to address.
	// +optional
	Username string `json:"username,omitempty"`

	// PasswordSecretRef references the key holding the password (or app
	// password) of the mailbox. The value is never logged nor reported in
	// status. The reference is resolved in the resource's own namespace
	// unless namespace is set.
	// +kubebuilder:validation:Required
	PasswordSecretRef xpv1.SecretKeySelector `json:"passwordSecretRef"`

	// IMAP is the IMAP server endpoint.
	IMAP MailEndpoint `json:"imap"`

	// SMTP is the SMTP submission endpoint.
	SMTP MailEndpoint `json:"smtp"`

	// Folders optionally limits which IMAP folders the agents may read.
	// Empty means every folder.
	// +optional
	// +kubebuilder:validation:MaxItems=20
	Folders []string `json:"folders,omitempty"`

	// DraftsFolder names the folder save-draft uses when the server does not
	// tag a folder with the SPECIAL-USE attribute \Drafts.
	// +optional
	DraftsFolder string `json:"draftsFolder,omitempty"`

	// WriteMode decides whether the mail write tools may run. "off" allows no
	// write; "propose" stores each write as a proposal the person confirms;
	// "auto" lets writes run at once. Defaults to "off".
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

	// Enabled is ignored. Mail is a tool-only LocalAI connection kind: the
	// server refuses enabled (and accept_any) with 400 "a tool-only connection
	// does not listen". The field is retained so existing manifests stay
	// valid; the controller never sends it to LocalAI.
	// +optional
	Enabled *bool `json:"enabled,omitempty"`
}

// MailConnectionObservation reflects the state LocalAI reports for the binding.
type MailConnectionObservation struct {
	// BindingID is the ID LocalAI assigned to the binding. It is also the
	// external name of this resource.
	BindingID string `json:"bindingId,omitempty"`

	// Enabled is the binding's current enabled flag. For mail (tool-only) this
	// is always false.
	Enabled bool `json:"enabled,omitempty"`

	// WriteMode is the binding's current write mode.
	WriteMode string `json:"writeMode,omitempty"`

	// CredentialHash is the SHA-256 of the sealed credential as last applied.
	// It detects password rotation without ever storing the password.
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

type MailConnectionSpec struct {
	xpv1.ManagedResourceSpec `json:",inline"`
	ForProvider              MailConnectionParameters `json:"forProvider"`
}

type MailConnectionStatus struct {
	xpv1.ManagedResourceStatus `json:",inline"`
	AtProvider                 MailConnectionObservation `json:"atProvider,omitempty"`
}

// A MailConnection manages a LocalAI Mail add-on connector binding as a
// managed resource.
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,categories={crossplane,managed,localai},shortName=mc
// +kubebuilder:printcolumn:name="BINDING",type=string,JSONPath=".spec.forProvider.name"
// +kubebuilder:printcolumn:name="WRITE",type=string,JSONPath=".status.atProvider.writeMode"
// +kubebuilder:printcolumn:name="READY",type=string,JSONPath=".status.conditions[?(@.type=='Ready')].status"
// +kubebuilder:printcolumn:name="SYNCED",type=string,JSONPath=".status.conditions[?(@.type=='Synced')].status"
// +kubebuilder:printcolumn:name="AGE",type=date,JSONPath=".metadata.creationTimestamp"
type MailConnection struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              MailConnectionSpec   `json:"spec"`
	Status            MailConnectionStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type MailConnectionList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []MailConnection `json:"items"`
}

// GetItems returns the MailConnections as managed resources.
func (l *MailConnectionList) GetItems() []resource.Managed {
	out := make([]resource.Managed, 0, len(l.Items))
	for i := range l.Items {
		out = append(out, &l.Items[i])
	}
	return out
}
