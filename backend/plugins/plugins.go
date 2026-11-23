// Package plugins lists the plugins this distribution includes. Each is
// compiled in and turned on and off at runtime.
package plugins

import (
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/modules"
	"github.com/idekube-project/idekube-platform/backend/plugins/analysis"
	"github.com/idekube-project/idekube-platform/backend/plugins/branding"
	"github.com/idekube-project/idekube-platform/backend/plugins/canvas"
	"github.com/idekube-project/idekube-platform/backend/plugins/git"
)

// All builds the plugins of this distribution on the built-in modules.
func All(d *module.Deps, p *modules.Platform) []*module.Module {
	return []*module.Module{
		git.New(d, p),
		canvas.New(d, p),
		branding.New(d, p),
		analysis.New(d, p),
	}
}
