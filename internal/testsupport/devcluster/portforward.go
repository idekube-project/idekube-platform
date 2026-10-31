package devcluster

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"time"
)

const forwardOutputLines = 50

var forwardingPattern = regexp.MustCompile(`^Forwarding from 127\.0\.0\.1:(\d+) -> `)

// portForward is one kubectl port-forward process; its reader goroutines own the pipes, and done closes after they
// drained them and the process was reaped.
type portForward struct {
	target  string
	port    string
	local   string
	cancel  context.CancelFunc
	done    chan struct{}
	waitErr error
	output  *tail
}

func (c *Cluster) startPortForward(target, port string) (*portForward, error) {
	ctx, cancel := context.WithCancel(context.Background())
	cmd := c.command(ctx, true, "port-forward", "--address", "127.0.0.1", target, ":"+port)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("devcluster: start kubectl port-forward %s %s: %w", target, port, err)
	}
	pf := &portForward{target: target, port: port, cancel: cancel, done: make(chan struct{}), output: &tail{limit: forwardOutputLines}}
	ports := make(chan string, 1)
	var readers sync.WaitGroup
	readers.Go(func() {
		pf.output.scan(stdout, func(line string) {
			if match := forwardingPattern.FindStringSubmatch(line); match != nil {
				select {
				case ports <- match[1]:
				default:
				}
			}
		})
	})
	readers.Go(func() { pf.output.scan(stderr, nil) })
	go func() {
		readers.Wait()
		pf.waitErr = cmd.Wait()
		close(pf.done)
	}()

	timer := time.NewTimer(c.config.Timeout)
	defer timer.Stop()
	select {
	case pf.local = <-ports:
		return pf, nil
	case <-pf.done:
		exit := pf.waitErr
		if exit == nil {
			exit = errors.New("exit status 0")
		}
		return nil, fmt.Errorf("devcluster: kubectl port-forward %s %s exited before forwarding (%w):\n%s", target, port, exit, pf.output)
	case <-timer.C:
		pf.close()
		return nil, fmt.Errorf("devcluster: kubectl port-forward %s %s did not forward within %s:\n%s", target, port, c.config.Timeout, pf.output)
	}
}

func (pf *portForward) baseURL() string {
	return "http://127.0.0.1:" + pf.local
}

func (pf *portForward) alive() bool {
	select {
	case <-pf.done:
		return false
	default:
		return true
	}
}

func (pf *portForward) close() {
	pf.cancel()
	<-pf.done
}

// tail keeps the last lines a process wrote, for failure messages.
type tail struct {
	mu    sync.Mutex
	limit int
	lines []string
}

func (t *tail) scan(r io.Reader, onLine func(string)) {
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := scanner.Text()
		t.mu.Lock()
		t.lines = append(t.lines, line)
		if len(t.lines) > t.limit {
			t.lines = t.lines[len(t.lines)-t.limit:]
		}
		t.mu.Unlock()
		if onLine != nil {
			onLine(line)
		}
	}
	if err := scanner.Err(); err != nil {
		t.mu.Lock()
		t.lines = append(t.lines, "devcluster: reading the output failed: "+err.Error())
		t.mu.Unlock()
		// Keep draining, or the process blocks on a full pipe.
		_, _ = io.Copy(io.Discard, r)
	}
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.Join(t.lines, "\n")
}
