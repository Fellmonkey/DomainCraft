package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/DomainCraft/DomainCraft/internal/bridge"
	"github.com/DomainCraft/DomainCraft/internal/specmeta"

	"github.com/spf13/cobra"
)

// composeFileNames are the compose file names a generated project may carry,
// in preference order. Generated projects ship docker-compose.yml today; the
// rest cover hand-renamed or tool-normalized outputs.
var composeFileNames = []string{"docker-compose.yml", "docker-compose.yaml", "compose.yml", "compose.yaml"}

// deployPlan is the resolved one-command deploy for a generated project: the
// binary to run in the output directory, or a note when the target has no
// CLI deploy step (render syncs from the dashboard).
type deployPlan struct {
	target string
	name   string
	argv   []string
	note   string
}

// String renders the plan as one shell-shaped line for display. Only the
// file path is ours to quote; every other word is a fixed vocabulary word.
func (p deployPlan) String() string {
	if p.note != "" {
		return p.note
	}
	return strings.Join(append([]string{p.name}, p.argv...), " ")
}

// newDeployCmd runs the deploy preset a project was generated with:
// `docker compose up -d --build` for the docker target, `flyctl deploy` /
// `railway up` for the cloud presets. The platform CLI does the actual
// deploy; this command only finds the project, picks the preset the
// generator emitted, prints the exact command line and runs it.
func newDeployCmd(opts *cliOptions) *cobra.Command {
	var dryRun bool
	var targetFlag string

	cmd := &cobra.Command{
		Use:   "deploy",
		Short: "Deploy a generated project in one command",
		Long: "Deploy the project in --output using the preset it was generated with\n" +
			"(project.deploy.target): docker compose for \"docker\", flyctl for \"fly\",\n" +
			"railway up for \"railway\". Render has no CLI deploy (Blueprint sync in the\n" +
			"dashboard) and only prints instructions. The command line is printed\n" +
			"before it runs; --dry-run prints it without executing anything.\n" +
			"Requires the platform CLI (docker / flyctl / railway) on PATH.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			log := commandLogger(cmd)
			if targetFlag != "" && !specmeta.IsDeployTarget(targetFlag) {
				return asUsageError(fmt.Errorf("unknown --target %q; allowed: %s", targetFlag, strings.Join(specmeta.DeployTargets, ", ")))
			}
			plan, err := resolveDeployPlan(opts.outputDir, targetFlag)
			if err != nil {
				return err
			}
			if plan.note != "" {
				log.Info("%s", plan.note)
				return nil
			}
			binary := plan.name
			if _, lookErr := exec.LookPath(binary); lookErr != nil && binary == "flyctl" {
				// The Fly CLI also installs as plain `fly`.
				if _, altErr := exec.LookPath("fly"); altErr == nil {
					binary = "fly"
				}
			}
			line := strings.Join(append([]string{binary}, plan.argv...), " ")
			log.Info("Deploy (%s) in %s: %s", plan.target, opts.outputDir, line)
			if dryRun {
				log.Info("Dry run: command not executed")
				return nil
			}
			if _, lookErr := exec.LookPath(binary); lookErr != nil {
				return fmt.Errorf("%s not found in PATH; install it or run manually in %s: %s", binary, opts.outputDir, line)
			}
			c := execCommandFn(bridge.CommandContext(), binary, plan.argv...)
			c.Dir = opts.outputDir
			c.Stdout = cmd.ErrOrStderr()
			c.Stderr = cmd.ErrOrStderr()
			c.Stdin = cmd.InOrStdin()
			if err := c.Run(); err != nil {
				return fmt.Errorf("deploy command %q failed: %w", line, err)
			}
			log.Success("Deployed (%s)", plan.target)
			return nil
		},
	}

	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "print the deploy command without running it")
	cmd.Flags().StringVar(&targetFlag, "target", "", "deploy target override (empty = preset detected from generated files)")
	return cmd
}

// resolveDeployPlan picks the deploy command for the generated project in
// dir. An explicit target is validated against the artifacts it needs; an
// empty target auto-detects from the preset files the generator emitted
// (fly.toml / railway.toml / render.yaml), falling back to docker compose.
func resolveDeployPlan(dir, target string) (deployPlan, error) {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return deployPlan{}, asUsageError(fmt.Errorf("output directory %s not found; run `domaincraft generate --output %s` first", dir, dir))
	}
	if target == "" {
		target = detectDeployTarget(dir)
	}

	hasFile := func(name string) bool {
		_, statErr := os.Stat(filepath.Join(dir, name))
		return statErr == nil
	}

	switch target {
	case specmeta.DefaultDeployTarget:
		for _, name := range composeFileNames {
			if hasFile(name) {
				return deployPlan{target: target, name: "docker", argv: []string{"compose", "-f", name, "up", "-d", "--build"}}, nil
			}
		}
		return deployPlan{}, asUsageError(fmt.Errorf("no docker-compose file in %s; nothing to deploy (generate a project with a docker-based bridge first)", dir))
	case "fly":
		if !hasFile("fly.toml") {
			return deployPlan{}, asUsageError(fmt.Errorf("fly deploy needs fly.toml in %s; generate with project.deploy.target: fly", dir))
		}
		return deployPlan{target: target, name: "flyctl", argv: []string{"deploy"}}, nil
	case "railway":
		if !hasFile("railway.toml") {
			return deployPlan{}, asUsageError(fmt.Errorf("railway deploy needs railway.toml in %s; generate with project.deploy.target: railway", dir))
		}
		return deployPlan{target: target, name: "railway", argv: []string{"up"}}, nil
	case "render":
		if !hasFile("render.yaml") {
			return deployPlan{}, asUsageError(fmt.Errorf("render deploy needs render.yaml in %s; generate with project.deploy.target: render", dir))
		}
		return deployPlan{target: target, note: "Render has no CLI deploy: connect this repo at render.com (New > Blueprint) and it syncs render.yaml; set the sync:false secrets in the dashboard"}, nil
	default:
		return deployPlan{}, asUsageError(fmt.Errorf("unknown deploy target %q; allowed: %s", target, strings.Join(specmeta.DeployTargets, ", ")))
	}
}

// detectDeployTarget reports which preset a generated project carries. The
// generator emits at most one preset file, so the order only matters for
// hand-assembled directories.
func detectDeployTarget(dir string) string {
	for _, preset := range []struct{ file, target string }{
		{"fly.toml", "fly"},
		{"railway.toml", "railway"},
		{"render.yaml", "render"},
	} {
		if _, err := os.Stat(filepath.Join(dir, preset.file)); err == nil {
			return preset.target
		}
	}
	return specmeta.DefaultDeployTarget
}
