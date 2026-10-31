package main

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/apipb"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/sourcecontextpb"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
	"google.golang.org/protobuf/types/known/typepb"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

const (
	gapUndefined   = "undefined"
	gapUnqualified = "unqualified"
	gapPlaceholder = "placeholder"
	gapDuplicate   = "duplicate"
)

func isGapKind(kind string) bool {
	return kind == gapUndefined || kind == gapUnqualified || kind == gapPlaceholder || kind == gapDuplicate
}

// A gap is one violation of the criterion, keyed by kind, the package where it occurs, and the name as written; it
// may occur at several sites.
type gap struct {
	kind   string
	pkg    string
	name   string
	module string
	detail string
	sites  []site
	frame  bool
}

type site struct {
	file  string
	line  int
	text  string
	frame bool
}

func (g *gap) key() string { return g.kind + " " + g.pkg + " " + g.name }

// knownTypes holds the full names of every message and enum defined in the proto blocks, in the proto/ tree, and in
// the well-known google.protobuf files, plus every service name for diagnostics.
type knownTypes struct {
	types    map[string]bool
	services map[string]bool
}

func newKnownTypes(doc *document, tree *protoregistry.Files) *knownTypes {
	known := &knownTypes{types: map[string]bool{}, services: map[string]bool{}}
	for name, def := range doc.definitions {
		if def.kind == kindService {
			known.services[name] = true
		} else {
			known.types[name] = true
		}
	}
	tree.RangeFiles(func(file protoreflect.FileDescriptor) bool {
		known.addFile(file)
		return true
	})
	for _, file := range wellKnownFiles() {
		known.addFile(file)
	}
	return known
}

func wellKnownFiles() []protoreflect.FileDescriptor {
	return []protoreflect.FileDescriptor{
		anypb.File_google_protobuf_any_proto,
		apipb.File_google_protobuf_api_proto,
		descriptorpb.File_google_protobuf_descriptor_proto,
		durationpb.File_google_protobuf_duration_proto,
		emptypb.File_google_protobuf_empty_proto,
		fieldmaskpb.File_google_protobuf_field_mask_proto,
		sourcecontextpb.File_google_protobuf_source_context_proto,
		structpb.File_google_protobuf_struct_proto,
		timestamppb.File_google_protobuf_timestamp_proto,
		typepb.File_google_protobuf_type_proto,
		wrapperspb.File_google_protobuf_wrappers_proto,
	}
}

func (k *knownTypes) addFile(file protoreflect.FileDescriptor) {
	var addMessages func(protoreflect.MessageDescriptors)
	addEnums := func(enums protoreflect.EnumDescriptors) {
		for i := range enums.Len() {
			k.types[string(enums.Get(i).FullName())] = true
		}
	}
	addMessages = func(messages protoreflect.MessageDescriptors) {
		for i := range messages.Len() {
			message := messages.Get(i)
			k.types[string(message.FullName())] = true
			addEnums(message.Enums())
			addMessages(message.Messages())
		}
	}
	addMessages(file.Messages())
	addEnums(file.Enums())
	for i := range file.Services().Len() {
		k.services[string(file.Services().Get(i).FullName())] = true
	}
}

// resolve follows protobuf scoping: a leading dot is absolute, otherwise the innermost scope is searched first.
func (k *knownTypes) resolve(ref *reference) (string, bool) {
	if absolute, ok := strings.CutPrefix(ref.name, "."); ok {
		return absolute, k.types[absolute]
	}
	for scope := ref.scope; ; scope = parentName(scope) {
		candidate := ref.name
		if scope != "" {
			candidate = scope + "." + ref.name
		}
		if k.types[candidate] {
			return candidate, true
		}
		if scope == "" {
			return "", false
		}
	}
}

func matchingNames(names map[string]bool, name string) []string {
	suffix := "." + strings.TrimPrefix(name, ".")
	var matches []string
	for candidate := range names {
		if strings.HasSuffix(candidate, suffix) {
			matches = append(matches, candidate)
		}
	}
	slices.Sort(matches)
	return matches
}

func parentName(name string) string {
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		return name[:i]
	}
	return ""
}

// isRequestOrResponse reports the names the criterion leaves out: RPC wrappers named *Request or *Response.
func isRequestOrResponse(name string) bool {
	simple := name[strings.LastIndexByte(name, '.')+1:]
	return strings.HasSuffix(simple, "Request") || strings.HasSuffix(simple, "Response")
}

type analysis struct {
	gaps []*gap
	// excludedFrames are undefined *Request/*Response types reachable from a protocol service: outside the criterion,
	// reported for information only.
	excludedFrames []*reference
}

func analyze(doc *document, known *knownTypes, framePackages []string) (analysis, error) {
	frames, err := frameReferences(doc, known, framePackages)
	if err != nil {
		return analysis{}, err
	}
	var result analysis
	byKey := map[string]*gap{}
	add := func(g *gap, s site) {
		if existing, ok := byKey[g.key()]; ok {
			g = existing
		} else {
			byKey[g.key()] = g
			result.gaps = append(result.gaps, g)
		}
		g.sites = append(g.sites, s)
		g.frame = g.frame || s.frame
	}
	for _, ref := range doc.references {
		s := site{file: ref.file, line: ref.line, text: ref.site, frame: frames[ref]}
		if ref.name == "" {
			add(&gap{kind: gapPlaceholder, pkg: ref.pkg, name: strings.TrimPrefix(ref.owner, ref.pkg+"."), module: ref.module}, s)
			continue
		}
		if _, ok := known.resolve(ref); ok {
			continue
		}
		if isRequestOrResponse(ref.name) {
			if s.frame {
				result.excludedFrames = append(result.excludedFrames, ref)
			}
			continue
		}
		name := strings.TrimPrefix(ref.name, ".")
		if candidates := matchingNames(known.types, name); len(candidates) > 0 {
			add(&gap{kind: gapUnqualified, pkg: ref.pkg, name: name, module: ref.module, detail: "defined as " + strings.Join(candidates, ", ")}, s)
			continue
		}
		g := &gap{kind: gapUndefined, pkg: ref.pkg, name: name, module: ref.module}
		if services := matchingNames(known.services, name); len(services) > 0 {
			g.detail = "only a service has this name: " + strings.Join(services, ", ")
		}
		add(g, s)
	}
	for _, def := range doc.duplicates {
		name := strings.TrimPrefix(def.fullName, def.pkg+".")
		add(&gap{kind: gapDuplicate, pkg: def.pkg, name: name, module: def.module, detail: "first defined at " + location(doc.definitions[def.fullName])},
			site{file: def.file, line: def.line, text: def.kind + " " + def.fullName})
	}
	slices.SortStableFunc(result.gaps, func(a, b *gap) int {
		return cmp.Or(strings.Compare(a.sites[0].file, b.sites[0].file), cmp.Compare(a.sites[0].line, b.sites[0].line), strings.Compare(a.key(), b.key()))
	})
	return result, nil
}

func location(def *definition) string { return fmt.Sprintf("%s:%d", def.file, def.line) }

// frameReferences marks every reference reachable from the RPCs of the services in framePackages: the Agent,
// Supervisor, and Gateway wire protocols, whose messages cross a version boundary. Unqualified references with a
// single candidate are followed through it.
func frameReferences(doc *document, known *knownTypes, framePackages []string) (map[*reference]bool, error) {
	var queue []*reference
	for _, pkg := range framePackages {
		services := 0
		for _, def := range doc.ordered {
			if def.kind != kindService || def.pkg != pkg {
				continue
			}
			services++
			for _, m := range def.methods {
				queue = append(queue, m.request, m.response)
			}
		}
		if services == 0 {
			return nil, fmt.Errorf("frame package %s has no service in the proto blocks", pkg)
		}
	}
	frames := map[*reference]bool{}
	expanded := map[string]bool{}
	for len(queue) > 0 {
		ref := queue[0]
		queue = queue[1:]
		if frames[ref] {
			continue
		}
		frames[ref] = true
		target, ok := known.resolve(ref)
		if !ok && ref.name != "" {
			if candidates := matchingNames(known.types, strings.TrimPrefix(ref.name, ".")); len(candidates) == 1 {
				target = candidates[0]
			}
		}
		def, isDoc := doc.definitions[target]
		if !isDoc || def.kind != kindMessage || expanded[target] {
			continue
		}
		expanded[target] = true
		queue = append(queue, def.fields...)
	}
	return frames, nil
}
