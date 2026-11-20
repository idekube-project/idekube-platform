// Package plugins lists the plugins this distribution includes. Each is
// compiled in and turned on and off at runtime.
package plugins

import (
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/modules"
	"github.com/idekube-project/idekube-platform/backend/plugins/canvas"
	"github.com/idekube-project/idekube-platform/backend/plugins/cluster"
	"github.com/idekube-project/idekube-platform/backend/plugins/git"
	"github.com/idekube-project/idekube-platform/backend/plugins/network"
	"github.com/idekube-project/idekube-platform/backend/plugins/notification"
)

// All builds the plugins of this distribution on the built-in modules.
func All(d *module.Deps, p *modules.Platform) []*module.Module {
	return []*module.Module{
		notification.New(d),
		git.New(d, p),
		canvas.New(d, p),
		network.New(d, p),
		// After network: it lets a cluster's nodes through the policy that
		// one makes.
		cluster.New(d, p),
	}
}
