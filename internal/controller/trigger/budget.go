package trigger

import (
	"context"
	"net/http"
	"net/url"

	"github.com/pkg/errors"

	laiclient "github.com/rossigee/localai-client/client"
	triggerv1beta1 "github.com/rossigee/provider-localai/apis/trigger/v1beta1"
	"github.com/rossigee/provider-localai/internal/toolbudget"
)

// The provider-managed budget source chat is an ordinary LocalAI chat that
// exists only to carry a trigger's tool switches; a no-agent run copies its
// skills/MCP/add-on switches from the chat named by source_chat_id. Keeping
// that chat provider-owned and self-healing is what stops a run from
// inheriting the owner's whole tool library when a hand-made source chat is
// deleted or drifts.

const (
	chatsPath         = "/api/chats"
	chatSkillsPath    = "/api/chats/skills"
	budgetTitlePrefix = "trigger-tool-budget:"
)

// budgetChatTitle is the deterministic title of a trigger's managed source
// chat. It lets the controller tell its own budget chat apart from any other
// chat the trigger might point at, and makes the chat recognisable in the UI.
func budgetChatTitle(cr *triggerv1beta1.Trigger) string {
	return budgetTitlePrefix + cr.GetNamespace() + "/" + cr.GetName()
}

// chatRecord is the fields the controller reads back for a chat.
type chatRecord struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// chatSwitchSkill is one skill in a chat's tool view.
type chatSwitchSkill struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Layer   string `json:"layer"`
	Enabled bool   `json:"enabled"`
}

type chatSkillsView struct {
	Skills []chatSwitchSkill `json:"skills"`
}

// chatToolConnector and chatToolAddon are the per-chat switch views returned
// by GET /api/chats/{id}/tools. Off means the switch is disabled.
type chatToolConnector struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Off  bool   `json:"off"`
}

type chatToolAddon struct {
	ID  string `json:"id"`
	Off bool   `json:"off"`
}

type chatToolsView struct {
	Connectors []chatToolConnector `json:"connectors"`
	Addons     []chatToolAddon     `json:"addons"`
}

// expandBudget resolves the trigger's ToolBudget policy against the owner's
// live tool library, exactly as ChatSetup does.
func (e *external) expandBudget(ctx context.Context, owner string, b *triggerv1beta1.ToolBudget) (*toolbudget.Resolved, error) {
	if b == nil {
		return nil, nil
	}
	return toolbudget.Expand(ctx, e.budgetDoer(owner), owner, &toolbudget.Policy{
		SkillsOff:    b.SkillsOff,
		MCPOff:       b.MCPOff,
		AddonsOff:    b.AddonsOff,
		SkillsOffAll: b.SkillsOffAll,
		SkillsOn:     b.SkillsOn,
		MCPOffAll:    b.MCPOffAll,
		MCPOn:        b.MCPOn,
	})
}

// budgetDoer adapts the controller's do to the shared toolbudget Doer. The
// trigger do() has no If-Match parameter, so it maps straight across.
func (e *external) budgetDoer(owner string) toolbudget.Doer {
	return func(ctx context.Context, method, path string, out any) error {
		return e.do(ctx, method, path, nil, out)
	}
}

// ensureBudgetChat returns the id of the trigger's managed source chat,
// creating it when missing and (re)applying the budget switches either way.
// currentSourceID is the trigger's existing source_chat_id, if any: it is
// reused only when it still points at this trigger's budget chat, so a
// hand-set or stale id is replaced rather than adopted.
func (e *external) ensureBudgetChat(ctx context.Context, cr *triggerv1beta1.Trigger, currentSourceID string) (string, error) {
	owner := cr.Spec.ForProvider.Owner
	resolved, err := e.expandBudget(ctx, owner, cr.Spec.ForProvider.ToolBudget)
	if err != nil {
		return "", err
	}
	if resolved == nil {
		return "", errors.New("toolBudget is required to manage a budget chat")
	}
	title := budgetChatTitle(cr)

	chatID := ""
	if currentSourceID != "" {
		rec, err := e.getChat(ctx, owner, currentSourceID)
		if err == nil && rec.Title == title {
			chatID = currentSourceID
		} else if err != nil && !laiclient.IsNotFound(err) {
			return "", errors.Wrap(err, "cannot read the trigger's current source chat")
		}
	}
	if chatID == "" {
		chatID, err = e.createBudgetChat(ctx, owner, title, cr.Spec.ForProvider.Model)
		if err != nil {
			return "", err
		}
	}
	if err := e.applyBudgetSwitches(ctx, owner, chatID, resolved); err != nil {
		return "", err
	}
	return chatID, nil
}

// budgetChatInSync reports whether the trigger's source chat already is its
// managed budget chat carrying the expanded switches. Observe uses it for
// drift: a deleted, adopted, or drifted chat makes the resource not up to
// date so Update repairs it.
func (e *external) budgetChatInSync(ctx context.Context, cr *triggerv1beta1.Trigger, t *triggerState) (bool, error) {
	if cr.Spec.ForProvider.ToolBudget == nil {
		return true, nil
	}
	owner := cr.Spec.ForProvider.Owner
	if t.SourceChatID == "" {
		return false, nil
	}
	rec, err := e.getChat(ctx, owner, t.SourceChatID)
	if err != nil {
		if laiclient.IsNotFound(err) {
			return false, nil
		}
		return false, errors.Wrap(err, "cannot read the budget source chat")
	}
	if rec.Title != budgetChatTitle(cr) {
		return false, nil
	}
	resolved, err := e.expandBudget(ctx, owner, cr.Spec.ForProvider.ToolBudget)
	if err != nil {
		return false, err
	}
	return e.budgetSwitchesMatch(ctx, owner, t.SourceChatID, resolved)
}

// createBudgetChat creates the managed source chat and returns its id. The
// chat only carries switches, so its model is the trigger's (or empty); the
// run uses the trigger's own model or agent regardless.
func (e *external) createBudgetChat(ctx context.Context, owner, title, model string) (string, error) {
	body := map[string]any{"title": title}
	if model != "" {
		body["model"] = model
	}
	var rec chatRecord
	if err := e.do(ctx, http.MethodPost, withOwner(chatsPath, owner), body, &rec); err != nil {
		return "", errors.Wrap(err, "cannot create the budget source chat")
	}
	if rec.ID == "" {
		return "", errors.New("LocalAI did not return an id for the budget source chat")
	}
	return rec.ID, nil
}

// getChat reads a chat's record (id and title).
func (e *external) getChat(ctx context.Context, owner, id string) (*chatRecord, error) {
	var rec chatRecord
	path := withOwner(chatsPath+"/"+url.PathEscape(id), owner)
	if err := e.do(ctx, http.MethodGet, path, nil, &rec); err != nil {
		return nil, err
	}
	return &rec, nil
}

// applyBudgetSwitches replaces the chat's skills/MCP/add-on off-lists.
func (e *external) applyBudgetSwitches(ctx context.Context, owner, chatID string, r *toolbudget.Resolved) error {
	ownerChat := withOwner(chatsPath+"/"+url.PathEscape(chatID), owner)
	if len(r.SkillsOff) > 0 {
		if err := e.do(ctx, http.MethodPut, ownerChat+"/skills", map[string]any{"off": r.SkillsOff}, nil); err != nil {
			return errors.Wrap(err, "cannot set budget skill switches")
		}
	}
	if len(r.MCPOff) > 0 {
		if err := e.do(ctx, http.MethodPut, ownerChat+"/mcp", map[string]any{"off": r.MCPOff}, nil); err != nil {
			return errors.Wrap(err, "cannot set budget MCP switches")
		}
	}
	if len(r.AddonsOff) > 0 {
		if err := e.do(ctx, http.MethodPut, ownerChat+"/addons", map[string]any{"off": r.AddonsOff}, nil); err != nil {
			return errors.Wrap(err, "cannot set budget add-on switches")
		}
	}
	return nil
}

// budgetSwitchesMatch reports whether every tool the budget switches off is
// actually off in the chat. A newly installed skill that is on by default is
// therefore drift until the next apply, which is what keeps the budget
// current as the library grows.
func (e *external) budgetSwitchesMatch(ctx context.Context, owner, chatID string, r *toolbudget.Resolved) (bool, error) {
	ownerChat := withOwner(chatsPath+"/"+url.PathEscape(chatID), owner)

	if len(r.SkillsOff) > 0 {
		var view chatSkillsView
		path := withOwner(chatSkillsPath+"?chat="+url.QueryEscape(chatID), owner)
		if err := e.do(ctx, http.MethodGet, path, nil, &view); err != nil {
			return false, errors.Wrap(err, "cannot read budget chat skills")
		}
		off := map[string]bool{}
		for _, s := range r.SkillsOff {
			off[s] = true
		}
		for _, s := range view.Skills {
			if off[s.ID] && s.Enabled {
				return false, nil
			}
		}
	}

	var tools chatToolsView
	if err := e.do(ctx, http.MethodGet, ownerChat+"/tools", nil, &tools); err != nil {
		return false, errors.Wrap(err, "cannot read budget chat tools")
	}
	if len(r.MCPOff) > 0 {
		off := map[string]bool{}
		for _, c := range r.MCPOff {
			off[c] = true
		}
		for _, c := range tools.Connectors {
			if off["connector:"+c.ID] && !c.Off {
				return false, nil
			}
		}
	}
	if len(r.AddonsOff) > 0 {
		off := map[string]bool{}
		for _, a := range r.AddonsOff {
			off[a] = true
		}
		for _, a := range tools.Addons {
			if off[a.ID] && !a.Off {
				return false, nil
			}
		}
	}
	return true, nil
}

// deleteBudgetChat removes the managed source chat. A chat that is already
// gone is not an error.
func (e *external) deleteBudgetChat(ctx context.Context, owner, chatID string) error {
	if chatID == "" {
		return nil
	}
	err := e.do(ctx, http.MethodDelete, withOwner(chatsPath+"/"+url.PathEscape(chatID), owner), nil, nil)
	if err != nil && !laiclient.IsNotFound(err) {
		return errors.Wrap(err, "cannot delete the budget source chat")
	}
	return nil
}
