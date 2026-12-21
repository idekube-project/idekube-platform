package template

import (
	"reflect"
	"strings"
	"testing"

	"github.com/idekube-project/idekube-platform/backend/worker"
)

// offers is what the workers offer in a test; tests that need more set it.
var offers = worker.DefaultConfig()

func problemsOf(t *testing.T, source string) map[string]Problem {
	t.Helper()
	out := map[string]Problem{}
	for _, p := range Parse(source, offers).Problems {
		out[p.Path] = p
	}
	return out
}

func TestTheExamplesReadWithoutProblems(t *testing.T) {
	if len(examples()) < 5 {
		t.Fatalf("got %d examples", len(examples()))
	}
	for _, example := range examples() {
		parsed := Parse(example.Source, offers)
		if len(parsed.Problems) > 0 {
			t.Errorf("%s: %+v", example.ID, parsed.Problems)
		}
		if example.Name == "" || len(parsed.Spec.Endpoints) == 0 {
			t.Errorf("%s: %+v", example.ID, parsed.Spec)
		}
	}
}

func TestAMinimalDocumentGetsTheDefaults(t *testing.T) {
	parsed := Parse("name: Tiny\nimage: nginx\n", offers)
	if err := parsed.Err(); err != nil {
		t.Fatal(err)
	}
	spec := parsed.Spec
	if spec.Port != 80 || spec.Home != "/home/idekube" || spec.Health != "/health" {
		t.Errorf("got %+v", spec)
	}
	want := Resources{CPUm: 2000, MemoryMB: 4096, StorageMB: 10240, Accelerators: []string{}}
	if !reflect.DeepEqual(spec.Resources, want) {
		t.Errorf("got %+v, want %+v", spec.Resources, want)
	}
	if spec.Env == nil || spec.Endpoints == nil || spec.Tags == nil {
		t.Error("lists and maps are never null")
	}
}

func TestQuantitiesReadAsKubernetesWritesThem(t *testing.T) {
	spec := Parse(`
name: q
image: nginx
resources: {cpu: 500m, memory: 1.5Gi, storage: "1G", shm: 64Mi, accelerator: {class: nvidia}}
`, offers).Spec
	want := Resources{
		CPUm: 500, MemoryMB: 1536, StorageMB: 954, ShmMB: 64, Accelerator: "nvidia", Accelerators: []string{"nvidia"}, GPU: 1,
	}
	if !reflect.DeepEqual(spec.Resources, want) {
		t.Errorf("got %+v, want %+v", spec.Resources, want)
	}
}

func TestProblemsAreLocated(t *testing.T) {
	problems := problemsOf(t, `name: Broken
image: nginx
port: "eighty"
resources:
  cpu: 2
  memory: 4096
endpoints:
  - name: A
    path: /a
  - name: A
    path: b
`)
	for path, line := range map[string]int{"port": 3, "endpoints.1.path": 11} {
		if p, ok := problems[path]; !ok || p.Line != line || p.Severity != "error" {
			t.Errorf("%s: got %+v, want an error on line %d", path, p, line)
		}
	}
}

func TestSemanticProblemsAreLocated(t *testing.T) {
	problems := problemsOf(t, `name: Broken
image: "not an image!"
env:
  "1 BAD": x
resources:
  memory: 4096
endpoints:
  - name: A
    path: /a
  - name: A
    path: /a
  - name: B
    path: /ssh
    protocol: ssh
  - name: C
    path: /ssh2
    protocol: ssh
`)
	for path, line := range map[string]int{
		"image": 2, "env.1 BAD": 4, "resources.memory": 6, "endpoints.1.name": 10, "endpoints.1.path": 11,
		"endpoints.3.protocol": 17,
	} {
		if p, ok := problems[path]; !ok || p.Line != line {
			t.Errorf("%s: got %+v, want a problem on line %d", path, p, line)
		}
	}
	if !strings.Contains(problems["resources.memory"].Message, "without a unit") {
		t.Errorf("a bare number is bytes, and the message says so: %q", problems["resources.memory"].Message)
	}
}

func TestUnknownFieldsAreWarnedAboutAndKept(t *testing.T) {
	parsed := Parse(`name: Extra
image: nginx
taks: [build]
x-plugin: {anything: true}
resources:
  cpus: 4
`, offers)
	if err := parsed.Err(); err != nil {
		t.Fatal(err)
	}
	warnings := map[string]int{}
	for _, p := range parsed.Problems {
		if p.Severity == "warning" {
			warnings[p.Path] = p.Line
		}
	}
	if len(warnings) != 2 || warnings["taks"] != 3 || warnings["resources.cpus"] != 6 {
		t.Errorf("got %v", warnings)
	}
	if !strings.Contains(string(parsed.Document), `"x-plugin"`) || !strings.Contains(string(parsed.Document), `"taks"`) {
		t.Errorf("unknown fields are kept: %s", parsed.Document)
	}
}

func TestDocumentsThatAreNotTemplates(t *testing.T) {
	for source, want := range map[string]string{
		"":                  "empty",
		"- a\n- b\n":        "mapping",
		"name: [unclosed\n": "",
		"1: one\n":          "string",
	} {
		parsed := Parse(source, offers)
		if parsed.Err() == nil || !strings.Contains(parsed.Err().Error(), want) {
			t.Errorf("%q: got %v", source, parsed.Err())
		}
	}
}

func TestOnlyWhatTheClusterOffersMayBeAskedFor(t *testing.T) {
	cfg := worker.DefaultConfig()
	source := "name: n\nimage: nginx\nruntime: kata\nresources:\n  accelerator:\n    class: tpu\n"
	problems := problemsOf(t, source)
	if problems["runtime"].Line != 3 || problems["resources.accelerator.class"].Line != 6 {
		t.Errorf("got %+v", problems)
	}

	cfg.Runtimes = []string{"kata"}
	cfg.Accelerators = append(cfg.Accelerators, worker.AcceleratorClass{Name: "tpu", Resource: "google.com/tpu"})
	if err := Parse(source, cfg).Err(); err != nil {
		t.Errorf("offered now: %v", err)
	}
}

func TestStoredDocumentsDecodeWithoutTheirSource(t *testing.T) {
	parsed := Parse("name: n\nimage: nginx\nresources: {cpu: 1}\n", offers)
	spec, err := Decode(parsed.Document)
	if err != nil || spec.Resources.CPUm != 1000 {
		t.Fatalf("got %+v, %v", spec, err)
	}
	if _, err := Decode([]byte(`{"name": "n"}`)); err == nil {
		t.Error("a document without an image does not decode")
	}
}

func TestDevicesCanComeInTiers(t *testing.T) {
	cfg := worker.DefaultConfig()
	cfg.Accelerators = append(cfg.Accelerators, worker.AcceleratorClass{Name: "t4", Resource: "nvidia.com/gpu"})
	cfg.Networks = []string{"lab"}
	offers = cfg
	t.Cleanup(func() { offers = worker.DefaultConfig() })

	parsed := Parse("name: n\nimage: nginx\nnetworks: [lab]\nresources:\n  accelerator: {classes: [t4, nvidia], count: 0}\n", offers)
	if err := parsed.Err(); err != nil {
		t.Fatal(err)
	}
	r := parsed.Spec.Resources
	if r.Accelerator != "t4" || !reflect.DeepEqual(r.Accelerators, []string{"t4", "nvidia"}) || r.GPU != 0 {
		t.Errorf("got %+v", r)
	}
	if !reflect.DeepEqual(parsed.Spec.Networks, []string{"lab"}) {
		t.Errorf("got %v", parsed.Spec.Networks)
	}

	problems := problemsOf(t, `name: n
image: nginx
networks: [elsewhere]
resources:
  accelerator:
    classes: [t4, h100]
`)
	for path, line := range map[string]int{"networks.0": 3, "resources.accelerator.classes.1": 6} {
		if problems[path].Line != line {
			t.Errorf("%s: got %+v, want line %d", path, problems[path], line)
		}
	}
	if Parse("name: n\nimage: nginx\nresources: {accelerator: {count: 1}}\n", offers).Err() == nil {
		t.Error("an accelerator needs a class")
	}
	if problemsOf(t, "name: n\nimage: nginx\nresources:\n  accelerator: {class: a100, classes: [t4]}\n")["resources.accelerator.class"].Line != 4 {
		t.Error("the default class is one of the classes")
	}
}

func TestHomeMountPathValidation(t *testing.T) {
	for _, valid := range []string{"", "/home/idekube", "/workspace", "/data/work"} {
		parsed := Parse("name: n\nimage: nginx\nhome: \""+valid+"\"\n", offers)
		if err := parsed.Err(); err != nil {
			t.Errorf("home=%q: unexpected error: %v", valid, err)
		}
	}
	for _, invalid := range []string{
		"/", "/etc", "/etc/passwd", "/bin/sh", "/usr/local", "/proc/self",
		"/sys/fs", "/dev/shm", "/run/secrets", "/var/run/docker.sock", "/boot", "/root",
		"/home/idekube/", "/home/idekube/../etc", "/home/idekube,ro",
	} {
		parsed := Parse("name: n\nimage: nginx\nhome: \""+invalid+"\"\n", offers)
		if parsed.Err() == nil {
			t.Errorf("home=%q: expected validation error", invalid)
		}
	}
}

func TestRootTasksWarnAndDecode(t *testing.T) {
	source := `name: course
image: nginx
tasks:
  - name: copy-template
    init: cp -rn /home/idekube/template/. /home/idekube/workspace/
  - name: system-setup
    root: true
    init: mkdir -p /etc/idekube
    command: sleep infinity
`
	parsed := Parse(source, offers)
	if err := parsed.Err(); err != nil {
		t.Fatalf("root task warning must not block saving: %v", err)
	}
	if !parsed.Spec.HasRootTasks() {
		t.Fatal("HasRootTasks() = false, want true")
	}
	if len(parsed.Spec.Tasks) != 2 || parsed.Spec.Tasks[0].Root || !parsed.Spec.Tasks[1].Root {
		t.Fatalf("tasks = %+v", parsed.Spec.Tasks)
	}
	var rootWarn *Problem
	for i := range parsed.Problems {
		if parsed.Problems[i].Path == "tasks.1.root" {
			rootWarn = &parsed.Problems[i]
			break
		}
	}
	if rootWarn == nil || rootWarn.Severity != "warning" || rootWarn.Line != 7 {
		t.Fatalf("root warning = %+v, want warning at tasks.1.root line 7 (all: %+v)", rootWarn, parsed.Problems)
	}

	decoded, err := Decode(parsed.Document)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if !decoded.HasRootTasks() || !decoded.Tasks[1].Root || decoded.Tasks[0].Root {
		t.Fatalf("decoded tasks = %+v", decoded.Tasks)
	}

	plain := Parse("name: plain\nimage: nginx\ntasks:\n  - name: deps\n    init: echo ok\n", offers)
	if plain.Err() != nil || plain.Spec.HasRootTasks() || len(plain.Problems) != 0 {
		t.Fatalf("plain template: err=%v hasRoot=%v problems=%+v", plain.Err(), plain.Spec.HasRootTasks(), plain.Problems)
	}

	// A root task with neither init nor command is still rejected.
	empty := Parse("name: bad\nimage: nginx\ntasks:\n  - name: nope\n    root: true\n", offers)
	if empty.Err() == nil {
		t.Fatal("root task without init or command must fail validation")
	}
}

func TestTemplateExpansionAndRequiredLimits(t *testing.T) {
	const base = "name: test\nimage: nginx\n"
	for _, doc := range []string{
		"resources: {cpu: ''}",
		"resources: {memory: null}",
		"x-data: &data [*data]",
		"x-value: &v " + strings.Repeat("a", 1024) + "\nx-items: [" + strings.Repeat("*v,", 256) + "]",
		"x-value: " + strings.Repeat("<", 48000),
	} {
		if Parse(base+doc, offers).Err() == nil {
			t.Error("accepted an invalid resource or oversized document")
		}
	}
	if err := Parse(base+"x-value: &v hello\nenv: {TEXT: *v}", offers).Err(); err != nil {
		t.Fatal(err)
	}
}
