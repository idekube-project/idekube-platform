// Package plugin keeps which of the plugins a build includes are on.
//
// A plugin is a module that describes itself with an Info. It is compiled in
// and turned on and off at runtime through the "plugins" settings section,
// whose fields are plugin names. A plugin is on while it and every plugin it
// requires are turned on. While it is off its operations answer 404, its jobs
// do not run, events do not reach it and the hooks it registered are skipped;
// its reconcilers keep running, so that what it manages converges to its off
// state.
package plugin

import (
	"context"
	"net/http"
	"slices"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/settings"
)

// Info describes a plugin.
type Info struct {
	Title       string
	Description string
	// Plugins it builds on: it is on only while they are.
	Requires []string
	// Runs in the transaction that turns the plugin off; an error, e.g. a
	// conflict with what it still manages, keeps it on.
	Disable func(ctx context.Context, tx *db.Tx) error
	// What the UI may know about it before anyone signs in, served with the
	// metadata while it is on.
	Public func() any
}

// Enabled is the value of the settings section: whether each plugin is turned on.
type Enabled map[string]bool

// Toggle is told, in the transaction that does it, that a plugin turns on or off.
type Toggle func(ctx context.Context, tx *db.Tx, name string, on bool) error

type Registry struct {
	Section *settings.Section[Enabled]
	store   *settings.Store
	plugins map[string]Info
	// The modules of the build that are not plugins, which always run.
	builtin map[string]bool
	owns    map[string]Owned
	names   []string
	toggles []Toggle
}

// Owned is what a plugin brings besides its description.
type Owned struct {
	Settings    []string
	Permissions []string
}

func New(store *settings.Store) *Registry {
	return &Registry{
		Section: settings.New("plugins", "Plugins", func() Enabled { return Enabled{} }), store: store,
		plugins: map[string]Info{}, builtin: map[string]bool{}, owns: map[string]Owned{},
	}
}

// Declare adds a plugin of the build; called at assembly only.
func (r *Registry) Declare(name string, info Info, owned Owned) {
	r.plugins[name], r.owns[name] = info, owned
	r.names = append(r.names, name)
}

// Builtin adds a module of the build that is not a plugin; called at
// assembly only.
func (r *Registry) Builtin(name string) { r.builtin[name] = true }

// Owns is what a plugin brings besides its description.
func (r *Registry) Owns(name string) Owned { return r.owns[name] }

// OnToggle adds a hook to plugins turning on and off; called at assembly only.
func (r *Registry) OnToggle(toggle Toggle) {
	r.toggles = append(r.toggles, toggle)
}

// Names lists the plugins of the build in the order they were declared.
func (r *Registry) Names() []string { return r.names }

func (r *Registry) Info(name string) (Info, bool) {
	info, ok := r.plugins[name]
	return info, ok
}

// On says whether a module runs: always for one that is not a plugin, never
// for a name that is no module of the build, e.g. a misspelt one.
func (r *Registry) On(name string) bool {
	return r.on(r.Section.Of(r.store), name, 0)
}

// Runs says whether a module would run if the section held enabled.
func (r *Registry) Runs(enabled Enabled, name string) bool {
	return r.on(enabled, name, 0)
}

func (r *Registry) on(enabled Enabled, name string, depth int) bool {
	info, ok := r.plugins[name]
	if !ok {
		return r.builtin[name]
	}
	if !enabled[name] || depth > len(r.names) {
		return false
	}
	for _, required := range info.Requires {
		if _, ok := r.plugins[required]; !ok || !r.on(enabled, required, depth+1) {
			return false
		}
	}
	return true
}

// Gate is what the operations of a plugin answer while it is off.
func (r *Registry) Gate(name string) func() error {
	return func() error {
		if r.On(name) {
			return nil
		}
		return apierr.NotFound("plugin_disabled", "the %s plugin is turned off", name)
	}
}

// Changed checks a change of the section and carries it out: a plugin turns
// on only with what it requires, and off only when nothing that is on
// requires it and it agrees to.
func (r *Registry) Changed(ctx context.Context, tx *db.Tx, before, after any) error {
	was, is := before.(Enabled), after.(Enabled)
	for _, name := range r.names {
		info := r.plugins[name]
		if is[name] {
			for _, required := range info.Requires {
				if !is[required] {
					return apierr.New(http.StatusConflict, "plugin_requires",
						"the %s plugin requires the %s plugin; turn it on first", name, required)
				}
			}
		}
		if was[name] && !is[name] {
			for _, other := range r.names {
				if is[other] && slices.Contains(r.plugins[other].Requires, name) {
					return apierr.New(http.StatusConflict, "plugin_required",
						"the %s plugin requires the %s plugin; turn it off first", other, name)
				}
			}
		}
	}
	for _, name := range r.names {
		on, off := !r.on(was, name, 0) && r.on(is, name, 0), r.on(was, name, 0) && !r.on(is, name, 0)
		if !on && !off {
			continue
		}
		if disable := r.plugins[name].Disable; off && disable != nil {
			if err := disable(ctx, tx); err != nil {
				return err
			}
		}
		for _, toggle := range r.toggles {
			if err := toggle(ctx, tx, name, on); err != nil {
				return err
			}
		}
	}
	return nil
}
