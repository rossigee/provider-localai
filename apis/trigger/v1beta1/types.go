package v1beta1

import (
	"github.com/crossplane/crossplane-runtime/v2/pkg/resource"
	xpv1 "github.com/crossplane/crossplane/apis/v2/core/v2"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// TriggerParameters are the desired settings of a LocalAI chat trigger. A
// trigger runs a prompt on a schedule, through a saved agent or a model.
type TriggerParameters struct {
	// Name is the trigger's display name.
	// +kubebuilder:validation:Required
	Name string `json:"name"`

	// Prompt is the prompt the trigger runs.
	// +kubebuilder:validation:Required
	Prompt string `json:"prompt"`

	// Kind is the trigger kind. Only "schedule" is managed.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:Enum=schedule
	Kind string `json:"kind"`

	// Schedule is a LocalAI schedule expression, such as "daily 08:00".
	// +optional
	Schedule string `json:"schedule,omitempty"`

	// TimeZone is the IANA time zone the schedule is read in.
	// +optional
	TimeZone string `json:"timeZone,omitempty"`

	// DailyCap limits runs per day. Unset leaves LocalAI's default, which is
	// not compared on drift.
	// +optional
	DailyCap int `json:"dailyCap,omitempty"`

	// AgentID is the LocalAI ID of the saved agent the trigger runs as.
	// +optional
	AgentID string `json:"agentId,omitempty"`

	// Model is the LocalAI model the trigger runs on.
	// +optional
	Model string `json:"model,omitempty"`

	// SourceChatID is the LocalAI ID of the chat whose tool switches a
	// no-agent run copies (skills and add-ons; built-in groups are not
	// copied). Without it a no-agent run inherits every skill the trigger
	// owner can see. Unset leaves the field out of the write body, so an
	// existing trigger keeps the server's value on a full replace and the
	// field is not compared on drift.
	// +optional
	SourceChatID string `json:"sourceChatId,omitempty"`

	// ToolBudget declares the tool switches a no-agent run of this trigger
	// inherits. When set, the provider creates and maintains a dedicated
	// source chat carrying these switches and points SourceChatID at it, so
	// the run inherits the budget instead of every installed skill. The
	// all-off policies are expanded from the owner's live skill and connector
	// library on every reconcile, so a newly installed tool is switched off
	// without a fixture change, and a deleted or drifted source chat is
	// repaired. Setting ToolBudget supersedes SourceChatID: the provider owns
	// the source chat and overwrites any hand-set value. Leaving both unset
	// preserves the previous behaviour (the run inherits everything).
	// +optional
	ToolBudget *ToolBudget `json:"toolBudget,omitempty"`

	// Enabled, when unset, is enabled, LocalAI's default.
	// +optional
	Enabled *bool `json:"enabled,omitempty"`

	// Acts are the action classes (act.files, act.addons, act.send, act.spend)
	// a trigger run may use with nobody present. Unset leaves LocalAI's current
	// value; an explicit empty list takes all acts away. A run with no acts is
	// read only.
	// +optional
	Acts []string `json:"acts,omitempty"`

	// Owner is the LocalAI user id the trigger belongs to. Set it to the
	// person who should own the trigger's runs: the provider then acts as
	// that user (?user_id=) when it manages the trigger, and the runs and the
	// chats they start belong to that user instead of the identity behind the
	// ProviderConfig's API key. Empty keeps the previous behavior.
	// +optional
	Owner string `json:"owner,omitempty"`
}

// ToolBudget is the set of tool switches a trigger's no-agent run inherits,
// via the provider-managed source chat. It mirrors the ChatSetup tools shape:
// the explicit off lists name tools switched off, and the all-off policies
// expand from the owner's live library at reconcile time. Built-in skill
// groups are never switched off.
type ToolBudget struct {
	// SkillsOff are skill ids switched off, qualified as LocalAI names them
	// (e.g. "shared:pr-review", "personal:notes").
	// +optional
	// +kubebuilder:validation:MaxItems=200
	SkillsOff []string `json:"skillsOff,omitempty"`

	// MCPOff are MCP servers and connectors switched off. A connector is
	// "connector:<id>"; any other entry is a model-level server name.
	// +optional
	// +kubebuilder:validation:MaxItems=200
	MCPOff []string `json:"mcpOff,omitempty"`

	// AddonsOff are add-on ids switched off (e.g. "mail", "kubernetes").
	// +optional
	// +kubebuilder:validation:MaxItems=200
	AddonsOff []string `json:"addonsOff,omitempty"`

	// SkillsOffAll switches off every non-builtin skill available to the
	// trigger's owner, except the ones named in SkillsOn. The list is
	// expanded from LocalAI's live skill library at reconcile time, so a
	// newly installed skill is switched off without a fixture change.
	// Built-in skills are never touched.
	// +optional
	SkillsOffAll bool `json:"skillsOffAll,omitempty"`

	// SkillsOn are exceptions to SkillsOffAll: skills kept on. An entry
	// matches a skill's qualified id (e.g. "shared:pr-review") or its plain
	// name (the name matches every layer with that name). It has no effect
	// when SkillsOffAll is false.
	// +optional
	// +kubebuilder:validation:MaxItems=200
	SkillsOn []string `json:"skillsOn,omitempty"`

	// MCPOffAll switches off every MCP connector of the trigger's owner,
	// except the ones named in MCPOn. Model-level MCP servers are not
	// touched.
	// +optional
	MCPOffAll bool `json:"mcpOffAll,omitempty"`

	// MCPOn are exceptions to MCPOffAll: connectors kept on. An entry
	// matches a connector's id, its "connector:<id>" form or its name. It
	// has no effect when MCPOffAll is false.
	// +optional
	// +kubebuilder:validation:MaxItems=200
	MCPOn []string `json:"mcpOn,omitempty"`
}

// TriggerObservation is the state LocalAI reports for the trigger.
type TriggerObservation struct {
	// ID is the LocalAI identifier of the trigger. It is also the external name.
	ID string `json:"id,omitempty"`
	// Owner is the LocalAI user id the trigger belongs to, as set in the spec.
	Owner string `json:"owner,omitempty"`
	// SourceChatID is the source chat LocalAI reports for the trigger.
	SourceChatID string `json:"sourceChatId,omitempty"`
}

// TriggerSpec is the desired state of a Trigger.
type TriggerSpec struct {
	xpv1.ManagedResourceSpec `json:",inline"`
	ForProvider              TriggerParameters `json:"forProvider"`
}

// TriggerStatus is the observed state of a Trigger.
type TriggerStatus struct {
	xpv1.ManagedResourceStatus `json:",inline"`
	AtProvider                 TriggerObservation `json:"atProvider,omitempty"`
}

// A Trigger is a LocalAI chat trigger that runs a prompt on a schedule.
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,categories={crossplane,managed,localai}
// +kubebuilder:printcolumn:name="READY",type="string",JSONPath=".status.conditions[?(@.type=='Ready')].status"
// +kubebuilder:printcolumn:name="SYNCED",type="string",JSONPath=".status.conditions[?(@.type=='Synced')].status"
// +kubebuilder:printcolumn:name="AGE",type="date",JSONPath=".metadata.creationTimestamp"
type Trigger struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              TriggerSpec   `json:"spec"`
	Status            TriggerStatus `json:"status,omitempty"`
}

// TriggerList contains a list of Triggers.
// +kubebuilder:object:root=true
type TriggerList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Trigger `json:"items"`
}

// GetItems returns the Triggers as managed resources.
func (l *TriggerList) GetItems() []resource.Managed {
	out := make([]resource.Managed, 0, len(l.Items))
	for i := range l.Items {
		out = append(out, &l.Items[i])
	}
	return out
}
