package api

import "github.com/idekube-project/idekube-platform/backend/core/settings"

// LogSettings say how much the server logs; they change without a restart.
type LogSettings struct {
	Level         string `json:"level" enum:",debug,info,warn,error" doc:"Overrides the level the deployment starts with; empty keeps it."`
	AccessLog     string `json:"access_log" enum:"off,errors,all" doc:"Which API requests are logged: none, failed and slow ones, or all."`
	SlowRequestMS int    `json:"slow_request_ms" minimum:"0" doc:"A request taking longer is logged as slow; 0 never is."`
}

var Logging = settings.New("logging", "Logging", func() LogSettings {
	return LogSettings{AccessLog: "errors", SlowRequestMS: 2000}
})

// LogLevel is the level the logging settings ask for, for logging.Setup.
func LogLevel() string { return Logging.Get().Level }
