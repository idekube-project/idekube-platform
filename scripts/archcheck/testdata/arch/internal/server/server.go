package server

import (
	"fixture.test/arch/internal/core/db"
	"fixture.test/arch/internal/core/runtime"
	_ "fixture.test/arch/plugins/runtime/fake"
)

func Assemble() *runtime.Service { return runtime.New(db.NewShardLeaseStore()) }
