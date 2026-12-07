package v1beta1

import (
	"reflect"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

const (
	Group   = "mailconnection.localai.m.crossplane.io"
	Version = "v1beta1"
)

var (
	SchemeGroupVersion = schema.GroupVersion{Group: Group, Version: Version}
	SchemeBuilder      = runtime.NewSchemeBuilder(addKnownTypes)
	AddToScheme        = SchemeBuilder.AddToScheme
)

var (
	MailConnectionKind             = reflect.TypeOf(MailConnection{}).Name()
	MailConnectionGroupKind        = schema.GroupKind{Group: Group, Kind: MailConnectionKind}.String()
	MailConnectionKindAPIVersion   = MailConnectionKind + "." + SchemeGroupVersion.String()
	MailConnectionGroupVersionKind = SchemeGroupVersion.WithKind(MailConnectionKind)
)

func addKnownTypes(s *runtime.Scheme) error {
	s.AddKnownTypes(SchemeGroupVersion,
		&MailConnection{},
		&MailConnectionList{},
	)
	metav1.AddToGroupVersion(s, SchemeGroupVersion)
	return nil
}
