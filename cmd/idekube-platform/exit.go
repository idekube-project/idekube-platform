package main

import (
	"errors"

	"github.com/idekube-project/idekube-platform/internal/bootstrap"
	"github.com/idekube-project/idekube-platform/internal/config"
)

const (
	exitFailure       = 1
	exitInvalidConfig = 2
	exitPluginFailure = 3
)

const exitCodesHelp = `Exit codes:
  0  success, or a graceful shutdown after SIGTERM or SIGINT
  1  any other failure, such as an unreachable database at startup or a failed migration
  2  invalid configuration: every problem is listed as <path>: <problem> (<hint>)
  3  plugin failure: an invalid plugins[] or observability.audit.sinks[] entry (plugins[i].config.<path>,
     PLUGIN_NOT_REGISTERED, ...) or a required plugin, such as the KeyProvider, that cannot start`

func exitCode(err error) int {
	var validation *config.ValidationError
	var plugins *bootstrap.PluginError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &plugins):
		return exitPluginFailure
	case errors.As(err, &validation):
		return exitInvalidConfig
	}
	return exitFailure
}
