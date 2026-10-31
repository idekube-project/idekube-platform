package xv1plugin

import (
	"fixture.test/clean/internal/core/plugin"
	xv1 "fixture.test/clean/internal/gen/idekube/plugin/x/v1"
)

var _ = plugin.Name
var _ xv1.Client
