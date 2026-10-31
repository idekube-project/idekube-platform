// Command protoc-gen-idekube-plugin is the buf plugin that generates extension-point bindings and specs.
package main

import (
	"google.golang.org/protobuf/compiler/protogen"

	"github.com/idekube-project/idekube-platform/scripts/protoc-gen-idekube-plugin/plugingen"
)

func main() {
	protogen.Options{}.Run(plugingen.Generate)
}
