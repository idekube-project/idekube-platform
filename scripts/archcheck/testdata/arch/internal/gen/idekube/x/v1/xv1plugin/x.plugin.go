package xv1plugin

import (
	"fixture.test/arch/internal/core/iam"
	"fixture.test/arch/internal/core/plugin"
	xv1 "fixture.test/arch/internal/gen/idekube/x/v1"
)

var _ = plugin.Name
var _ = iam.Name
var _ xv1.Message
