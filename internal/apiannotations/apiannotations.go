package apiannotations

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"

	"github.com/idekube-project/idekube-platform/internal/gen/idekube"
)

const (
	platformPackage = "idekube"
	// Plugin extension-point services authenticate at the plugin transport layer instead of declaring authorization.
	pluginPackagePrefix = "idekube.plugin."
)

// Authorization is the single authorization declaration of an RPC: exactly one field is set.
type Authorization struct {
	Permission string
	Principal  idekube.Principal
}

// Permission reports ok when the option is present, even if its permission is empty.
func Permission(method protoreflect.MethodDescriptor) (permission string, ok bool) {
	options, isMethodOptions := method.Options().(*descriptorpb.MethodOptions)
	if !isMethodOptions || !proto.HasExtension(options, idekube.E_Authz) {
		return "", false
	}
	return proto.GetExtension(options, idekube.E_Authz).(*idekube.MethodAuthz).GetPermission(), true
}

func AuditAction(method protoreflect.MethodDescriptor) (action string, ok bool) {
	options, isMethodOptions := method.Options().(*descriptorpb.MethodOptions)
	if !isMethodOptions || !proto.HasExtension(options, idekube.E_Audit) {
		return "", false
	}
	return proto.GetExtension(options, idekube.E_Audit).(*idekube.MethodAudit).GetAction(), true
}

func ServicePrincipal(service protoreflect.ServiceDescriptor) (principal idekube.Principal, ok bool) {
	options, isServiceOptions := service.Options().(*descriptorpb.ServiceOptions)
	if !isServiceOptions || !proto.HasExtension(options, idekube.E_ServiceAuthz) {
		return idekube.Principal_PRINCIPAL_UNSPECIFIED, false
	}
	return proto.GetExtension(options, idekube.E_ServiceAuthz).(*idekube.ServiceAuthz).GetPrincipal(), true
}

func IsSecret(field protoreflect.FieldDescriptor) bool {
	options, isFieldOptions := field.Options().(*descriptorpb.FieldOptions)
	if !isFieldOptions || !proto.HasExtension(options, idekube.E_Secret) {
		return false
	}
	return proto.GetExtension(options, idekube.E_Secret).(bool)
}

// MethodAuthorization returns the method's own permission or its service's principal, and fails when it declares both or neither.
func MethodAuthorization(method protoreflect.MethodDescriptor) (Authorization, error) {
	service, isService := method.Parent().(protoreflect.ServiceDescriptor)
	if !isService {
		return Authorization{}, fmt.Errorf("method %s has no parent service", method.FullName())
	}
	permission, hasPermission := Permission(method)
	principal, hasPrincipal := ServicePrincipal(service)
	switch {
	case hasPermission && hasPrincipal:
		return Authorization{}, fmt.Errorf("method %s declares both (idekube.authz).permission %q and service principal %s", method.FullName(), permission, principal)
	case hasPermission:
		if permission == "" {
			return Authorization{}, fmt.Errorf("method %s declares an empty (idekube.authz).permission", method.FullName())
		}
		return Authorization{Permission: permission}, nil
	case hasPrincipal:
		if principal == idekube.Principal_PRINCIPAL_UNSPECIFIED || principal.Descriptor().Values().ByNumber(principal.Number()) == nil {
			return Authorization{}, fmt.Errorf("service %s declares an invalid (idekube.service_authz).principal %d", service.FullName(), principal.Number())
		}
		return Authorization{Principal: principal}, nil
	default:
		return Authorization{}, fmt.Errorf("method %s declares neither (idekube.authz).permission nor a (idekube.service_authz).principal on its service", method.FullName())
	}
}

// RequiresAuthorization is true for every platform service except plugin extension points.
func RequiresAuthorization(service protoreflect.ServiceDescriptor) bool {
	pkg := string(service.ParentFile().Package())
	isPlatform := pkg == platformPackage || strings.HasPrefix(pkg, platformPackage+".")
	return isPlatform && !strings.HasPrefix(pkg, pluginPackagePrefix)
}

// ValidateAuthorization joins the violations of every RPC whose service requires authorization.
func ValidateAuthorization(files *protoregistry.Files) error {
	var violations []error
	files.RangeFiles(func(file protoreflect.FileDescriptor) bool {
		services := file.Services()
		for i := range services.Len() {
			service := services.Get(i)
			if !RequiresAuthorization(service) {
				continue
			}
			methods := service.Methods()
			for j := range methods.Len() {
				if _, err := MethodAuthorization(methods.Get(j)); err != nil {
					violations = append(violations, err)
				}
			}
		}
		return true
	})
	slices.SortFunc(violations, func(a, b error) int { return strings.Compare(a.Error(), b.Error()) })
	return errors.Join(violations...)
}
