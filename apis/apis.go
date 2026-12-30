package apis

import (
	agentv1beta1 "github.com/rossigee/provider-localai/apis/agent/v1beta1"
	agenttaskv1beta1 "github.com/rossigee/provider-localai/apis/agenttask/v1beta1"
	backendv1beta1 "github.com/rossigee/provider-localai/apis/backend/v1beta1"
	brandingassetv1beta1 "github.com/rossigee/provider-localai/apis/brandingasset/v1beta1"
	chatsetupv1beta1 "github.com/rossigee/provider-localai/apis/chatsetup/v1beta1"
	collectionv1beta1 "github.com/rossigee/provider-localai/apis/collection/v1beta1"
	kubernetesconnectionv1beta1 "github.com/rossigee/provider-localai/apis/kubernetesconnection/v1beta1"
	mailconnectionv1beta1 "github.com/rossigee/provider-localai/apis/mailconnection/v1beta1"
	modelv1beta1 "github.com/rossigee/provider-localai/apis/model/v1beta1"
	projectv1beta1 "github.com/rossigee/provider-localai/apis/project/v1beta1"
	settingsv1beta1 "github.com/rossigee/provider-localai/apis/settings/v1beta1"
	skillv1beta1 "github.com/rossigee/provider-localai/apis/skill/v1beta1"
	triggerv1beta1 "github.com/rossigee/provider-localai/apis/trigger/v1beta1"
	v1beta1 "github.com/rossigee/provider-localai/apis/v1beta1"
	"k8s.io/apimachinery/pkg/runtime"
)

func init() {
	AddToSchemes = append(AddToSchemes,
		agentv1beta1.AddToScheme,
		backendv1beta1.AddToScheme,
		brandingassetv1beta1.AddToScheme,
		chatsetupv1beta1.AddToScheme,
		agenttaskv1beta1.AddToScheme,
		collectionv1beta1.AddToScheme,
		projectv1beta1.AddToScheme,
		skillv1beta1.AddToScheme,
		modelv1beta1.AddToScheme,
		kubernetesconnectionv1beta1.AddToScheme,
		mailconnectionv1beta1.AddToScheme,
		settingsv1beta1.AddToScheme,
		triggerv1beta1.AddToScheme,
		v1beta1.AddToScheme,
	)
}

var AddToSchemes runtime.SchemeBuilder

func AddToScheme(s *runtime.Scheme) error {
	return AddToSchemes.AddToScheme(s)
}
