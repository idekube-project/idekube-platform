package version

import (
	"cmp"
	"runtime"
	"runtime/debug"
)

const unknown = "unknown"

// Set by the linker with -ldflags "-X <module>/internal/version.<name>=<value>".
//
//nolint:gochecknoglobals // linker-injected build metadata; never written at runtime
var (
	gitVersion   string
	gitCommit    string
	gitTreeState string
	buildDate    string
)

type Info struct {
	GitVersion   string
	GitCommit    string
	GitTreeState string
	BuildDate    string
	GoVersion    string
	Platform     string
}

// Get prefers linker-injected values and falls back to the VCS metadata the Go toolchain stamps into binaries built without ldflags.
func Get() Info {
	buildInfo, _ := debug.ReadBuildInfo()
	linked := Info{
		GitVersion:   gitVersion,
		GitCommit:    gitCommit,
		GitTreeState: gitTreeState,
		BuildDate:    buildDate,
	}
	return resolve(linked, buildInfo)
}

func resolve(linked Info, buildInfo *debug.BuildInfo) Info {
	stamped := fromBuildInfo(buildInfo)
	return Info{
		GitVersion:   cmp.Or(linked.GitVersion, stamped.GitVersion, unknown),
		GitCommit:    cmp.Or(linked.GitCommit, stamped.GitCommit, unknown),
		GitTreeState: cmp.Or(linked.GitTreeState, stamped.GitTreeState, unknown),
		// The VCS commit time is not a build date, so there is no fallback.
		BuildDate: cmp.Or(linked.BuildDate, unknown),
		GoVersion: runtime.Version(),
		Platform:  runtime.GOOS + "/" + runtime.GOARCH,
	}
}

func fromBuildInfo(buildInfo *debug.BuildInfo) Info {
	var info Info
	if buildInfo == nil {
		return info
	}
	if buildInfo.Main.Version != "(devel)" {
		info.GitVersion = buildInfo.Main.Version
	}
	for _, setting := range buildInfo.Settings {
		switch setting.Key {
		case "vcs.revision":
			info.GitCommit = setting.Value
		case "vcs.modified":
			info.GitTreeState = "clean"
			if setting.Value == "true" {
				info.GitTreeState = "dirty"
			}
		}
	}
	return info
}
