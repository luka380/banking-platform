//go:build integration

package workflows

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// The tests that stop services or look into a database work on the containers of a compose
// project on this machine: TEST_COMPOSE_PROJECT (default "banking-platform").

var composeProject = envOr("TEST_COMPOSE_PROJECT", "banking-platform")

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func containerOf(service string) string { return composeProject + "-" + service + "-1" }

// needsContainers skips a test when the stack under test does not run on this machine.
func needsContainers(t *testing.T) {
	t.Helper()
	if err := exec.Command("docker", "inspect", containerOf("transaction-service")).Run(); err != nil {
		t.Skipf("needs the containers of the stack; set TEST_COMPOSE_PROJECT (tried %q)", composeProject)
	}
}

func psqlArgs(service, database string) []string {
	return []string{"exec", "-i", containerOf(service), "psql", "-U", "postgres", "-d", database, "-qAt", "-v", "ON_ERROR_STOP=1"}
}

// dbQuery runs SQL in the database of a service and returns the rows, one per line.
func dbQuery(t *testing.T, service, database, sql string) string {
	t.Helper()
	out, err := exec.Command("docker", append(psqlArgs(service, database), "-c", sql)...).CombinedOutput()
	if err != nil {
		t.Fatalf("query %s: %v\n%s", database, err, out)
	}
	return strings.TrimSpace(string(out))
}

// holdRows runs SQL in an open database transaction, so that its row locks stay until the
// returned function commits it. A service that needs the rows waits.
func holdRows(t *testing.T, service, database, sql string) (release func()) {
	t.Helper()
	cmd := exec.Command("docker", psqlArgs(service, database)...)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_, _ = fmt.Fprintf(in, "BEGIN;\n%s;\nSELECT 'rows held';\n", sql)
	held := make(chan bool, 1)
	go func() {
		lines := bufio.NewScanner(out)
		for lines.Scan() {
			if lines.Text() == "rows held" {
				held <- true
			}
		}
		held <- false
	}()
	select {
	case ok := <-held:
		if !ok {
			t.Fatalf("could not hold the rows of: %s", sql)
		}
	case <-time.After(20 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("rows are held by someone else: %s", sql)
	}
	done := false
	release = func() {
		if done {
			return
		}
		done = true
		_, _ = io.WriteString(in, "COMMIT;\n")
		_ = in.Close()
		_ = cmd.Wait()
	}
	t.Cleanup(release)
	return release
}

// killService stops a service at once, as a crash does. The cleanup starts it again.
func killService(t *testing.T, service string) {
	t.Helper()
	container := containerOf(service)
	t.Cleanup(func() { dockerMust(t, "start", container) })
	dockerMust(t, "kill", container)
}

func startService(t *testing.T, service string) {
	t.Helper()
	dockerMust(t, "start", containerOf(service))
}

// eventually repeats check until it returns "" and fails with its last answer.
func eventually(t *testing.T, limit time.Duration, check func() string) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for {
		problem := check()
		if problem == "" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("after %s: %s", limit, problem)
		}
		time.Sleep(250 * time.Millisecond)
	}
}
