package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const importTestPrisma = `datasource db {
  provider = "postgresql"
}

model Widget {
  id   Int    @id @default(autoincrement())
  name String @unique
}
`

func runImportCmd(t *testing.T, stdin string, args ...string) (string, error) {
	t.Helper()
	cmd := newRootCommand()
	out := &bytes.Buffer{}
	cmd.SetOut(out)
	cmd.SetErr(out)
	if stdin != "" {
		cmd.SetIn(strings.NewReader(stdin))
	}
	cmd.SetArgs(append([]string{"import", "--non-interactive"}, args...))
	err := cmd.Execute()
	return out.String(), err
}

func TestImportPrismaWritesDomainYAML(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "schema.prisma")
	if err := os.WriteFile(src, []byte(importTestPrisma), 0o644); err != nil {
		t.Fatal(err)
	}
	outPath := filepath.Join(dir, "domain.yaml")
	out, err := runImportCmd(t, "", "--from", "prisma", "--input", src, "--output", outPath)
	if err != nil {
		t.Fatalf("import failed: %v\n%s", err, out)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "Widget:") || !strings.Contains(string(data), "name: string [required, unique]") {
		t.Fatalf("unexpected domain.yaml:\n%s", data)
	}
}

func TestImportPrismaStdinAndDefaultName(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, "domain.yaml")
	_, err := runImportCmd(t, importTestPrisma, "--from", "prisma", "--input", "-", "--output", outPath)
	if err != nil {
		t.Fatalf("import from stdin failed: %v", err)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "name: Imported") {
		t.Fatalf("expected default project name Imported:\n%s", data)
	}
}

func TestImportRefusesOverwriteWithoutForce(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "schema.prisma")
	if err := os.WriteFile(src, []byte(importTestPrisma), 0o644); err != nil {
		t.Fatal(err)
	}
	outPath := filepath.Join(dir, "domain.yaml")
	if err := os.WriteFile(outPath, []byte("existing"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runImportCmd(t, "", "--from", "prisma", "--input", src, "--output", outPath); err == nil {
		t.Fatal("import overwrote existing output without --force")
	}
	if _, err := runImportCmd(t, "", "--from", "prisma", "--input", src, "--output", outPath, "--force"); err != nil {
		t.Fatalf("import with --force failed: %v", err)
	}
}

func TestImportUsageErrors(t *testing.T) {
	for name, args := range map[string][]string{
		"missing from":  {"--input", "x.prisma"},
		"unknown from":  {"--from", "dbml", "--input", "x.prisma"},
		"missing input": {"--from", "prisma"},
	} {
		if _, err := runImportCmd(t, "", args...); err == nil {
			t.Errorf("%s: expected usage error", name)
		}
	}
}

func TestDefaultImportProjectName(t *testing.T) {
	cases := map[string]string{
		"-":                "Imported",
		"":                 "Imported",
		"schema.prisma":    "Schema",
		"shop.schema.prisma": "Shop",
		"my-shop.prisma":   "My Shop",
	}
	for in, want := range cases {
		if got := defaultImportProjectName(in); got != want {
			t.Errorf("defaultImportProjectName(%q) = %q, want %q", in, got, want)
		}
	}
}
