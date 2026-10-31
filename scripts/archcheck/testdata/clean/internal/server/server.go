package server

import (
	"fixture.test/clean/internal/core/db"
	"fixture.test/clean/internal/core/runtime"
	_ "fixture.test/clean/internal/gen/idekube/plugin/x/v1/xv1plugin"
)

func Assemble() *runtime.Service { return runtime.New(db.NewShardLeaseStore(), nil) }
