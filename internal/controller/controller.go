package controller

import (
	"github.com/crossplane/crossplane-runtime/v2/pkg/controller"
	ctrl "sigs.k8s.io/controller-runtime"

	"github.com/rossigee/provider-localai/internal/controller/agent"
	"github.com/rossigee/provider-localai/internal/controller/agenttask"
	"github.com/rossigee/provider-localai/internal/controller/backend"
	"github.com/rossigee/provider-localai/internal/controller/brandingasset"
	"github.com/rossigee/provider-localai/internal/controller/chatsetup"
	"github.com/rossigee/provider-localai/internal/controller/collection"
	"github.com/rossigee/provider-localai/internal/controller/kubernetesconnection"
	"github.com/rossigee/provider-localai/internal/controller/mailconnection"
	"github.com/rossigee/provider-localai/internal/controller/model"
	"github.com/rossigee/provider-localai/internal/controller/project"
	"github.com/rossigee/provider-localai/internal/controller/providerconfig"
	"github.com/rossigee/provider-localai/internal/controller/settings"
	"github.com/rossigee/provider-localai/internal/controller/skill"
	"github.com/rossigee/provider-localai/internal/controller/trigger"
)

// Setup sets up LocalAI provider controllers.
func Setup(mgr ctrl.Manager, o controller.Options) error {
	mgr.GetLogger().WithValues("stage", "setup").Info(">>> Setting up all LocalAI provider controllers <<<")
	if err := providerconfig.Setup(mgr); err != nil {
		return err
	}
	if err := agent.Setup(mgr, o); err != nil {
		return err
	}
	if err := skill.Setup(mgr, o); err != nil {
		return err
	}
	if err := collection.Setup(mgr, o); err != nil {
		return err
	}
	if err := project.Setup(mgr, o); err != nil {
		return err
	}
	if err := agenttask.Setup(mgr, o); err != nil {
		return err
	}
	if err := trigger.Setup(mgr, o); err != nil {
		return err
	}
	if err := backend.Setup(mgr, o); err != nil {
		return err
	}
	if err := brandingasset.Setup(mgr, o); err != nil {
		return err
	}
	if err := chatsetup.Setup(mgr, o); err != nil {
		return err
	}
	if err := model.Setup(mgr, o); err != nil {
		return err
	}
	if err := mailconnection.Setup(mgr, o); err != nil {
		return err
	}
	if err := kubernetesconnection.Setup(mgr, o); err != nil {
		return err
	}
	if err := settings.Setup(mgr, o); err != nil {
		return err
	}
	return nil
}
