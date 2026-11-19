// Package plugins lists the plugins this distribution includes. Each is
// compiled in and turned on and off at runtime.
package plugins

import (
	"github.com/idekube-project/idekube-platform/backend/core/module"
	"github.com/idekube-project/idekube-platform/backend/modules"
)

// All builds the plugins of this distribution on the built-in modules.
func All(*module.Deps, *modules.Platform) []*module.Module {
	return nil
}
