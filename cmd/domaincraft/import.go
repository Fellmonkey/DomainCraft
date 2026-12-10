package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/DomainCraft/DomainCraft/internal/fsutil"
	"github.com/DomainCraft/DomainCraft/internal/importer"
	"github.com/spf13/cobra"
)

// newImportCmd converts an existing Prisma schema into a starter
// domain.yaml (brownfield entry point; see internal/importer for the
// supported subset and lossy-conversion warnings).
func newImportCmd(opts *cliOptions) *cobra.Command {
	var fromFlag string
	var inputFlag string
	var nameFlag string
	var force bool

	cmd := &cobra.Command{
		Use:   "import",
		Short: "Import an existing schema into domain.yaml",
		Long: "Convert an existing Prisma schema into a starter domain.yaml.\n" +
			"The output is a draft to edit: unsupported constructs are reported as warnings on stderr.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			log := commandLogger(cmd)
			if fromFlag == "" {
				return asUsageError(fmt.Errorf("--from is required (supported: prisma)"))
			}
			if fromFlag != "prisma" {
				return asUsageError(fmt.Errorf("unknown import source %q: use prisma", fromFlag))
			}
			if inputFlag == "" {
				return asUsageError(fmt.Errorf("--input is required (path to schema.prisma, or - for stdin)"))
			}

			var data []byte
			var err error
			if inputFlag == "-" {
				data, err = io.ReadAll(cmd.InOrStdin())
			} else {
				data, err = os.ReadFile(inputFlag) //nolint:gosec // path is the CLI user's own --input argument
			}
			if err != nil {
				return fmt.Errorf("read import input: %w", err)
			}

			output := "domain.yaml"
			if flag := cmd.Flags().Lookup("output"); flag != nil && flag.Changed {
				output = opts.outputDir
			}
			if !force {
				if _, statErr := os.Stat(output); statErr == nil {
					return asUsageError(fmt.Errorf("%s already exists; use --force to overwrite", output))
				}
			}

			name := nameFlag
			if name == "" {
				name = defaultImportProjectName(inputFlag)
			}
			res, err := importer.ImportPrisma(string(data), name)
			if err != nil {
				return err
			}
			for _, w := range res.Warnings {
				log.Warn("%s", w)
			}
			if dir := filepath.Dir(output); dir != "." {
				if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // generated project dirs must stay world-readable
					return fmt.Errorf("create parent of %s: %w", output, err)
				}
			}
			if err := fsutil.AtomicWrite(output, []byte(res.YAML)); err != nil {
				return fmt.Errorf("write %s: %w", output, err)
			}
			log.Success("Imported %d entities and %d enums from Prisma into %s", res.EntityCount, res.EnumCount, output)
			return nil
		},
	}

	cmd.Flags().StringVar(&fromFlag, "from", "", "schema format to import (prisma)")
	cmd.Flags().StringVar(&inputFlag, "input", "", "path to schema.prisma, or - for stdin")
	cmd.Flags().StringVar(&nameFlag, "name", "", "project name (default: derived from the input file name)")
	cmd.Flags().BoolVar(&force, "force", false, "overwrite the output file if it exists")
	return cmd
}

// defaultImportProjectName derives a project name from the input file name
// ("schema.prisma" -> "Schema", "shop.schema.prisma" -> "Shop Schema").
// Stdin and degenerate names fall back to "Imported".
func defaultImportProjectName(input string) string {
	if input == "" || input == "-" {
		return "Imported"
	}
	base := filepath.Base(input)
	base = strings.TrimSuffix(base, filepath.Ext(base))
	base = strings.TrimSuffix(base, ".schema")
	parts := strings.FieldsFunc(base, func(r rune) bool {
		switch {
		case r >= 'a' && r <= 'z',
			r >= 'A' && r <= 'Z',
			r >= '0' && r <= '9':
			return false
		default:
			return true
		}
	})
	var words []string
	for _, p := range parts {
		if p == "" {
			continue
		}
		words = append(words, strings.ToUpper(p[:1])+p[1:])
	}
	if len(words) == 0 {
		return "Imported"
	}
	return strings.Join(words, " ")
}
