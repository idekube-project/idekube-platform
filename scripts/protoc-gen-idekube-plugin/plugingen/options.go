package plugingen

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/dynamicpb"
)

const (
	optionPrefix             = "idekube.plugin.core.v1."
	optionExtensionPoint     = optionPrefix + "extension_point"
	optionIdempotentRead     = optionPrefix + "idempotent_read"
	optionDefaultDeadline    = optionPrefix + "default_deadline"
	optionLongLivedStream    = optionPrefix + "long_lived_stream"
	optionIdleTimeout        = optionPrefix + "idle_timeout"
	optionKeepaliveInterval  = optionPrefix + "keepalive_interval"
	serviceOptionsMessage    = "google.protobuf.ServiceOptions"
	methodOptionsMessage     = "google.protobuf.MethodOptions"
	cardinalityOne           = 1
	cardinalityMany          = 2
	pluginInfoServiceName    = "idekube.plugin.core.v1.PluginInfo"
	interfaceVersionPattern  = `^[0-9]+\.[0-9]+$`
	extensionPointNameFormat = `^[a-z][a-z0-9]*(\.[a-z][a-z0-9]*)*\.(v[0-9]+)$`
	pluginPackageFormat      = `^idekube\.plugin\.[a-z][a-z0-9_]*\.(v[0-9]+)$`
)

type methodClass string

const (
	classUnary           methodClass = "MethodUnary"
	classBoundedStream   methodClass = "MethodBoundedStream"
	classLongLivedStream methodClass = "MethodLongLivedStream"
)

type pointSpec struct {
	name              string
	cardinality       int32
	defaultTimeout    time.Duration
	interfaceVersions []string
}

type methodPolicy struct {
	method            *protogen.Method
	class             methodClass
	idempotentRead    bool
	defaultDeadline   time.Duration
	idleTimeout       time.Duration
	keepaliveInterval time.Duration
}

type servicePolicy struct {
	service *protogen.Service
	point   pointSpec
	methods []methodPolicy
}

// optionReader decodes the plugin options from the descriptors in the request, so the generator does not depend on
// Go code generated from the very protos it runs on.
type optionReader struct {
	types      *protoregistry.Types
	containers map[protoreflect.FullName]protoreflect.MessageDescriptor
	extensions map[protoreflect.FullName]protoreflect.ExtensionTypeDescriptor
}

func newOptionReader(files []*protogen.File) (*optionReader, error) {
	r := &optionReader{
		types:      new(protoregistry.Types),
		containers: map[protoreflect.FullName]protoreflect.MessageDescriptor{},
		extensions: map[protoreflect.FullName]protoreflect.ExtensionTypeDescriptor{},
	}
	for _, file := range files {
		if err := r.addExtensions(file.Desc.Extensions()); err != nil {
			return nil, err
		}
		messages := file.Desc.Messages()
		for i := range messages.Len() {
			if name := messages.Get(i).FullName(); name == serviceOptionsMessage || name == methodOptionsMessage {
				r.containers[name] = messages.Get(i)
			}
		}
	}
	return r, nil
}

func (r *optionReader) addExtensions(extensions protoreflect.ExtensionDescriptors) error {
	for i := range extensions.Len() {
		xd := extensions.Get(i)
		if !strings.HasPrefix(string(xd.FullName()), optionPrefix) {
			continue
		}
		xt := dynamicpb.NewExtensionType(xd)
		if err := r.types.RegisterExtension(xt); err != nil {
			return fmt.Errorf("register option %s: %w", xd.FullName(), err)
		}
		r.extensions[xd.FullName()] = xt.TypeDescriptor()
	}
	return nil
}

// decode re-reads options with the plugin extensions resolved; nil means the request defines none of them.
func (r *optionReader) decode(options proto.Message, container protoreflect.FullName) (protoreflect.Message, error) {
	descriptor := r.containers[container]
	if descriptor == nil || len(r.extensions) == 0 {
		return nil, nil
	}
	raw, err := proto.Marshal(options)
	if err != nil {
		return nil, fmt.Errorf("encode %s: %w", container, err)
	}
	message := dynamicpb.NewMessage(descriptor)
	if err := (proto.UnmarshalOptions{Resolver: r.types}).Unmarshal(raw, message); err != nil {
		return nil, fmt.Errorf("decode %s: %w", container, err)
	}
	return message, nil
}

func (r *optionReader) get(options protoreflect.Message, name protoreflect.FullName) (protoreflect.Value, bool) {
	xd, ok := r.extensions[name]
	if options == nil || !ok || !options.Has(xd) {
		return protoreflect.Value{}, false
	}
	return options.Get(xd), true
}

func (r *optionReader) servicePolicy(service *protogen.Service) (servicePolicy, error) {
	policy := servicePolicy{service: service}
	options, err := r.decode(service.Desc.Options(), serviceOptionsMessage)
	if err != nil {
		return policy, fmt.Errorf("service %s: %w", service.Desc.FullName(), err)
	}
	var problems []error
	value, ok := r.get(options, optionExtensionPoint)
	if !ok {
		problems = append(problems, fmt.Errorf("service %s: missing option (%s); every idekube.plugin.*.v1 service except %s declares its extension point name, cardinality, default_timeout, and interface_versions",
			service.Desc.FullName(), optionExtensionPoint, pluginInfoServiceName))
	} else {
		policy.point, err = readPointSpec(service, value.Message())
		problems = append(problems, err)
	}
	for _, method := range service.Methods {
		mp, err := r.methodPolicy(method)
		problems = append(problems, err)
		policy.methods = append(policy.methods, mp)
	}
	return policy, errors.Join(problems...)
}

func readPointSpec(service *protogen.Service, spec protoreflect.Message) (pointSpec, error) {
	fields := spec.Descriptor().Fields()
	point := pointSpec{
		name:        spec.Get(fields.ByName("name")).String(),
		cardinality: int32(spec.Get(fields.ByName("cardinality")).Enum()),
	}
	where := fmt.Sprintf("service %s: option (%s)", service.Desc.FullName(), optionExtensionPoint)
	var problems []error
	nameMatch := regexp.MustCompile(extensionPointNameFormat).FindStringSubmatch(point.name)
	packageMatch := regexp.MustCompile(pluginPackageFormat).FindStringSubmatch(string(service.Desc.ParentFile().Package()))
	switch {
	case nameMatch == nil:
		problems = append(problems, fmt.Errorf("%s: name %q is not of the form <point>.<kind>.v<N>", where, point.name))
	case packageMatch != nil && nameMatch[2] != packageMatch[1]:
		problems = append(problems, fmt.Errorf("%s: name %q has a different version than package %s", where, point.name, service.Desc.ParentFile().Package()))
	}
	if point.cardinality != cardinalityOne && point.cardinality != cardinalityMany {
		problems = append(problems, fmt.Errorf("%s: cardinality must be ONE or MANY", where))
	}
	timeout, set, err := durationField(spec, "default_timeout")
	switch {
	case err != nil:
		problems = append(problems, fmt.Errorf("%s: default_timeout: %w", where, err))
	case !set:
		problems = append(problems, fmt.Errorf("%s: default_timeout is required", where))
	}
	point.defaultTimeout = timeout
	versions := spec.Get(fields.ByName("interface_versions")).List()
	versionPattern := regexp.MustCompile(interfaceVersionPattern)
	for i := range versions.Len() {
		version := versions.Get(i).String()
		if !versionPattern.MatchString(version) {
			problems = append(problems, fmt.Errorf("%s: interface version %q is not <major>.<minor>", where, version))
		}
		point.interfaceVersions = append(point.interfaceVersions, version)
	}
	if len(point.interfaceVersions) == 0 {
		problems = append(problems, fmt.Errorf("%s: interface_versions is required", where))
	}
	return point, errors.Join(problems...)
}

func (r *optionReader) methodPolicy(method *protogen.Method) (methodPolicy, error) {
	policy := methodPolicy{method: method}
	where := "method " + string(method.Desc.FullName())
	options, err := r.decode(method.Desc.Options(), methodOptionsMessage)
	if err != nil {
		return policy, fmt.Errorf("%s: %w", where, err)
	}
	var problems []error
	duration := func(name protoreflect.FullName) time.Duration {
		value, ok := r.get(options, name)
		if !ok {
			return 0
		}
		d, err := durationValue(value.Message())
		if err != nil {
			problems = append(problems, fmt.Errorf("%s: option (%s): %w", where, name, err))
		}
		return d
	}
	flag := func(name protoreflect.FullName) bool {
		value, ok := r.get(options, name)
		return ok && value.Bool()
	}
	policy.idempotentRead = flag(optionIdempotentRead)
	longLived := flag(optionLongLivedStream)
	policy.defaultDeadline = duration(optionDefaultDeadline)
	policy.idleTimeout = duration(optionIdleTimeout)
	policy.keepaliveInterval = duration(optionKeepaliveInterval)

	streaming := method.Desc.IsStreamingClient() || method.Desc.IsStreamingServer()
	switch {
	case longLived:
		policy.class = classLongLivedStream
	case streaming:
		policy.class = classBoundedStream
	default:
		policy.class = classUnary
	}
	if policy.idempotentRead && streaming {
		problems = append(problems, fmt.Errorf("%s: (%s) applies to unary methods only", where, optionIdempotentRead))
	}
	if !longLived {
		if policy.idleTimeout > 0 || policy.keepaliveInterval > 0 {
			problems = append(problems, fmt.Errorf("%s: (%s) and (%s) apply to long_lived_stream methods only", where, optionIdleTimeout, optionKeepaliveInterval))
		}
		return policy, errors.Join(problems...)
	}
	if !method.Desc.IsStreamingServer() {
		problems = append(problems, fmt.Errorf("%s: (%s) needs a server or bidirectional stream", where, optionLongLivedStream))
	}
	if policy.defaultDeadline > 0 {
		problems = append(problems, fmt.Errorf("%s: a long_lived_stream has no overall deadline; remove (%s)", where, optionDefaultDeadline))
	}
	switch {
	case policy.keepaliveInterval <= 0:
		problems = append(problems, fmt.Errorf("%s: long_lived_stream = true requires a positive (%s) at which the implementation sends keepalive messages", where, optionKeepaliveInterval))
	case policy.idleTimeout > 0 && policy.idleTimeout%policy.keepaliveInterval != 0:
		problems = append(problems, fmt.Errorf("%s: (%s) %s is not an integer multiple of (%s) %s", where, optionIdleTimeout, policy.idleTimeout, optionKeepaliveInterval, policy.keepaliveInterval))
	}
	return policy, errors.Join(problems...)
}

func durationField(message protoreflect.Message, field protoreflect.Name) (time.Duration, bool, error) {
	fd := message.Descriptor().Fields().ByName(field)
	if fd == nil || !message.Has(fd) {
		return 0, false, nil
	}
	d, err := durationValue(message.Get(fd).Message())
	return d, true, err
}

func durationValue(message protoreflect.Message) (time.Duration, error) {
	fields := message.Descriptor().Fields()
	seconds := message.Get(fields.ByName("seconds")).Int()
	nanos := message.Get(fields.ByName("nanos")).Int()
	if seconds < 0 || nanos < 0 || nanos >= int64(time.Second) || (seconds == 0 && nanos == 0) {
		return 0, fmt.Errorf("duration %ds %dns is not positive", seconds, nanos)
	}
	if seconds > int64((1<<63-1)/time.Second)-1 {
		return 0, fmt.Errorf("duration %ds is too long", seconds)
	}
	return time.Duration(seconds)*time.Second + time.Duration(nanos), nil
}
