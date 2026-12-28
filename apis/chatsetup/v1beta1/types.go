package v1beta1

import (
	"github.com/crossplane/crossplane-runtime/v2/pkg/resource"
	xpv1 "github.com/crossplane/crossplane/apis/v2/core/v2"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ChatSetupTools are the tool switches a setup carries. Each list names tools
// switched off (or, for builtinsOn, on) for chats started from the setup.
type ChatSetupTools struct {
	// SkillsOff are skill ids switched off, qualified as LocalAI names them
	// (e.g. "shared:pr-review", "personal:notes").
	// +optional
	// +kubebuilder:validation:MaxItems=200
	SkillsOff []string `json:"skillsOff,omitempty"`

	// MCPOff are MCP servers and connectors switched off. A connector is
	// "connector:<id>", any other entry is a model-level server name.
	// +optional
	// +kubebuilder:validation:MaxItems=200
	MCPOff []string `json:"mcpOff,omitempty"`

	// AddonsOff are add-on ids switched off (e.g. "mail", "kubernetes").
	// +optional
	// +kubebuilder:validation:MaxItems=200
	AddonsOff []string `json:"addonsOff,omitempty"`

	// BuiltinsOff are LocalAI built-in tool groups switched off.
	// +optional
	// +kubebuilder:validation:MaxItems=200
	BuiltinsOff []string `json:"builtinsOff,omitempty"`

	// BuiltinsOn are LocalAI built-in tool groups switched on.
	// +optional
	// +kubebuilder:validation:MaxItems=200
	BuiltinsOn []string `json:"builtinsOn,omitempty"`

	// SkillsOffAll switches off every non-builtin skill available to the
	// owner, except the ones named in SkillsOn. The list is expanded from
	// LocalAI's live skill library at reconcile time, so a newly installed
	// skill is switched off without a fixture change. Built-in skills are
	// never touched.
	// +optional
	SkillsOffAll bool `json:"skillsOffAll,omitempty"`

	// SkillsOn are exceptions to SkillsOffAll: skills kept on. An entry
	// matches a skill's qualified id (e.g. "shared:pr-review") or its plain
	// name (the name matches every layer with that name). It has no effect
	// when SkillsOffAll is false.
	// +optional
	// +kubebuilder:validation:MaxItems=200
	SkillsOn []string `json:"skillsOn,omitempty"`

	// MCPOffAll switches off every MCP connector of the owner, except the
	// ones named in MCPOn. Model-level MCP servers are not touched.
	// +optional
	MCPOffAll bool `json:"mcpOffAll,omitempty"`

	// MCPOn are exceptions to MCPOffAll: connectors kept on. An entry
	// matches a connector's id, its "connector:<id>" form or its name. It has
	// no effect when MCPOffAll is false.
	// +optional
	// +kubebuilder:validation:MaxItems=200
	MCPOn []string `json:"mcpOn,omitempty"`
}

// ChatSetupParameters are the desired state of one named setup in a user's
// LocalAI new-chat setups file (LocalAI/setups.json).
type ChatSetupParameters struct {
	// Owner is the LocalAI user id whose setups file is managed. It is sent as
	// ?user_id= on every call; LocalAI accepts that from an administrator, so
	// the provider's API key identity must be an administrator to manage
	// another user's file. Empty manages the provider's own user.
	// +optional
	Owner string `json:"owner,omitempty"`

	// ID is the setup's id in the file: lower-case letters, digits and dashes,
	// at most 40 characters.
	// +kubebuilder:default=default
	// +kubebuilder:validation:Pattern=`^[a-z0-9-]+$`
	// +kubebuilder:validation:MaxLength=40
	// +kubebuilder:validation:Required
	ID string `json:"id"`

	// Name is the setup's display name, 1-60 characters.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=60
	// +kubebuilder:validation:Required
	Name string `json:"name"`

	// Default makes this setup the one a new chat of the owner starts with.
	// When false, the setup is removed from the file's default if it was there.
	// +optional
	Default bool `json:"default,omitempty"`

	// Model is the model id the setup preselects, if any.
	// +optional
	Model string `json:"model,omitempty"`

	// Effort is the reasoning effort. An empty string leaves it to the model.
	// +optional
	// +kubebuilder:validation:Enum="";none;minimal;low;medium;high
	Effort string `json:"effort,omitempty"`

	// Tools are the switches the setup carries. Absent means no switches.
	// +optional
	Tools *ChatSetupTools `json:"tools,omitempty"`
}

// ChatSetupObservation is the state LocalAI reports for the managed setup.
type ChatSetupObservation struct {
	// Owner is the user id the resource acts for (empty for the API key's own
	// user).
	Owner string `json:"owner,omitempty"`
	// ID is the setup id the resource manages.
	ID string `json:"id,omitempty"`
	// DefaultID is the setup id the file currently marks as default.
	DefaultID string `json:"defaultId,omitempty"`
	// Version is the version of setups.json last observed.
	Version int64 `json:"version,omitempty"`
}

type ChatSetupSpec struct {
	xpv1.ManagedResourceSpec `json:",inline"`
	ForProvider              ChatSetupParameters `json:"forProvider"`
}

type ChatSetupStatus struct {
	xpv1.ManagedResourceStatus `json:",inline"`
	AtProvider                 ChatSetupObservation `json:"atProvider,omitempty"`
}

// A ChatSetup manages one named setup in a user's LocalAI new-chat setups
// file. The other setups in the file are left untouched.
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,categories={crossplane,managed,localai}
// +kubebuilder:printcolumn:name="READY",type="string",JSONPath=".status.conditions[?(@.type=='Ready')].status"
// +kubebuilder:printcolumn:name="SYNCED",type="string",JSONPath=".status.conditions[?(@.type=='Synced')].status"
// +kubebuilder:printcolumn:name="AGE",type="date",JSONPath=".metadata.creationTimestamp"
type ChatSetup struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              ChatSetupSpec   `json:"spec"`
	Status            ChatSetupStatus `json:"status,omitempty"`
}

// ChatSetupList contains a list of ChatSetup.
// +kubebuilder:object:root=true
type ChatSetupList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ChatSetup `json:"items"`
}

// GetItems returns the ChatSetup resources in the list.
func (l *ChatSetupList) GetItems() []resource.Managed {
	out := make([]resource.Managed, 0, len(l.Items))
	for i := range l.Items {
		out = append(out, &l.Items[i])
	}
	return out
}
