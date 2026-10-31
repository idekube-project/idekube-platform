// Command prdprotocheck checks the proto blocks of the design baseline's interfaces.md files: every message or enum
// named in an RPC signature, a field type, or an extend target, except RPC wrappers named *Request or *Response, is
// defined in some module's proto block, in the proto/ tree (the buf image), or in google.protobuf, and a type of
// another package is written with its fully qualified name. Gap kinds:
//
//   - undefined: the type is defined nowhere.
//   - unqualified: the type is not visible from the referencing scope, but another package defines it.
//   - placeholder: an RPC signature has "..." instead of a message.
//   - duplicate: two proto blocks define the same full name.
//
// A block without a package statement belongs to idekube.<module>.v1, where <module> is the directory of its
// interfaces.md, renamed by -module <dir>=<module>. Protocol frames are the types reachable from the RPCs of the
// services in -frame-packages; a gap in a protocol frame always fails. Any other gap fails unless the baseline lists
// it, and a baseline entry that no longer occurs fails as well, so the baseline only shrinks.
//
// Usage: prdprotocheck -image <buf-image.binpb> -baseline <file> -frame-packages <pkg,...> [-module <dir>=<module>]... [-v] <interfaces.md> [<interfaces.md>]
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
)

const (
	exitViolations = 1
	exitUsage      = 2

	usage = "usage: prdprotocheck -image <buf-image.binpb> -baseline <file> -frame-packages <pkg,...> [-module <dir>=<module>]... [-v] <interfaces.md> [<interfaces.md>]"
)

func main() {
	code, err := run(os.Args[1:], os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, "prdprotocheck:", err)
	}
	os.Exit(code)
}

type moduleNames map[string]string

func (m moduleNames) String() string { return fmt.Sprint(map[string]string(m)) }

func (m moduleNames) Set(value string) error {
	dir, module, ok := strings.Cut(value, "=")
	if !ok || dir == "" || module == "" {
		return fmt.Errorf("want <dir>=<module>, got %q", value)
	}
	m[dir] = module
	return nil
}

func run(args []string, stdout io.Writer) (int, error) {
	flags := flag.NewFlagSet("prdprotocheck", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	image := flags.String("image", "", "buf image of the proto/ tree")
	baselinePath := flags.String("baseline", "", "file of known gaps")
	framePackages := flags.String("frame-packages", "", "comma-separated packages whose services are wire protocols")
	modules := moduleNames{}
	flags.Var(modules, "module", "<dir>=<module>: the module of a subsystem directory whose name differs (repeatable)")
	verbose := flags.Bool("v", false, "list every gap, known ones included, and the undefined *Request/*Response frames")
	if err := flags.Parse(args); err != nil {
		return exitUsage, fmt.Errorf("%w\n%s", err, usage)
	}
	var frames []string
	for pkg := range strings.SplitSeq(*framePackages, ",") {
		if pkg = strings.TrimSpace(pkg); pkg != "" {
			frames = append(frames, pkg)
		}
	}
	if *image == "" || *baselinePath == "" || len(frames) == 0 || flags.NArg() == 0 {
		return exitUsage, errors.New(usage)
	}
	doc, err := parseDocs(flags.Args(), modules)
	if err != nil {
		return exitViolations, err
	}
	tree, err := loadImage(*image)
	if err != nil {
		return exitViolations, err
	}
	result, err := analyze(doc, newKnownTypes(doc, tree), frames)
	if err != nil {
		return exitViolations, err
	}
	knownGaps, err := readBaseline(*baselinePath)
	if err != nil {
		return exitViolations, err
	}
	v := knownGaps.judge(result.gaps)
	if err := report(stdout, knownGaps, v, result, *verbose); err != nil {
		return exitViolations, fmt.Errorf("write report: %w", err)
	}
	if v.failed() {
		return exitViolations, errors.New("the proto blocks fail the proto criterion; see the findings above")
	}
	return 0, nil
}

func parseDocs(paths []string, modules moduleNames) (*document, error) {
	doc := newDocument()
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		dir := filepath.Base(filepath.Dir(path))
		module := dir
		if name, ok := modules[dir]; ok {
			module = name
		}
		blocks, err := extractBlocks(path, dir, content)
		if err != nil {
			return nil, err
		}
		for _, b := range blocks {
			if err := doc.parseBlock(b, "idekube."+module+".v1"); err != nil {
				return nil, err
			}
		}
	}
	return doc, nil
}

func loadImage(path string) (*protoregistry.Files, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read image: %w", err)
	}
	var set descriptorpb.FileDescriptorSet
	if err := proto.Unmarshal(raw, &set); err != nil {
		return nil, fmt.Errorf("decode image %s: %w", path, err)
	}
	files, err := protodesc.NewFiles(&set)
	if err != nil {
		return nil, fmt.Errorf("build descriptors from %s: %w", path, err)
	}
	return files, nil
}

// reportWriter keeps the first write error so that the report reads as a list of prints.
type reportWriter struct {
	w   io.Writer
	err error
}

func (r *reportWriter) printf(format string, args ...any) {
	if r.err == nil {
		_, r.err = fmt.Fprintf(r.w, format, args...)
	}
}

func report(w io.Writer, knownGaps baseline, v verdict, result analysis, verbose bool) error {
	out := &reportWriter{w: w}
	for _, g := range v.frames {
		out.printGap(g, "protocol frame")
	}
	for _, g := range v.added {
		out.printGap(g, "not in baseline")
	}
	for _, key := range v.stale {
		out.printf("%s:%d: stale baseline entry %q: the gap no longer occurs; delete the line\n", knownGaps.path, knownGaps.entries[key], key)
	}
	if verbose {
		for _, g := range v.known {
			out.printGap(g, "known")
		}
		for _, ref := range result.excludedFrames {
			out.printf("%s:%d: [info] protocol frame %s is not defined (%s); *Request/*Response types are outside the criterion\n",
				ref.file, ref.line, ref.name, ref.site)
		}
	}
	out.printf("prdprotocheck: %d gap(s) in protocol frames, %d gap(s) not in the baseline, %d stale baseline entr(ies), %d known gap(s)\n",
		len(v.frames), len(v.added), len(v.stale), len(v.known))
	return out.err
}

func (r *reportWriter) printGap(g *gap, status string) {
	for _, s := range g.sites {
		r.printf("%s:%d: [%s] %s: %s (%s)\n", s.file, s.line, g.kind, status, g.describe(), s.text)
	}
}

func (g *gap) describe() string {
	var text string
	switch g.kind {
	case gapUndefined:
		text = fmt.Sprintf("%s, referenced in %s, is defined in no proto block, in proto/, or in google.protobuf", g.name, g.pkg)
	case gapUnqualified:
		text = fmt.Sprintf("%s is not visible from %s; write the fully qualified name", g.name, g.pkg)
	case gapPlaceholder:
		text = fmt.Sprintf("rpc %s.%s has \"...\" instead of a message", g.pkg, g.name)
	default:
		text = fmt.Sprintf("%s.%s is defined more than once", g.pkg, g.name)
	}
	if g.detail != "" {
		text += "; " + g.detail
	}
	return text
}
