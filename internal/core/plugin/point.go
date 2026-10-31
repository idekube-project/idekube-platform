package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
)

// Point is the registry of one extension point in one process. Process assembly registers the builtins the process
// hosts, then builds the point from configuration; afterwards it hands out only decorated instances and is read-only.
type Point[S, T any] struct {
	spec     ExtensionPointSpec
	binding  Binding[S, T]
	invokers InvokerFactory

	mu          sync.RWMutex
	builtins    map[string]registeredBuiltin[S]
	sealed      bool
	instances   map[string]T
	unavailable map[string]error
}

type registeredBuiltin[S any] struct {
	builtin Builtin[S]
	schema  *configSchema
}

// plannedPlugin is a validated, enabled configuration entry.
type plannedPlugin[S any] struct {
	config   PluginConfig
	builtin  Builtin[S]
	stripped json.RawMessage
}

func NewPoint[S, T any](spec ExtensionPointSpec, binding Binding[S, T], invokers InvokerFactory) *Point[S, T] {
	return &Point[S, T]{
		spec:        spec,
		binding:     binding,
		invokers:    invokers,
		builtins:    map[string]registeredBuiltin[S]{},
		instances:   map[string]T{},
		unavailable: map[string]error{},
	}
}

func (p *Point[S, T]) Register(b Builtin[S]) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sealed {
		return fmt.Errorf("%w: cannot register builtin %q on %s", ErrPointSealed, b.Name, p.spec.Name)
	}
	if b.Name == "" || b.New == nil {
		return fmt.Errorf("plugin: a builtin of %s needs a name and a constructor", p.spec.Name)
	}
	if _, exists := p.builtins[b.Name]; exists {
		return fmt.Errorf("%w: %q on %s", ErrDuplicatePlugin, b.Name, p.spec.Name)
	}
	schema, err := compileConfigSchema(b.ConfigSchema)
	if err != nil {
		return fmt.Errorf("plugin: builtin %q of %s: %w", b.Name, p.spec.Name, err)
	}
	p.builtins[b.Name] = registeredBuiltin[S]{builtin: b, schema: schema}
	return nil
}

// Build validates every entry, then instantiates the enabled ones. Build seals the point even when it fails. An
// optional plugin whose constructor fails is left out and reported by Get; a required one fails Build.
func (p *Point[S, T]) Build(ctx context.Context, configs []PluginConfig) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sealed {
		return fmt.Errorf("%w: %s is already built", ErrPointSealed, p.spec.Name)
	}
	p.sealed = true
	if p.invokers == nil || p.binding.Local == nil || p.binding.Wrap == nil {
		return fmt.Errorf("plugin: %s has no invoker factory or an incomplete binding", p.spec.Name)
	}
	planned, err := p.plan(configs)
	if err != nil {
		return err
	}
	var failures []error
	for _, entry := range planned {
		inv := p.invokers.For(p.spec, entry.config)
		server, err := entry.builtin.New(ctx, entry.stripped)
		if err == nil && any(server) == nil {
			err = errors.New("constructor returned no implementation")
		}
		if err != nil {
			err = fmt.Errorf("%s (%s): %w: %w", entry.config.path(), entry.config.Name, ErrPluginUnavailable, err)
			if entry.config.Required {
				failures = append(failures, err)
				continue
			}
			p.unavailable[entry.config.Name] = err
			inv.unavailable(err)
			continue
		}
		p.instances[entry.config.Name] = p.binding.Wrap(p.binding.Local(server), inv)
		inv.ready()
	}
	return errors.Join(failures...)
}

// Validate checks configs as Build does, without constructing any plugin or sealing the point.
func (p *Point[S, T]) Validate(configs []PluginConfig) error {
	p.mu.RLock()
	defer p.mu.RUnlock()
	_, err := p.plan(configs)
	return err
}

func (p *Point[S, T]) plan(configs []PluginConfig) ([]plannedPlugin[S], error) {
	var problems []error
	var planned []plannedPlugin[S]
	names := map[string]bool{}
	enabled := 0
	for _, entry := range configs {
		path := entry.path()
		if entry.ExtensionPoint != p.spec.Name {
			problems = append(problems, fmt.Errorf("%w: %s.extensionPoint: %q is not %s", ErrConfigInvalid, path, entry.ExtensionPoint, p.spec.Name))
			continue
		}
		if names[entry.Name] {
			problems = append(problems, fmt.Errorf("%w: %s.name: %q is configured more than once for %s", ErrConfigInvalid, path, entry.Name, p.spec.Name))
			continue
		}
		names[entry.Name] = true
		if !entry.Enabled {
			if entry.Required {
				problems = append(problems, fmt.Errorf("%w: %s.enabled: required plugin %q is disabled", ErrConfigInvalid, path, entry.Name))
			}
			continue
		}
		enabled++
		if entry.Timeout < 0 {
			problems = append(problems, fmt.Errorf("%w: %s.timeout: %s is negative", ErrConfigInvalid, path, entry.Timeout))
		}
		switch entry.Mode {
		case PluginModeBuiltin:
			registered, ok := p.builtins[entry.implementation()]
			if !ok {
				problems = append(problems, fmt.Errorf("%w: %s.name: %q (type %q) is not built into this process for %s",
					ErrNotRegistered, path, entry.Name, entry.implementation(), p.spec.Name))
				continue
			}
			stripped, err := registered.schema.prepare(entry)
			if err != nil {
				problems = append(problems, err)
				continue
			}
			planned = append(planned, plannedPlugin[S]{config: entry, builtin: registered.builtin, stripped: stripped})
		case PluginModeExternal:
			problems = append(problems, fmt.Errorf("%w: %s.mode: external plugin %q of %s cannot be started; this release runs builtin plugins only",
				ErrPluginUnavailable, path, entry.Name, p.spec.Name))
		default:
			problems = append(problems, fmt.Errorf("%w: %s.mode: unknown mode %q", ErrConfigInvalid, path, entry.Mode))
		}
	}
	if p.spec.Cardinality == CardinalityOne && enabled != 1 {
		problems = append(problems, fmt.Errorf("%w: %s accepts exactly one enabled plugin, %d configured", ErrCardinality, p.spec.Name, enabled))
	}
	return planned, errors.Join(problems...)
}

// Get returns the decorated instance of an enabled plugin.
func (p *Point[S, T]) Get(name string) (T, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if instance, ok := p.instances[name]; ok {
		return instance, nil
	}
	var zero T
	if err, ok := p.unavailable[name]; ok {
		return zero, err
	}
	return zero, fmt.Errorf("%w: %q on %s", ErrPluginNotFound, name, p.spec.Name)
}

// All returns the decorated instances by plugin name.
func (p *Point[S, T]) All() map[string]T {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return maps.Clone(p.instances)
}

// One returns the single decorated instance of a point that must have exactly one.
func (p *Point[S, T]) One() (T, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	var zero T
	if len(p.instances) == 1 {
		for _, instance := range p.instances {
			return instance, nil
		}
	}
	if len(p.instances) == 0 && len(p.unavailable) == 1 {
		for _, err := range p.unavailable {
			return zero, err
		}
	}
	return zero, fmt.Errorf("%w: %s has %d usable plugins (%v), want exactly one",
		ErrCardinality, p.spec.Name, len(p.instances), slices.Sorted(maps.Keys(p.instances)))
}
