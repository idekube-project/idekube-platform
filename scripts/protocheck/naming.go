package main

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

const (
	ruleAcronymCasing = "acronym-casing"
	ruleScopePosition = "scope-position"
	ruleScopeSplit    = "scope-split"

	// Title-case spellings of the initialisms that keep one casing; checkAcronymCasing skips matches that a
	// lower-case letter continues into another word (Identity, Patch, Path), allowing one plural s.
	mixedCaseAcronymPattern = `Ide|Ssh|Pat|Url`

	scopeMy       = "My"
	scopeTeam     = "Team"
	scopePlatform = "Platform"
)

func checkNaming(files *protoregistry.Files) []finding {
	acronym := regexp.MustCompile(mixedCaseAcronymPattern)
	var findings []finding
	for _, file := range platformFiles(files) {
		named := []protoreflect.Descriptor{}
		services := file.Services()
		for i := range services.Len() {
			service := services.Get(i)
			named = append(named, service)
			methods := service.Methods()
			for j := range methods.Len() {
				named = append(named, methods.Get(j))
				findings = append(findings, checkScopePosition(methods.Get(j))...)
			}
		}
		for _, message := range messagesOf(file) {
			named = append(named, message)
			named = appendEnums(named, message.Enums())
		}
		named = appendEnums(named, file.Enums())
		for _, desc := range named {
			findings = append(findings, checkAcronymCasing(acronym, desc)...)
		}
	}
	return append(findings, checkScopeSplit(files)...)
}

func appendEnums(named []protoreflect.Descriptor, enums protoreflect.EnumDescriptors) []protoreflect.Descriptor {
	for i := range enums.Len() {
		named = append(named, enums.Get(i))
	}
	return named
}

func checkAcronymCasing(acronym *regexp.Regexp, desc protoreflect.Descriptor) []finding {
	name := string(desc.Name())
	var findings []finding
	for _, match := range acronym.FindAllStringIndex(name, -1) {
		end := match[1]
		if end < len(name) && name[end] == 's' {
			end++
		}
		if end < len(name) && unicode.IsLower(rune(name[end])) {
			continue
		}
		mixed := name[match[0]:end]
		upper := strings.ToUpper(name[match[0]:match[1]])
		findings = append(findings, newFinding(desc, ruleAcronymCasing, fmt.Sprintf(
			"%s name %s spells %s as %q; initialisms keep one casing in generated names, write %q",
			kindOf(desc), name, upper, mixed, upper+name[match[1]:end])))
	}
	return findings
}

func kindOf(desc protoreflect.Descriptor) string {
	switch desc.(type) {
	case protoreflect.ServiceDescriptor:
		return "service"
	case protoreflect.MethodDescriptor:
		return "RPC"
	case protoreflect.EnumDescriptor:
		return "enum"
	default:
		return "message"
	}
}

func checkScopePosition(method protoreflect.MethodDescriptor) []finding {
	words := splitWords(string(method.Name()))
	var findings []finding
	for i, word := range words {
		misplaced := (word == scopeMy || word == scopePlatform) && i != 1
		nounless := word == scopeMy && i == 1 && len(words) == 2
		if misplaced || nounless {
			findings = append(findings, newFinding(method, ruleScopePosition, fmt.Sprintf(
				"RPC %s uses the scope word %s as word %d of %d; scope-split RPCs are named <Verb><My|Team|Platform><Noun>",
				method.Name(), word, i+1, len(words))))
		}
	}
	return findings
}

// checkScopeSplit reports unscoped RPCs whose <Verb><Noun> also exists as <Verb><Scope><Noun> in the same package.
func checkScopeSplit(files *protoregistry.Files) []finding {
	type packageRPCs struct {
		scoped   map[string][]string
		unscoped []protoreflect.MethodDescriptor
	}
	packages := map[protoreflect.FullName]*packageRPCs{}
	var order []protoreflect.FullName
	for _, file := range platformFiles(files) {
		rpcs := packages[file.Package()]
		if rpcs == nil {
			rpcs = &packageRPCs{scoped: map[string][]string{}}
			packages[file.Package()] = rpcs
			order = append(order, file.Package())
		}
		services := file.Services()
		for i := range services.Len() {
			methods := services.Get(i).Methods()
			for j := range methods.Len() {
				method := methods.Get(j)
				if unscoped, ok := withoutScope(string(method.Name())); ok {
					rpcs.scoped[unscoped] = append(rpcs.scoped[unscoped], string(method.Name()))
				} else {
					rpcs.unscoped = append(rpcs.unscoped, method)
				}
			}
		}
	}
	var findings []finding
	for _, pkg := range order {
		rpcs := packages[pkg]
		for _, method := range rpcs.unscoped {
			siblings := rpcs.scoped[string(method.Name())]
			if len(siblings) == 0 {
				continue
			}
			words := splitWords(string(method.Name()))
			findings = append(findings, newFinding(method, ruleScopeSplit, fmt.Sprintf(
				"RPC %s is split by scope (%s in package %s); name it %s<My|Team|Platform>%s",
				method.Name(), strings.Join(siblings, ", "), pkg, words[0], strings.TrimPrefix(string(method.Name()), words[0]))))
		}
	}
	return findings
}

// withoutScope turns <Verb><My|Team|Platform><Noun> into <Verb><Noun>.
func withoutScope(name string) (string, bool) {
	words := splitWords(name)
	if len(words) < 3 {
		return "", false
	}
	switch words[1] {
	case scopeMy, scopeTeam, scopePlatform:
		return words[0] + strings.Join(words[2:], ""), true
	}
	return "", false
}

// splitWords splits a PascalCase name into words whose concatenation is the name: a word starts at an upper-case
// letter after a lower-case letter or digit, and at the last upper-case letter of a run followed by a lower-case one.
func splitWords(name string) []string {
	runes := []rune(name)
	var words []string
	start := 0
	for i := 1; i < len(runes); i++ {
		previous, current := runes[i-1], runes[i]
		if !unicode.IsUpper(current) {
			continue
		}
		afterLower := unicode.IsLower(previous) || unicode.IsDigit(previous)
		endsRun := unicode.IsUpper(previous) && i+1 < len(runes) && unicode.IsLower(runes[i+1])
		if afterLower || endsRun {
			words = append(words, string(runes[start:i]))
			start = i
		}
	}
	return append(words, string(runes[start:]))
}
