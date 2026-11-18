package template

import (
	"embed"
	"strings"
	"sync"

	"github.com/idekube-project/idekube-platform/backend/worker"
)

//go:embed examples/*.yaml
var exampleFiles embed.FS

// examples are templates to start from, in the order of their file names,
// which are <position>-<id>.yaml.
var examples = sync.OnceValue(func() []Example {
	entries, err := exampleFiles.ReadDir("examples")
	if err != nil {
		panic(err)
	}
	out := make([]Example, len(entries))
	for i, entry := range entries {
		source, err := exampleFiles.ReadFile("examples/" + entry.Name())
		if err != nil {
			panic(err)
		}
		_, id, _ := strings.Cut(strings.TrimSuffix(entry.Name(), ".yaml"), "-")
		out[i] = Example{ID: id, Name: Parse(string(source), worker.DefaultConfig()).Spec.Name, Source: string(source)}
	}
	return out
})
