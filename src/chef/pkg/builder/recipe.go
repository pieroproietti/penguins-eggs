// Copyright 2026 Piero Proietti <piero.proietti@gmail.com>.
// All rights reserved.

package builder

import (
	"fmt"
	"os"
	"path/filepath"

	"penguins-eggs/src/chef/pkg/context"
	"penguins-eggs/src/chef/pkg/utils"
)

// recipe writes the control file (PKGBUILD, SPEC, etc.) into the staging area
func recipe(ctx context.RuntimeContext, dist string, data RecipeData) {
	utils.LogNormal("[build] Recipe: writing recipe for %s...", dist)

	stage := ctx.StageDir

	switch dist {
	case "alpine":
		writeAPKBUILD(ctx, stage, data)

	case "arch", "manjaro":
		writePKGBUILD(ctx, stage, dist, data)

	case "fedora", "opensuse":
		writeSpecFile(ctx, stage, dist, data)

	default:
		writeDebianFiles(ctx, stage, data)
	}
}

func resolveTemplatePath(projRoot string, elem ...string) string {
	monorepoPath := filepath.Join(append([]string{projRoot, "src/chef/pkg/builder/templates"}, elem...)...)
	if _, err := os.Stat(monorepoPath); err == nil {
		return monorepoPath
	}
	return filepath.Join(append([]string{projRoot, "pkg/builder/templates"}, elem...)...)
}

// writeAPKBUILD writes the APKBUILD for alpine
func writeAPKBUILD(ctx context.RuntimeContext, stage string, data RecipeData) error {
	tmplPath := resolveTemplatePath(ctx.ProjRoot, "alpine.tmpl")
	destPath := filepath.Join(stage, "APKBUILD")
	return writeTemplate(tmplPath, destPath, data)
}

// writePKGBUILD writes the PKGBUILD for arch/manjaro
func writePKGBUILD(ctx context.RuntimeContext, stage string, dist string, data RecipeData) error {
	tmplName := fmt.Sprintf("%s.tmpl", dist)
	tmplPath := resolveTemplatePath(ctx.ProjRoot, tmplName)
	destPath := filepath.Join(stage, "PKGBUILD")
	return writeTemplate(tmplPath, destPath, data)
}

// writeSpecFile writes penguins-chef.spec for fedora/opensuse
func writeSpecFile(ctx context.RuntimeContext, stage string, dist string, data RecipeData) error {
	tmplName := fmt.Sprintf("%s.tmpl", dist)
	tmplPath := resolveTemplatePath(ctx.ProjRoot, tmplName)
	destPath := filepath.Join(stage, "penguins-chef.spec")
	return writeTemplate(tmplPath, destPath, data)
}

// writeDebianFiles sets up the DEBIAN directory and creates control, rules, compat, copyright, changelog
func writeDebianFiles(ctx context.RuntimeContext, stage string, data RecipeData) error {
	debianDir := filepath.Join(stage, "DEBIAN")
	os.MkdirAll(debianDir, 0755)

	files := map[string]string{
		"control.tmpl":   "control",
		"rules.tmpl":     "rules",
		"compat.tmpl":    "compat",
		"copyright.tmpl": "copyright",
		"changelog.tmpl": "changelog",
	}

	for tmplName, destName := range files {
		tmplPath := resolveTemplatePath(ctx.ProjRoot, "debian", tmplName)
		destPath := filepath.Join(debianDir, destName)

		utils.LogNormal("--> Writing template: %s -> %s", tmplName, destPath)

		err := writeTemplate(tmplPath, destPath, data)
		if err != nil {
			return err
		}
	}
	return nil
}
