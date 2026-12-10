package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runDeploy(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := newRootCommand()
	out := &bytes.Buffer{}
	cmd.SetOut(out)
	cmd.SetErr(out)
	cmd.SetArgs(append([]string{"deploy"}, args...))
	err := cmd.Execute()
	return out.String(), err
}

func writeDeployFixture(t *testing.T, files ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("# fixture\n"), 0o644); err != nil {
			t.Fatalf("write fixture %s: %v", name, err)
		}
	}
	return dir
}

func TestDeployDryRunDocker(t *testing.T) {
	dir := writeDeployFixture(t, "docker-compose.yml", "Dockerfile")
	out, err := runDeploy(t, "--output", dir, "--dry-run")
	if err != nil {
		t.Fatalf("deploy --dry-run failed: %v\noutput: %s", err, out)
	}
	for _, want := range []string{"docker compose -f docker-compose.yml up -d --build", "Dry run"} {
		if !strings.Contains(out, want) {
			t.Errorf("dry-run output missing %q:\n%s", want, out)
		}
	}
}

func TestDeployDryRunDetectsFlyPreset(t *testing.T) {
	dir := writeDeployFixture(t, "fly.toml", "docker-compose.yml")
	out, err := runDeploy(t, "--output", dir, "--dry-run")
	if err != nil {
		t.Fatalf("deploy --dry-run failed: %v\noutput: %s", err, out)
	}
	if !strings.Contains(out, "flyctl deploy") {
		t.Errorf("expected flyctl deploy plan, got:\n%s", out)
	}
}

func TestDeployRenderPrintsInstructions(t *testing.T) {
	dir := writeDeployFixture(t, "render.yaml")
	out, err := runDeploy(t, "--output", dir)
	if err != nil {
		t.Fatalf("render deploy failed: %v\noutput: %s", err, out)
	}
	if !strings.Contains(out, "Blueprint") {
		t.Errorf("expected render blueprint instructions, got:\n%s", out)
	}
}

func TestDeployRejectsBadInput(t *testing.T) {
	t.Run("missing output directory", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "nope")
		out, err := runDeploy(t, "--output", missing, "--dry-run")
		if err == nil || !strings.Contains(err.Error(), "not found") {
			t.Errorf("expected not-found error, got err=%v out=%s", err, out)
		}
	})
	t.Run("no compose file", func(t *testing.T) {
		dir := writeDeployFixture(t, "Dockerfile")
		out, err := runDeploy(t, "--output", dir, "--dry-run")
		if err == nil || !strings.Contains(err.Error(), "docker-compose") {
			t.Errorf("expected docker-compose error, got err=%v out=%s", err, out)
		}
	})
	t.Run("unknown target flag", func(t *testing.T) {
		dir := writeDeployFixture(t, "docker-compose.yml")
		out, err := runDeploy(t, "--output", dir, "--target", "heroku", "--dry-run")
		if err == nil || !strings.Contains(err.Error(), "unknown --target") {
			t.Errorf("expected unknown target error, got err=%v out=%s", err, out)
		}
	})
	t.Run("fly target without fly.toml", func(t *testing.T) {
		dir := writeDeployFixture(t, "docker-compose.yml")
		out, err := runDeploy(t, "--output", dir, "--target", "fly", "--dry-run")
		if err == nil || !strings.Contains(err.Error(), "fly.toml") {
			t.Errorf("expected fly.toml error, got err=%v out=%s", err, out)
		}
	})
}

// TestDeployExecutesDockerCompose drives the real execution branch through
// the exec seam: the stub records the argv production built and runs a
// harmless echo instead of docker.
func TestDeployExecutesDockerCompose(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker not on PATH; execution branch needs the LookPath gate to pass")
	}
	var gotName string
	var gotArgs []string
	stubMigrationExec(t, func(_ context.Context, name string, args ...string) *exec.Cmd {
		gotName = name
		gotArgs = append([]string(nil), args...)
		return migrationTestCmd(context.Background(), "echo deployed-ok")
	})

	dir := writeDeployFixture(t, "docker-compose.yml")
	out, err := runDeploy(t, "--output", dir)
	if err != nil {
		t.Fatalf("deploy failed: %v\noutput: %s", err, out)
	}
	if gotName != "docker" || strings.Join(gotArgs, " ") != "compose -f docker-compose.yml up -d --build" {
		t.Errorf("argv = %s %v, want docker compose -f docker-compose.yml up -d --build", gotName, gotArgs)
	}
	if !strings.Contains(out, "Deployed (docker)") {
		t.Errorf("expected success line, got:\n%s", out)
	}
}

func TestDeployPropagatesChildFailure(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker not on PATH; execution branch needs the LookPath gate to pass")
	}
	stubMigrationExec(t, func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
		return migrationTestCmd(ctx, "exit 7")
	})

	dir := writeDeployFixture(t, "docker-compose.yml")
	out, err := runDeploy(t, "--output", dir)
	if err == nil || !strings.Contains(err.Error(), "failed") {
		t.Errorf("expected child failure error, got err=%v out=%s", err, out)
	}
}
