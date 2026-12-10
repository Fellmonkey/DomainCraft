package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/DomainCraft/DomainCraft/internal/fsutil"
	"github.com/DomainCraft/DomainCraft/internal/interactive"
	"github.com/DomainCraft/DomainCraft/internal/specmeta"

	"github.com/spf13/cobra"
)

// scenario is one starter model. Templates live in specmeta.Scenarios (the
// single source the Studio starter picker also renders via goSpecmeta);
// init is the zero-entry point, so it must work from a bare directory with
// no bridge checkout or network access.
type scenario struct {
	id          string
	label       string
	description string
	template    string
}

var scenarios = buildScenarios()

func buildScenarios() []scenario {
	out := make([]scenario, 0, len(specmeta.Scenarios))
	for _, s := range specmeta.Scenarios {
		out = append(out, scenario{id: s.ID, label: s.Label, description: s.Description, template: s.Template})
	}
	return out
}

func scenarioTemplate(id string) (string, bool) {
	for _, s := range scenarios {
		if s.id == id {
			return s.template, true
		}
	}
	return "", false
}

// renderScenario substitutes the project name as a single-quoted YAML scalar.
func renderScenario(id, name string) (string, error) {
	tmpl, ok := scenarioTemplate(id)
	if !ok {
		return "", asUsageError(fmt.Errorf("unknown scenario %q: use shop, saas, crm or blog", id))
	}
	if strings.ContainsFunc(name, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "", asUsageError(fmt.Errorf("invalid project name: control characters are not allowed"))
	}
	escaped := strings.ReplaceAll(name, "'", "''")
	return strings.ReplaceAll(tmpl, "{{PROJECT_NAME}}", escaped), nil
}

// defaultProjectName derives a usable name from the working directory so an
// interactive `init` needs no extra text prompt.
func defaultProjectName() string {
	wd, err := os.Getwd()
	if err != nil || filepath.Base(wd) == "" || filepath.Base(wd) == string(filepath.Separator) {
		return "DomainCraft Project"
	}
	return filepath.Base(wd)
}

func newInitCmd(opts *cliOptions) *cobra.Command {
	var scenarioFlag string
	var nameFlag string
	var force bool

	cmd := &cobra.Command{
		Use:   "init",
		Short: "Bootstrap a starter domain.yaml and generate code",
		Long: "Choose a scenario (shop, saas, crm, blog), write a starter domain.yaml and generate code.\n" +
			"Non-interactive runs require --scenario. Add --bridge to generate immediately; without it the model is written and the generate command is printed.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			log := commandLogger(cmd)

			selected := scenarioFlag
			if selected == "" {
				if opts.nonInteractive || !isTerminal() {
					return asUsageError(fmt.Errorf("--scenario is required in non-interactive mode (shop|saas|crm|blog)"))
				}
				options := make([]interactive.Option, 0, len(scenarios))
				for _, s := range scenarios {
					options = append(options, interactive.Option{Label: s.label, Description: s.description})
				}
				idx, err := interactive.SelectOption("Select a starter scenario", "Writes "+opts.domainFile+" and offers to generate", options)
				if err != nil {
					return err
				}
				selected = scenarios[idx].id
			}

			name := nameFlag
			if name == "" {
				name = defaultProjectName()
			}
			content, err := renderScenario(selected, name)
			if err != nil {
				return err
			}

			// O_EXCL is the authoritative guard against another process
			// creating domain.yaml between the friendly Stat check and the
			// atomic write. The guard file is replaced by AtomicWrite below.
			if err := os.MkdirAll(filepath.Dir(opts.domainFile), 0o755); err != nil { //nolint:gosec // user-selected output directory
				return fmt.Errorf("create parent of %s: %w", opts.domainFile, err)
			}
			flags := os.O_WRONLY | os.O_CREATE
			if force {
				flags |= os.O_TRUNC
			} else {
				flags |= os.O_EXCL
			}
			guard, err := os.OpenFile(opts.domainFile, flags, 0o644) //nolint:gosec // starter domain.yaml must stay readable like other project files
			if err != nil {
				if os.IsExist(err) {
					return asUsageError(fmt.Errorf("%s already exists; use --force to overwrite", opts.domainFile))
				}
				return fmt.Errorf("create %s: %w", opts.domainFile, err)
			}
			if err := guard.Close(); err != nil {
				return fmt.Errorf("close %s: %w", opts.domainFile, err)
			}
			if err := fsutil.AtomicWrite(opts.domainFile, []byte(content)); err != nil {
				return fmt.Errorf("write %s: %w", opts.domainFile, err)
			}
			log.Success("Created %s from the %s scenario", opts.domainFile, selected)

			// Generate when explicitly requested, or after an interactive
			// confirmation. Non-interactive runs without --bridge stop here —
			// they cannot pick a bridge on the user's behalf.
			generate := opts.bridgePath != ""
			if !generate && !opts.nonInteractive && isTerminal() {
				generate, err = interactive.PromptYesNo("Generate code now?", "Runs domaincraft generate with the selected bridge")
				if err != nil {
					return err
				}
			}
			if !generate {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Next: domaincraft validate --domain %s\nthen: domaincraft generate --domain %s --bridge <id>\n", opts.domainFile, opts.domainFile)
				return nil
			}

			genCmd := newGenerateCmd(opts)
			genCmd.SetOut(cmd.OutOrStdout())
			genCmd.SetErr(cmd.ErrOrStderr())
			genCmd.SetIn(cmd.InOrStdin())
			return runGenerate(opts, genCmd)
		},
	}

	cmd.Flags().StringVar(&scenarioFlag, "scenario", "", "starter scenario: shop, saas, crm or blog (interactive when omitted)")
	cmd.Flags().StringVar(&nameFlag, "name", "", "project name (default: current directory name)")
	cmd.Flags().BoolVar(&force, "force", false, "overwrite an existing domain.yaml")
	return cmd
}
