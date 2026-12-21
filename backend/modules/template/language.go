package template

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/distribution/reference"
	"go.yaml.in/yaml/v3"
	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/schema"
	"github.com/idekube-project/idekube-platform/backend/worker"
)

// The template language, version 1. A template is a YAML (or JSON) document,
// stored as written. Fields the platform does not know are kept and ignored,
// so a document written for a plugin or a newer release still loads.

// Quantity is a Kubernetes quantity such as 2, 500m or 4Gi.
type Quantity string

func (q *Quantity) UnmarshalJSON(raw []byte) error {
	var text string
	if json.Unmarshal(raw, &text) != nil {
		text = string(raw)
	}
	*q = Quantity(text)
	return nil
}

func (Quantity) Schema(huma.Registry) *huma.Schema {
	return &huma.Schema{Description: "A quantity such as 2, 500m or 4Gi.", Examples: []any{"4Gi"}}
}

type document struct {
	_           struct{}          `json:"-" additionalProperties:"true"`
	Version     int               `json:"version,omitempty" enum:"1"`
	Name        string            `json:"name" minLength:"1" maxLength:"128"`
	Description string            `json:"description,omitempty" maxLength:"4000"`
	Tags        []string          `json:"tags,omitempty" maxItems:"16" uniqueItems:"true"`
	Image       string            `json:"image" minLength:"1" maxLength:"512"`
	Command     []string          `json:"command,omitempty"`
	Args        []string          `json:"args,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
	Port        int32             `json:"port,omitempty" minimum:"1" maximum:"65535"`
	Home        string            `json:"home,omitempty" pattern:"^(/[^/].*)?$" patternDescription:"an absolute path other than /"`
	Health      string            `json:"health,omitempty" pattern:"^(/[A-Za-z0-9._~/?=&%-]*)?$" patternDescription:"an absolute URL path"`
	Runtime     string            `json:"runtime,omitempty"`
	Networks    []string          `json:"networks,omitempty" maxItems:"8" uniqueItems:"true"`
	Resources   resources         `json:"resources,omitzero"`
	Endpoints   []endpoint        `json:"endpoints,omitempty" maxItems:"16"`
	Tasks       []task            `json:"tasks,omitempty" maxItems:"16"`
}

type task struct {
	_       struct{} `json:"-" additionalProperties:"true"`
	Name    string   `json:"name" pattern:"^[a-z0-9]([-a-z0-9]*[a-z0-9])?$" maxLength:"63" patternDescription:"lower-case letters, digits and dashes"`
	Init    string   `json:"init,omitempty" maxLength:"16384"`
	Command string   `json:"command,omitempty" maxLength:"16384"`
	Root    bool     `json:"root,omitempty"`
}

type resources struct {
	_           struct{}     `json:"-" additionalProperties:"true"`
	CPU         Quantity     `json:"cpu,omitempty"`
	Memory      Quantity     `json:"memory,omitempty"`
	Storage     Quantity     `json:"storage,omitempty"`
	Shm         Quantity     `json:"shm,omitempty"`
	Accelerator *accelerator `json:"accelerator,omitempty"`
}

type accelerator struct {
	_       struct{} `json:"-" additionalProperties:"true"`
	Class   string   `json:"class,omitempty" minLength:"1"`
	Classes []string `json:"classes,omitempty" minItems:"1" maxItems:"16" uniqueItems:"true"`
	Count   *int64   `json:"count,omitempty" minimum:"0" maximum:"64"`
}

type endpoint struct {
	_        struct{} `json:"-" additionalProperties:"true"`
	Name     string   `json:"name" minLength:"1" maxLength:"64"`
	Path     string   `json:"path" pattern:"^/[A-Za-z0-9._~/-]*$" patternDescription:"an absolute URL path"`
	Protocol string   `json:"protocol,omitempty" enum:"http,ssh"`
	Public   bool     `json:"public,omitempty"`
}

func defaults() document {
	return document{
		Version: 1, Port: 80, Home: "/home/idekube", Health: "/health",
		Resources: resources{CPU: "2", Memory: "4Gi", Storage: "10Gi"},
	}
}

// Spec is a template as the platform reads it, with defaults filled in.
type Spec struct {
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Tags        []string          `json:"tags"`
	Image       string            `json:"image"`
	Command     []string          `json:"command"`
	Args        []string          `json:"args"`
	Env         map[string]string `json:"env"`
	Port        int32             `json:"port"`
	Home        string            `json:"home" doc:"Mount path of the home volume; empty when workspaces get none."`
	Health      string            `json:"health" doc:"Path probed for readiness; empty probes the port."`
	Runtime     string            `json:"runtime"`
	Networks    []string          `json:"networks" doc:"Multus networks the workspace is attached to besides the pod network."`
	Resources   Resources         `json:"resources"`
	Endpoints   []Endpoint        `json:"endpoints"`
	Tasks       []Task            `json:"tasks"`
}

// Task is a shell command a workspace runs when it starts.
type Task struct {
	Name    string `json:"name"`
	Init    string `json:"init" doc:"Runs once per home volume (or once per container start before services when root is true)."`
	Command string `json:"command" doc:"Runs at every start, after init, e.g. a development server."`
	Root    bool   `json:"root" doc:"Runs as root with a scrubbed environment; init executes synchronously before supervisord starts services. Requires template review approval."`
}

// HasRootTasks reports whether any task in the template runs as root.
func (s Spec) HasRootTasks() bool {
	return slices.ContainsFunc(s.Tasks, func(t Task) bool { return t.Root })
}

type Resources struct {
	CPUm         int64    `json:"cpu_m"`
	MemoryMB     int64    `json:"memory_mb"`
	StorageMB    int64    `json:"storage_mb"`
	ShmMB        int64    `json:"shm_mb"`
	Accelerator  string   `json:"accelerator" doc:"Class of the devices a workspace has unless it asks otherwise; empty when it may have none."`
	Accelerators []string `json:"accelerators" doc:"Every class a workspace may choose."`
	GPU          int64    `json:"gpu" doc:"Devices a workspace has unless it asks otherwise."`
}

// Endpoint is a path of the workspace worth opening directly.
type Endpoint struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Protocol string `json:"protocol" enum:"http,ssh" doc:"ssh is a WebSocket tunnel to the SSH server; keys authenticate it, not the platform."`
	Public   bool   `json:"public" doc:"Served without platform authentication."`
}

// Problem is something wrong with a document, located where possible.
type Problem struct {
	Path     string `json:"path" doc:"Dotted path of the field, e.g. resources.cpu; empty for the document."`
	Line     int    `json:"line" doc:"1-based; 0 when unknown."`
	Column   int    `json:"column"`
	Message  string `json:"message"`
	Severity string `json:"severity" enum:"error,warning" doc:"A warning does not stop the template from being used."`
}

// Parsed is a document read as far as it goes.
type Parsed struct {
	Spec Spec
	// The document as JSON, unknown fields included.
	Document json.RawMessage
	Problems []Problem
}

// Err reports the first error, if any.
func (p Parsed) Err() error {
	for _, problem := range p.Problems {
		if problem.Severity == "error" {
			where := problem.Path
			if problem.Line > 0 {
				where = fmt.Sprintf("line %d: %s", problem.Line, problem.Path)
			}
			return apierr.New(http.StatusUnprocessableEntity, "invalid_template", "%s: %s", strings.TrimSuffix(where, ": "), problem.Message)
		}
	}
	return nil
}

var yamlLine = regexp.MustCompile(`line (\d+): `)

const maxDocumentBytes = 256 << 10

// Charge every reference before Decode materializes aliases. Depth also
// bounds recursive aliases, even when their scalars are empty.
func fitsDocument(n *yaml.Node, remaining *int, depth int) bool {
	*remaining -= 8 + len(n.Value)
	if *remaining < 0 || depth > 128 {
		return false
	}
	if n.Kind == yaml.AliasNode {
		return fitsDocument(n.Alias, remaining, depth+1)
	}
	for _, child := range n.Content {
		if !fitsDocument(child, remaining, depth+1) {
			return false
		}
	}
	return true
}

// Parse reads a document as written, checks it against what the workers
// offer and the extensions of the plugins that are on, and locates every
// problem.
func Parse(source string, offers worker.Config, extensions ...Extension) Parsed {
	var parsed Parsed
	fail := func(line int, message string) Parsed {
		parsed.Problems = append(parsed.Problems, Problem{Line: line, Message: message, Severity: "error"})
		return parsed
	}
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(source), &root); err != nil {
		message, line := strings.TrimPrefix(err.Error(), "yaml: "), 0
		if match := yamlLine.FindStringSubmatch(message); match != nil {
			line, _ = strconv.Atoi(match[1])
			message = strings.Replace(message, match[0], "", 1)
		}
		return fail(line, message)
	}
	if len(root.Content) == 0 {
		return fail(0, "the document is empty")
	}
	top := root.Content[0]
	if top.Kind != yaml.MappingNode {
		return fail(top.Line, "a template is a mapping of fields")
	}
	budget := maxDocumentBytes
	if !fitsDocument(top, &budget, 1) {
		return fail(top.Line, "the expanded template is too large or too deeply nested")
	}
	var generic any
	if err := top.Decode(&generic); err != nil {
		return fail(top.Line, err.Error())
	}
	raw, err := json.Marshal(generic)
	if err != nil {
		return fail(top.Line, "every key must be a string")
	}
	if len(raw) > maxDocumentBytes {
		return fail(top.Line, "the template exceeds 256 KiB as JSON")
	}
	parsed.Document = raw
	spec, problems := read(raw)
	if !hasError(problems) {
		problems = append(problems, offered(spec, offers)...)
	}
	documentSchema, registry := schema.Of[document]()
	problems = append(problems, unknownFields(top, documentSchema, registry, nil)...)
	problems = extended(raw, problems, extensions)
	for i := range problems {
		node := locate(top, problems[i].Path)
		problems[i].Line, problems[i].Column = node.Line, node.Column
	}
	slices.SortStableFunc(problems, func(a, b Problem) int { return a.Line - b.Line })
	parsed.Spec, parsed.Problems = spec, problems
	return parsed
}

// Decode reads a stored document.
func Decode(raw []byte) (Spec, error) {
	spec, problems := read(raw)
	return spec, Parsed{Problems: problems}.Err()
}

func hasError(problems []Problem) bool {
	return slices.ContainsFunc(problems, func(p Problem) bool { return p.Severity == "error" })
}

func read(raw []byte) (Spec, []Problem) {
	var generic any
	if err := json.Unmarshal(raw, &generic); err != nil {
		return Spec{}, []Problem{{Message: err.Error(), Severity: "error"}}
	}
	var problems []Problem
	for _, v := range schema.Validate[document](generic) {
		problems = append(problems, Problem{Path: strings.Join(v.Path, "."), Message: v.Message, Severity: "error"})
	}
	if len(problems) > 0 {
		return Spec{}, problems
	}
	d := defaults()
	if err := json.Unmarshal(raw, &d); err != nil {
		return Spec{}, []Problem{{Message: err.Error(), Severity: "error"}}
	}
	return resolve(d)
}

var envName = regexp.MustCompile(`^[-._a-zA-Z][-._a-zA-Z0-9]*$`)

const mebibyte = 1 << 20

func resolve(d document) (Spec, []Problem) {
	var problems []Problem
	fail := func(path, format string, args ...any) {
		problems = append(problems, Problem{Path: path, Message: fmt.Sprintf(format, args...), Severity: "error"})
	}
	spec := Spec{
		Name: d.Name, Description: d.Description, Tags: nonNil(d.Tags), Image: d.Image, Command: nonNil(d.Command),
		Args: nonNil(d.Args), Env: d.Env, Port: d.Port, Home: d.Home, Health: d.Health, Runtime: d.Runtime,
		Networks:  nonNil(d.Networks),
		Endpoints: []Endpoint{},
		Tasks:     []Task{},
	}
	if spec.Env == nil {
		spec.Env = map[string]string{}
	}
	if _, err := reference.ParseNormalizedNamed(d.Image); err != nil {
		fail("image", "not an image reference: %v", err)
	}
	if d.Home != "" {
		if err := worker.ValidateMountPath(d.Home); err != nil {
			fail("home", "%v", err)
		}
	}
	for name := range d.Env {
		if !envName.MatchString(name) {
			fail("env."+name, "not a valid environment variable name")
		}
	}

	quantities := []struct {
		path   string
		value  Quantity
		scale  float64
		least  int64
		unit   string
		target *int64
	}{
		{"resources.cpu", d.Resources.CPU, 1000, 100, "100m", &spec.Resources.CPUm},
		{"resources.memory", d.Resources.Memory, 1.0 / mebibyte, 128, "128Mi", &spec.Resources.MemoryMB},
		{"resources.storage", d.Resources.Storage, 1.0 / mebibyte, 0, "", &spec.Resources.StorageMB},
		{"resources.shm", d.Resources.Shm, 1.0 / mebibyte, 0, "", &spec.Resources.ShmMB},
	}
	for _, q := range quantities {
		if q.value == "" {
			if q.least > 0 {
				fail(q.path, "expected a quantity of at least %s", q.unit)
			}
			continue
		}
		parsed, err := resource.ParseQuantity(string(q.value))
		if err != nil {
			fail(q.path, "%q is not a quantity such as 2, 500m or 4Gi", q.value)
			continue
		}
		n := math.Ceil(parsed.AsApproximateFloat64() * q.scale)
		switch {
		case n < float64(q.least):
			fail(q.path, "%s is less than %s; a quantity without a unit counts bytes or cores", q.value, q.unit)
		case n > math.MaxInt32:
			fail(q.path, "%s is too large", q.value)
		default:
			*q.target = int64(n)
		}
	}
	if spec.Resources.ShmMB > spec.Resources.MemoryMB {
		fail("resources.shm", "shared memory is part of the memory limit and cannot exceed it")
	}
	spec.Resources.Accelerators = []string{}
	if a := d.Resources.Accelerator; a != nil {
		choices := a.Classes
		if choices == nil {
			choices = []string{a.Class}
		}
		switch {
		case a.Class == "" && a.Classes == nil:
			fail("resources.accelerator", "name the device class, or the classes to choose from")
		case a.Class != "" && !slices.Contains(choices, a.Class):
			fail("resources.accelerator.class", "the default class must be one of classes")
		}
		spec.Resources.Accelerator, spec.Resources.Accelerators = cmp.Or(a.Class, choices[0]), choices
		spec.Resources.GPU = 1
		if a.Count != nil {
			spec.Resources.GPU = *a.Count
		}
	}

	names, paths := map[string]bool{}, map[string]bool{}
	tunnels := 0
	for i, e := range d.Endpoints {
		at := fmt.Sprintf("endpoints.%d", i)
		out := Endpoint{Name: e.Name, Path: e.Path, Protocol: cmp.Or(e.Protocol, "http"), Public: e.Public}
		if names[e.Name] {
			fail(at+".name", "another endpoint is named %q", e.Name)
		}
		if paths[e.Path] {
			fail(at+".path", "another endpoint serves %s", e.Path)
		}
		if out.Protocol == "ssh" {
			tunnels++
			if tunnels > 1 {
				fail(at+".protocol", "a template has at most one SSH endpoint")
			}
			// SSH authenticates by key, never by platform session.
			out.Public = true
		}
		names[e.Name], paths[e.Path] = true, true
		spec.Endpoints = append(spec.Endpoints, out)
	}

	tasks := map[string]bool{}
	for i, t := range d.Tasks {
		at := fmt.Sprintf("tasks.%d", i)
		if tasks[t.Name] {
			fail(at+".name", "another task is named %q", t.Name)
		}
		if t.Init == "" && t.Command == "" {
			fail(at, "a task needs an init, a command or both")
		}
		tasks[t.Name] = true
		spec.Tasks = append(spec.Tasks, Task{Name: t.Name, Init: t.Init, Command: t.Command, Root: t.Root})
		if t.Root {
			problems = append(problems, Problem{
				Path: at + ".root", Severity: "warning",
				Message: "runs as root in the workspace container; init runs before services start and requires careful template review",
			})
		}
	}
	if len(d.Command) > 0 {
		problems = append(problems, Problem{
			Path: "command", Severity: "warning",
			Message: "replacing the image's entrypoint skips its startup hooks: variables, live SSH keys and tasks are not set up",
		})
	}
	return spec, problems
}

func offered(spec Spec, cfg worker.Config) []Problem {
	var problems []Problem
	classes := spec.Resources.Accelerators
	for i, class := range classes {
		if _, ok := cfg.Accelerator(class); !ok {
			path := "resources.accelerator.class"
			if len(classes) > 1 {
				path = fmt.Sprintf("resources.accelerator.classes.%d", i)
			}
			problems = append(problems, Problem{
				Path:     path,
				Message:  fmt.Sprintf("accelerator class %q is not offered; offered: %s", class, list(acceleratorNames(cfg))),
				Severity: "error",
			})
		}
	}
	for i, network := range spec.Networks {
		if !slices.Contains(cfg.Networks, network) {
			problems = append(problems, Problem{
				Path:     fmt.Sprintf("networks.%d", i),
				Message:  fmt.Sprintf("network %q is not offered; offered: %s", network, list(cfg.Networks)),
				Severity: "error",
			})
		}
	}
	if !cfg.Offers(spec.Runtime) {
		problems = append(problems, Problem{
			Path:     "runtime",
			Message:  fmt.Sprintf("runtime %q is not offered; offered: %s", spec.Runtime, list(cfg.Runtimes)),
			Severity: "error",
		})
	}
	return problems
}

func acceleratorNames(cfg worker.Config) []string {
	names := make([]string, len(cfg.Accelerators))
	for i, a := range cfg.Accelerators {
		names[i] = a.Name
	}
	return names
}

func list(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}

func nonNil[T any](values []T) []T {
	if values == nil {
		return []T{}
	}
	return values
}

// unknownFields warns about fields the language does not define. Fields
// whose name starts with x- are left to authors and plugins.
func unknownFields(node *yaml.Node, s *huma.Schema, registry huma.Registry, path []string) []Problem {
	if s != nil && s.Ref != "" {
		s = registry.SchemaFromRef(s.Ref)
	}
	if s == nil {
		return nil
	}
	var problems []Problem
	switch node.Kind {
	case yaml.AliasNode:
		return unknownFields(node.Alias, s, registry, path)
	case yaml.SequenceNode:
		for i, item := range node.Content {
			problems = append(problems, unknownFields(item, s.Items, registry, append(path, strconv.Itoa(i)))...)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(node.Content); i += 2 {
			key, value := node.Content[i], node.Content[i+1]
			at := append(slices.Clone(path), key.Value)
			if child, ok := s.Properties[key.Value]; ok {
				problems = append(problems, unknownFields(value, child, registry, at)...)
				continue
			}
			if extra, ok := s.AdditionalProperties.(*huma.Schema); ok {
				problems = append(problems, unknownFields(value, extra, registry, at)...)
				continue
			}
			if len(s.Properties) == 0 || key.Tag == "!!merge" || strings.HasPrefix(key.Value, "x-") {
				continue
			}
			problems = append(problems, Problem{
				Path: strings.Join(at, "."), Message: "unknown field, ignored", Severity: "warning",
			})
		}
	}
	return problems
}

// locate finds the node a dotted path leads to, or the deepest one on the
// way; a mapping entry is found at its key.
func locate(node *yaml.Node, path string) *yaml.Node {
	found := node
	if path == "" {
		return found
	}
	for segment := range strings.SplitSeq(path, ".") {
		for node.Kind == yaml.AliasNode {
			node = node.Alias
		}
		next := -1
		switch node.Kind {
		case yaml.MappingNode:
			for i := 0; i+1 < len(node.Content); i += 2 {
				if node.Content[i].Value == segment {
					found, next = node.Content[i], i+1
				}
			}
		case yaml.SequenceNode:
			if i, err := strconv.Atoi(segment); err == nil && i < len(node.Content) {
				found, next = node.Content[i], i
			}
		}
		if next < 0 {
			return found
		}
		node = node.Content[next]
	}
	return found
}
