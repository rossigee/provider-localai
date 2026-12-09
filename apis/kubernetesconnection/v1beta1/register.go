package v1beta1

import (
	"reflect"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

const (
	Group   = "kubernetesconnection.localai.m.crossplane.io"
	Version = "v1beta1"
)

var (
	SchemeGroupVersion = schema.GroupVersion{Group: Group, Version: Version}
	SchemeBuilder      = runtime.NewSchemeBuilder(addKnownTypes)
	AddToScheme        = SchemeBuilder.AddToScheme
)

var (
	KubernetesConnectionKind             = reflect.TypeOf(KubernetesConnection{}).Name()
	KubernetesConnectionGroupKind        = schema.GroupKind{Group: Group, Kind: KubernetesConnectionKind}.String()
	KubernetesConnectionKindAPIVersion   = KubernetesConnectionKind + "." + SchemeGroupVersion.String()
	KubernetesConnectionGroupVersionKind = SchemeGroupVersion.WithKind(KubernetesConnectionKind)
)

func addKnownTypes(s *runtime.Scheme) error {
	s.AddKnownTypes(SchemeGroupVersion,
		&KubernetesConnection{},
		&KubernetesConnectionList{},
	)
	metav1.AddToGroupVersion(s, SchemeGroupVersion)
	return nil
}
