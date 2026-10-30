// Command protocheck validates a buf image (FileDescriptorSet) against the platform's proto rules that buf lint cannot express.
package main

import (
	"errors"
	"fmt"
	"os"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/types/descriptorpb"

	"github.com/idekube-project/idekube-platform/internal/apiannotations"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: protocheck <buf-image.binpb>")
	}
	image, err := os.ReadFile(args[0])
	if err != nil {
		return fmt.Errorf("read image: %w", err)
	}
	var set descriptorpb.FileDescriptorSet
	if err := proto.Unmarshal(image, &set); err != nil {
		return fmt.Errorf("decode image %s: %w", args[0], err)
	}
	files, err := protodesc.NewFiles(&set)
	if err != nil {
		return fmt.Errorf("build descriptors from %s: %w", args[0], err)
	}
	if err := apiannotations.ValidateAuthorization(files); err != nil {
		return fmt.Errorf("authorization declarations:\n%w", err)
	}
	return nil
}
