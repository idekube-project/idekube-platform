package main

import (
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode"

	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"github.com/idekube-project/idekube-platform/internal/apiannotations"
)

const (
	ruleSecretContainment = "secret-containment"

	// Every outbox event payload of a module is declared in proto/idekube/<module>/v1/events.proto.
	eventsFileName = "events.proto"
)

type persistedRoot struct {
	message protoreflect.MessageDescriptor
	reason  string
}

// checkSecretContainment reports, for every persisted message, each secret field it reaches through message-typed
// fields (map values and oneof members included). The finding sits on the root's field that leads to the secret.
func checkSecretContainment(files *protoregistry.Files, listed []protoreflect.FullName) ([]finding, []string) {
	roots, findings, notes := persistedRoots(files, listed)
	for _, root := range roots {
		for _, chain := range secretChains(root.message) {
			secret := chain[len(chain)-1]
			findings = append(findings, newFinding(chain[0], ruleSecretContainment, fmt.Sprintf(
				"persisted message %s (%s) reaches secret field %s via %s; keep (idekube.secret) fields out of persisted messages and read the secret from its owner's encrypted store",
				root.message.FullName(), root.reason, secret.FullName(), chainString(root.message, chain))))
		}
	}
	return findings, notes
}

func persistedRoots(files *protoregistry.Files, listed []protoreflect.FullName) ([]persistedRoot, []finding, []string) {
	var roots []persistedRoot
	seen := map[protoreflect.FullName]bool{}
	for _, file := range platformFiles(files) {
		if path.Base(file.Path()) != eventsFileName {
			continue
		}
		for _, message := range messagesOf(file) {
			seen[message.FullName()] = true
			roots = append(roots, persistedRoot{message: message, reason: "declared in " + eventsFileName})
		}
	}
	var findings []finding
	var notes []string
	for _, name := range listed {
		desc, err := files.FindDescriptorByName(name)
		if err != nil {
			if pkgFile := firstFileOfEnclosingPackage(files, name); pkgFile != nil {
				findings = append(findings, finding{file: pkgFile.Path(), rule: ruleSecretContainment, message: fmt.Sprintf(
					"persisted message %s is listed in -persisted-messages but package %s does not define it; update the list", name, pkgFile.Package())})
			} else {
				notes = append(notes, fmt.Sprintf("persisted message %s is not checked yet: no file declares its package", name))
			}
			continue
		}
		message, isMessage := desc.(protoreflect.MessageDescriptor)
		if !isMessage {
			findings = append(findings, newFinding(desc, ruleSecretContainment, fmt.Sprintf(
				"%s is listed in -persisted-messages but is not a message", name)))
			continue
		}
		if !seen[name] {
			seen[name] = true
			roots = append(roots, persistedRoot{message: message, reason: "listed in -persisted-messages"})
		}
	}
	return roots, findings, notes
}

// firstFileOfEnclosingPackage returns the first file of name's package, or nil when no file declares it. The package
// is the run of leading lower-case components: buf lint keeps packages lower_snake_case and messages PascalCase.
func firstFileOfEnclosingPackage(files *protoregistry.Files, name protoreflect.FullName) protoreflect.FileDescriptor {
	var components []string
	for component := range strings.SplitSeq(string(name), ".") {
		if component == "" || !unicode.IsLower(rune(component[0])) {
			break
		}
		components = append(components, component)
	}
	var first protoreflect.FileDescriptor
	files.RangeFilesByPackage(protoreflect.FullName(strings.Join(components, ".")), func(file protoreflect.FileDescriptor) bool {
		if first == nil || file.Path() < first.Path() {
			first = file
		}
		return true
	})
	return first
}

// secretChains returns, for each secret field reachable from root, the shortest chain of fields that leads to it.
// Secret fields are not descended into: the chain to the outermost secret is the finding.
func secretChains(root protoreflect.MessageDescriptor) [][]protoreflect.FieldDescriptor {
	type hop struct {
		message protoreflect.MessageDescriptor
		via     []protoreflect.FieldDescriptor
	}
	visited := map[protoreflect.FullName]bool{root.FullName(): true}
	queue := []hop{{message: root}}
	var chains [][]protoreflect.FieldDescriptor
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		fields := current.message.Fields()
		for i := range fields.Len() {
			field := fields.Get(i)
			chain := append(slices.Clip(current.via), field)
			if apiannotations.IsSecret(field) {
				chains = append(chains, chain)
				continue
			}
			if next := field.Message(); next != nil && !visited[next.FullName()] {
				visited[next.FullName()] = true
				queue = append(queue, hop{message: next, via: chain})
			}
		}
	}
	return chains
}

func chainString(root protoreflect.MessageDescriptor, chain []protoreflect.FieldDescriptor) string {
	parts := []string{string(root.Name())}
	for _, field := range chain {
		parts = append(parts, string(field.Name()))
	}
	return strings.Join(parts, ".")
}
