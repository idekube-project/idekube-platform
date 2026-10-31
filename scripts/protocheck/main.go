// Command protocheck validates a buf image (FileDescriptorSet) against the platform's proto rules that buf lint cannot
// express. Every finding names its rule:
//
//   - authz: every RPC of a non-plugin idekube service declares exactly one authorization, a method permission xor a
//     service principal.
//   - secret-containment: no field marked (idekube.secret) is reachable from a persisted message. Persisted messages
//     are every message declared in a file named events.proto (outbox event payloads) and the messages listed in
//     -persisted-messages. A listed message is checked once its package exists in the image; a listed name that is
//     missing from an existing package is a finding.
//   - acronym-casing: the service, RPC, message, and enum names of idekube packages spell the initialisms IDE, SSH,
//     PAT, and URL in upper case only (ListIDERules, never ListIdeRules).
//   - scope-position: the scope words My and Platform appear in an RPC name only right after the verb, followed by a
//     noun: <Verb><My|Team|Platform><Noun>.
//   - scope-split: a package with <Verb><My|Team|Platform><Noun> RPCs has no unscoped <Verb><Noun> RPC.
//
// Usage: protocheck [-persisted-messages <full.Name,...>] <buf-image.binpb>
package main

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
)

const (
	exitViolations = 1
	exitUsage      = 2

	usage = "usage: protocheck [-persisted-messages <full.Name,...>] <buf-image.binpb>"
)

func main() {
	code, err := run(os.Args[1:], os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, "protocheck:", err)
	}
	os.Exit(code)
}

func run(args []string, stdout io.Writer) (int, error) {
	flags := flag.NewFlagSet("protocheck", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	persisted := flags.String("persisted-messages", "", "comma-separated full names of messages persisted outside events.proto files")
	if err := flags.Parse(args); err != nil {
		return exitUsage, fmt.Errorf("%w\n%s", err, usage)
	}
	if flags.NArg() != 1 {
		return exitUsage, errors.New(usage)
	}
	files, err := loadImage(flags.Arg(0))
	if err != nil {
		return exitViolations, err
	}
	var listed []protoreflect.FullName
	for name := range strings.SplitSeq(*persisted, ",") {
		if name = strings.TrimSpace(name); name != "" {
			if !protoreflect.FullName(name).IsValid() {
				return exitUsage, fmt.Errorf("-persisted-messages: %q is not a full proto name", name)
			}
			listed = append(listed, protoreflect.FullName(name))
		}
	}
	findings, notes := check(files, listed)
	for _, note := range notes {
		if _, err := fmt.Fprintln(stdout, "note:", note); err != nil {
			return exitViolations, err
		}
	}
	for _, f := range findings {
		if _, err := fmt.Fprintln(stdout, f); err != nil {
			return exitViolations, err
		}
	}
	if len(findings) > 0 {
		return exitViolations, fmt.Errorf("%d violation(s)", len(findings))
	}
	return 0, nil
}

func loadImage(path string) (*protoregistry.Files, error) {
	image, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read image: %w", err)
	}
	var set descriptorpb.FileDescriptorSet
	if err := proto.Unmarshal(image, &set); err != nil {
		return nil, fmt.Errorf("decode image %s: %w", path, err)
	}
	files, err := protodesc.NewFiles(&set)
	if err != nil {
		return nil, fmt.Errorf("build descriptors from %s: %w", path, err)
	}
	return files, nil
}

// check runs every rule and returns the findings in file order, plus notes about listed persisted messages that are
// not checked yet because their package does not exist.
func check(files *protoregistry.Files, persisted []protoreflect.FullName) ([]finding, []string) {
	findings := checkAuthorization(files)
	secretFindings, notes := checkSecretContainment(files, persisted)
	findings = append(findings, secretFindings...)
	findings = append(findings, checkNaming(files)...)
	slices.SortFunc(findings, compareFindings)
	return findings, notes
}

type finding struct {
	file    string
	line    int // 1-based; 0 when the image carries no source info for the element
	column  int
	rule    string
	message string
}

func newFinding(desc protoreflect.Descriptor, rule, message string) finding {
	f := finding{file: desc.ParentFile().Path(), rule: rule, message: message}
	if location := desc.ParentFile().SourceLocations().ByDescriptor(desc); location.Path != nil {
		f.line, f.column = location.StartLine+1, location.StartColumn+1
	}
	return f
}

func (f finding) String() string {
	position := f.file
	if f.line > 0 {
		position = fmt.Sprintf("%s:%d:%d", f.file, f.line, f.column)
	}
	return fmt.Sprintf("%s: [%s] %s", position, f.rule, f.message)
}

func compareFindings(a, b finding) int {
	return cmp.Or(
		strings.Compare(a.file, b.file),
		cmp.Compare(a.line, b.line),
		cmp.Compare(a.column, b.column),
		strings.Compare(a.rule, b.rule),
		strings.Compare(a.message, b.message),
	)
}

// platformFiles returns the files of the idekube packages, sorted by path.
func platformFiles(files *protoregistry.Files) []protoreflect.FileDescriptor {
	var platform []protoreflect.FileDescriptor
	files.RangeFiles(func(file protoreflect.FileDescriptor) bool {
		if pkg := string(file.Package()); pkg == "idekube" || strings.HasPrefix(pkg, "idekube.") {
			platform = append(platform, file)
		}
		return true
	})
	slices.SortFunc(platform, func(a, b protoreflect.FileDescriptor) int { return strings.Compare(a.Path(), b.Path()) })
	return platform
}

// messagesOf returns the messages declared in a file, nested ones included, without synthetic map entries.
func messagesOf(file protoreflect.FileDescriptor) []protoreflect.MessageDescriptor {
	var all []protoreflect.MessageDescriptor
	var walk func(protoreflect.MessageDescriptors)
	walk = func(messages protoreflect.MessageDescriptors) {
		for i := range messages.Len() {
			message := messages.Get(i)
			if message.IsMapEntry() {
				continue
			}
			all = append(all, message)
			walk(message.Messages())
		}
	}
	walk(file.Messages())
	return all
}
