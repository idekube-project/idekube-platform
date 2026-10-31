package devcluster

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var unsafeFileChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// CollectLogs writes the state of the namespace, the logs of each of its pods (and of their previous containers when
// they restarted), and the output of the test's port-forwards to dir.
func (c *Cluster) CollectLogs(t testing.TB, dir string) {
	t.Helper()
	if err := c.collectLogs(context.Background(), dir); err != nil {
		t.Errorf("devcluster: collect logs into %s: %v", dir, err)
	}
}

// collectOnFailure runs in a cleanup, when the test's context is already canceled.
func (c *Cluster) collectOnFailure(t testing.TB) {
	t.Helper()
	dir := c.config.ArtifactsDir
	if dir == "" {
		var err error
		if dir, err = os.MkdirTemp("", "idekube-e2e-"); err != nil {
			t.Errorf("devcluster: create a directory for the logs: %v", err)
			return
		}
	}
	dir = filepath.Join(dir, unsafeFileChars.ReplaceAllString(t.Name(), "_"))
	c.CollectLogs(t, dir)
	t.Logf("devcluster: pod logs and cluster state of the failed test are in %s", dir)
}

func (c *Cluster) collectLogs(ctx context.Context, dir string) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	var problems []error
	write := func(name string, data []byte) {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			problems = append(problems, err)
		}
	}
	state, err := c.run(ctx, true, "get", "deployments,pods,services,endpointslices,events", "--output", "wide")
	if err != nil {
		problems = append(problems, err)
	}
	write("namespace.txt", state)

	list, err := c.run(ctx, true, "get", "pods", "--output", "json")
	if err != nil {
		return errors.Join(append(problems, err)...)
	}
	pods, err := parsePods(list)
	if err != nil {
		return errors.Join(append(problems, err)...)
	}
	for _, pod := range pods {
		logs, err := c.run(ctx, true, "logs", "pod/"+pod.Name, "--all-containers", "--prefix", "--timestamps")
		if err != nil {
			problems = append(problems, err)
		}
		write(pod.Name+".log", logs)
		if pod.Restarts > 0 {
			previous, err := c.run(ctx, true, "logs", "pod/"+pod.Name, "--all-containers", "--prefix", "--timestamps", "--previous")
			if err != nil {
				problems = append(problems, err)
			}
			write(pod.Name+".previous.log", previous)
		}
	}

	c.mu.Lock()
	var forwards strings.Builder
	for _, pf := range c.forwards {
		fmt.Fprintf(&forwards, "=== kubectl port-forward %s %s (local %s)\n%s\n", pf.target, pf.port, pf.local, pf.output)
	}
	c.mu.Unlock()
	write("port-forwards.log", []byte(forwards.String()))
	return errors.Join(problems...)
}
