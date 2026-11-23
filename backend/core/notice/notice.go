// Package notice is how a module says what people are told of: the kinds of
// notification it has, each about the events of one type, whom an event
// concerns and what to say. The module that delivers notifications hears of
// them all here and names none of the modules they come from.
package notice

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/core/events"
)

// Kind is one sort of notification, named <module>.<what>.
type Kind struct {
	Name string
	// Whether it is emailed unless someone says otherwise.
	Email bool
	// What its email says in each language, {name} standing for the
	// notice's params["name"]; English is what the others fall back to.
	// The UI writes it from the same params in its own messages.
	Texts map[string]Text
	// The type of the events it is about.
	On string
	// Tell says whom an event concerns and what of it, or nil for nobody,
	// e.g. an event of its type that is none of this kind's.
	Tell func(ctx context.Context, q db.DBTX, e events.Event) (*Notice, error)
}

type Text struct{ Subject, Body string }

// Written is what a notification of the kind says in a language.
func (k Kind) Written(locale string, params map[string]string) (subject, body string) {
	text, ok := k.Texts[locale]
	if !ok {
		text = k.Texts["en"]
	}
	pairs := make([]string, 0, 2*len(params))
	for key, value := range params {
		pairs = append(pairs, "{"+key+"}", value)
	}
	fill := strings.NewReplacer(pairs...)
	return fill.Replace(text.Subject), fill.Replace(text.Body)
}

// Notice is what an event has people told.
type Notice struct {
	To []uuid.UUID
	// A permission whose holders are told too, e.g. worker:manage for what
	// concerns those who look after workers.
	Holding string
	// Addresses of no account it is emailed to, e.g. whom a team invites,
	// in Locale, or English.
	Addresses []string
	Locale    string
	// Where in the platform it leads, e.g. /?ws=<id>.
	Link   string
	Params map[string]string
}

// Deliver has people told of an event by a notice of a kind, once per
// event however often it is asked.
type Deliver func(ctx context.Context, k Kind, e events.Event, n Notice) error

type Registry struct {
	kinds   []Kind
	deliver Deliver
	mailed  func(kind string) bool
}

// Add declares a module's kinds; called at assembly only.
func (r *Registry) Add(module string, kinds ...Kind) error {
	for _, k := range kinds {
		if !strings.HasPrefix(k.Name, module+".") {
			return fmt.Errorf("module %s declares the notice %s, which is not named %s.*", module, k.Name, module)
		}
		if _, ok := r.Kind(k.Name); ok {
			return fmt.Errorf("the notice %s is declared twice", k.Name)
		}
		if _, ok := k.Texts["en"]; !ok || k.On == "" || k.Tell == nil {
			return fmt.Errorf("the notice %s lacks its English text, its event or whom it tells", k.Name)
		}
		r.kinds = append(r.kinds, k)
	}
	return nil
}

// Kinds are the kinds declared, in the order of their modules.
func (r *Registry) Kinds() []Kind { return r.kinds }

func (r *Registry) Kind(name string) (Kind, bool) {
	at := slices.IndexFunc(r.kinds, func(k Kind) bool { return k.Name == name })
	if at < 0 {
		return Kind{}, false
	}
	return r.kinds[at], true
}

// Delivered makes deliver what tells people, and mailed what says whether a
// kind reaches anyone by email now; called at assembly only, by the one
// module that does. Without one, nobody is told.
func (r *Registry) Delivered(deliver Deliver, mailed func(kind string) bool) {
	r.deliver, r.mailed = deliver, mailed
}

// Mailed tells whether notices of a kind are sent by email now: e.g. what
// goes only to an address, an invitation to join, is pointless otherwise.
func (r *Registry) Mailed(kind string) bool { return r.mailed != nil && r.mailed(kind) }

// Handlers are what a module's kinds do about events: one handler for each
// type of event they are about.
func (r *Registry) Handlers(q db.DBTX, kinds []Kind) []events.Handler {
	var handlers []events.Handler
	for _, k := range kinds {
		if slices.ContainsFunc(handlers, func(h events.Handler) bool { return h.On == k.On }) {
			continue
		}
		handlers = append(handlers, events.Handler{On: k.On, Run: func(ctx context.Context, e events.Event) error {
			if r.deliver == nil {
				return nil
			}
			for _, each := range kinds {
				if each.On != e.Type {
					continue
				}
				n, err := each.Tell(ctx, q, e)
				if err != nil {
					return err
				}
				if n == nil || len(n.To) == 0 && n.Holding == "" && len(n.Addresses) == 0 {
					continue
				}
				if err := r.deliver(ctx, each, e, *n); err != nil {
					return err
				}
			}
			return nil
		}})
	}
	return handlers
}
