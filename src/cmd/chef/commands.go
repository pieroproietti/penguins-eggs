package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"sort"
	"strings"
	"text/tabwriter"

	"penguins-eggs/src/chef"
)

type multiStringFlag []string

func (m *multiStringFlag) String() string {
	return strings.Join(*m, ",")
}

func (m *multiStringFlag) Set(val string) error {
	for _, part := range strings.Split(val, ",") {
		if t := strings.TrimSpace(part); t != "" {
			*m = append(*m, t)
		}
	}
	return nil
}

type keyValueFlag map[string]string

func (kv *keyValueFlag) String() string {
	if *kv == nil {
		return ""
	}
	var parts []string
	for k, v := range *kv {
		parts = append(parts, k+"="+v)
	}
	sort.Strings(parts)
	return strings.Join(parts, ",")
}

func (kv *keyValueFlag) Set(val string) error {
	k, v, ok := strings.Cut(val, "=")
	k = strings.TrimSpace(k)
	if !ok || k == "" {
		return fmt.Errorf("formato variabile non valido %q (atteso KEY=VALUE)", val)
	}
	if *kv == nil {
		*kv = make(map[string]string)
	}
	(*kv)[k] = v
	return nil
}

// StepSummaryJSON descrive in modo uniforme uno step della ricetta nell'output di `chef show --json`.
type StepSummaryJSON struct {
	Kind   string `json:"kind"`
	Target string `json:"target"`
	Detail string `json:"detail,omitempty"`
}

// RecipeShowJSON estende chef.Recipe con la vista lineare degli step per integrazioni esterne (es. wizard).
type RecipeShowJSON struct {
	*chef.Recipe
	Steps []StepSummaryJSON `json:"steps"`
}

func runList(args []string, out io.Writer, errOut io.Writer) int {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	fs.SetOutput(errOut)
	asJSON := fs.Bool("json", false, "Output available recipes as a structured JSON array")
	namesOnly := fs.Bool("names", false, "Output only recipe IDs, one per line")
	var dirs multiStringFlag
	fs.Var(&dirs, "dir", "Directory of recipes to scan (repeatable; defaults to system and user pantries)")

	fs.Usage = func() {
		fmt.Fprintln(out, "Usage:")
		fmt.Fprintln(out, "  chef list [--json] [--names] [--dir <recipes-dir>]")
		fmt.Fprintln(out, "\nList available YAML recipes from local, user (~/.chef/recipes), and system (/etc/penguins-chef/recipes, /etc/penguins-eggs.d/recipes) pantries.")
		fmt.Fprintln(out, "\nOptions:")
		fs.SetOutput(out)
		fs.PrintDefaults()
	}

	flagArgs, posArgs := splitFlagsAndPositional(args, map[string]bool{"--dir": true, "-dir": true})
	if err := fs.Parse(flagArgs); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	dirs = append(dirs, posArgs...)
	dirs = append(dirs, fs.Args()...)

	recipes, err := chef.ListRecipes(dirs...)
	if err != nil {
		fmt.Fprintf(errOut, "Errore chef list: %v\n", err)
		return 1
	}

	if *asJSON {
		if recipes == nil {
			recipes = []chef.RecipeInfo{}
		}
		if err := writeJSON(out, recipes); err != nil {
			fmt.Fprintf(errOut, "Errore serializzazione JSON: %v\n", err)
			return 1
		}
		return 0
	}

	if *namesOnly {
		for _, r := range recipes {
			fmt.Fprintln(out, r.ID)
		}
		return 0
	}

	if len(recipes) == 0 {
		search := []string(dirs)
		if len(search) == 0 {
			search = chef.DefaultSearchDirs()
		}
		fmt.Fprintf(out, "Nessuna ricetta trovata (directory controllate: %s).\n", strings.Join(search, ", "))
		fmt.Fprintln(out, "Suggerimento: aggiungi file .yaml in /etc/penguins-chef/recipes/ oppure scarica la dispensa con 'chef get'.")
		return 0
	}

	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "RECIPE\tCATEGORY\tDESCRIPTION\tPATH")
	for _, r := range recipes {
		cat := r.Category
		if cat == "" {
			cat = "-"
		}
		desc := r.Description
		if desc == "" {
			desc = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", r.ID, cat, desc, r.Path)
	}
	_ = tw.Flush()
	return 0
}

func runShow(args []string, out io.Writer, errOut io.Writer) int {
	fs := flag.NewFlagSet("show", flag.ContinueOnError)
	fs.SetOutput(errOut)
	asJSON := fs.Bool("json", false, "Output recipe metadata, variables, and steps as JSON")
	var dirs multiStringFlag
	fs.Var(&dirs, "dir", "Extra directory to search for recipes")

	fs.Usage = func() {
		fmt.Fprintln(out, "Usage:")
		fmt.Fprintln(out, "  chef show <recipe> [--json] [--dir <recipes-dir>]")
		fmt.Fprintln(out, "\nShow description, variables, metadata, and execution steps of a YAML recipe.")
		fmt.Fprintln(out, "\nOptions:")
		fs.SetOutput(out)
		fs.PrintDefaults()
	}

	flagArgs, posArgs := splitFlagsAndPositional(args, map[string]bool{"--dir": true, "-dir": true})
	if err := fs.Parse(flagArgs); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	posArgs = append(posArgs, fs.Args()...)
	if len(posArgs) == 0 {
		fs.Usage()
		return 2
	}

	rec, err := chef.LoadRecipe(posArgs[0], dirs...)
	if err != nil {
		fmt.Fprintf(errOut, "Errore chef show: %v\n", err)
		return 1
	}

	if *asJSON {
		payload := RecipeShowJSON{
			Recipe: rec,
			Steps:  summarizeRecipeSteps(rec),
		}
		if err := writeJSON(out, payload); err != nil {
			fmt.Fprintf(errOut, "Errore serializzazione JSON: %v\n", err)
			return 1
		}
		return 0
	}

	printRecipeDetails(out, rec)
	return 0
}

func runCook(args []string, in io.Reader, out io.Writer, errOut io.Writer) int {
	fs := flag.NewFlagSet("cook", flag.ContinueOnError)
	fs.SetOutput(errOut)
	dryRun := fs.Bool("dry-run", false, "Simulate recipe execution without modifying the system or requiring root")
	assumeYes := fs.Bool("yes", false, "Execute non-interactively without confirmation prompt")
	assumeYesShort := fs.Bool("y", false, "Alias for --yes")
	rootDir := fs.String("root", "/", "Target root filesystem or chroot/liveroot path")
	var dirs multiStringFlag
	fs.Var(&dirs, "dir", "Extra directory to search for recipes")
	vars := make(keyValueFlag)
	fs.Var(&vars, "var", "Override recipe variable (KEY=VALUE, repeatable)")

	fs.Usage = func() {
		fmt.Fprintln(out, "Usage:")
		fmt.Fprintln(out, "  sudo chef cook <recipe> [--dry-run] [--yes] [--root <path>] [--var KEY=VAL]")
		fmt.Fprintln(out, "\nExecute a YAML recipe sequentially and idempotently on the current system or inside --root.")
		fmt.Fprintln(out, "\nOptions:")
		fs.SetOutput(out)
		fs.PrintDefaults()
	}

	valueFlags := map[string]bool{
		"--root": true, "-root": true,
		"--dir": true, "-dir": true,
		"--var": true, "-var": true,
	}
	flagArgs, posArgs := splitFlagsAndPositional(args, valueFlags)
	if err := fs.Parse(flagArgs); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	posArgs = append(posArgs, fs.Args()...)
	if len(posArgs) == 0 {
		fs.Usage()
		return 2
	}

	isYes := *assumeYes || *assumeYesShort
	eng := chef.NewEngine(chef.EngineOptions{
		RootDir:       *rootDir,
		DryRun:        *dryRun,
		AssumeYes:     isYes,
		PromptConfirm: true,
		Variables:     vars,
		In:            in,
		Out:           out,
	})

	for _, ref := range posArgs {
		rec, err := chef.LoadRecipe(ref, dirs...)
		if err != nil {
			fmt.Fprintf(errOut, "Errore caricamento ricetta %q: %v\n", ref, err)
			return 1
		}
		if _, err := eng.Cook(rec); err != nil {
			fmt.Fprintf(errOut, "Errore chef cook (%s): %v\n", rec.Name, err)
			return 1
		}
	}
	return 0
}

func runGet(args []string, out io.Writer, errOut io.Writer) int {
	fs := flag.NewFlagSet("get", flag.ContinueOnError)
	fs.SetOutput(errOut)
	repoURL := fs.String("repo", chef.DefaultRemoteRepo, "Remote Git repository URL containing YAML recipes")
	destDir := fs.String("dest", "", "Destination directory (default: /etc/penguins-chef/recipes as root, ~/.chef/recipes as user)")

	fs.Usage = func() {
		fmt.Fprintln(out, "Usage:")
		fmt.Fprintln(out, "  chef get [--repo <git-url>] [--dest <dir>]")
		fmt.Fprintln(out, "\nFetch or update YAML recipes from a remote Git repository.")
		fmt.Fprintln(out, "\nOptions:")
		fs.SetOutput(out)
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 && *repoURL == chef.DefaultRemoteRepo {
		*repoURL = fs.Arg(0)
	}

	if err := chef.SyncRemoteRecipes(*repoURL, *destDir, out); err != nil {
		fmt.Fprintf(errOut, "Errore chef get: %v\n", err)
		return 1
	}
	return 0
}

func writeJSON(out io.Writer, v interface{}) error {
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func summarizeRecipeSteps(r *chef.Recipe) []StepSummaryJSON {
	steps := make([]StepSummaryJSON, 0)

	if len(r.Packages.Remove) > 0 {
		steps = append(steps, StepSummaryJSON{
			Kind:   "packages:remove",
			Target: "common",
			Detail: strings.Join(r.Packages.Remove, ", "),
		})
	}
	for _, k := range sortedMapKeys(r.Packages.RemoveByTarget) {
		steps = append(steps, StepSummaryJSON{
			Kind:   "packages:remove",
			Target: k,
			Detail: strings.Join(r.Packages.RemoveByTarget[k], ", "),
		})
	}

	if len(r.Packages.Install) > 0 {
		steps = append(steps, StepSummaryJSON{
			Kind:   "packages:install",
			Target: "common",
			Detail: strings.Join(r.Packages.Install, ", "),
		})
	}
	for _, k := range sortedMapKeys(r.Packages.ByTarget) {
		steps = append(steps, StepSummaryJSON{
			Kind:   "packages:install",
			Target: k,
			Detail: strings.Join(r.Packages.ByTarget[k], ", "),
		})
	}

	for _, u := range r.Users {
		detail := ""
		if len(u.Groups) > 0 {
			detail = "groups: " + strings.Join(u.Groups, ",")
		}
		steps = append(steps, StepSummaryJSON{
			Kind:   "user",
			Target: u.Name,
			Detail: detail,
		})
	}

	for _, sr := range r.OverlayDirs() {
		steps = append(steps, StepSummaryJSON{
			Kind:   "sysroot",
			Target: sr,
		})
	}

	for _, f := range r.Files {
		mode := f.Mode
		if mode == "" {
			mode = "0644"
		}
		action := "write"
		if f.Append {
			action = "append"
		} else if f.Source != "" {
			action = "copy " + f.Source
		}
		steps = append(steps, StepSummaryJSON{
			Kind:   "file",
			Target: f.Path,
			Detail: fmt.Sprintf("%s, mode %s", action, mode),
		})
	}

	for _, c := range r.Commands {
		target := c.Run
		detail := ""
		if c.Name != "" {
			target = c.Name
			detail = c.Run
		}
		steps = append(steps, StepSummaryJSON{
			Kind:   "command",
			Target: target,
			Detail: detail,
		})
	}

	for _, s := range r.Services {
		act := s.Action
		if act == "" {
			act = chef.ServiceEnable
		}
		steps = append(steps, StepSummaryJSON{
			Kind:   "service",
			Target: s.Name,
			Detail: string(act),
		})
	}

	for _, c := range r.PostInstall {
		target := c.Run
		detail := ""
		if c.Name != "" {
			target = c.Name
			detail = c.Run
		}
		steps = append(steps, StepSummaryJSON{
			Kind:   "post_install",
			Target: target,
			Detail: detail,
		})
	}

	return steps
}

func printRecipeDetails(out io.Writer, r *chef.Recipe) {
	fmt.Fprintf(out, "=== Ricetta Chef: %s (v%d) ===\n", r.Name, r.Version)
	if r.Description != "" {
		fmt.Fprintf(out, "Descrizione:   %s\n", r.Description)
	}
	if r.Category != "" {
		fmt.Fprintf(out, "Categoria:     %s\n", r.Category)
	}
	if r.Author != "" {
		fmt.Fprintf(out, "Autore:        %s\n", r.Author)
	}
	if r.SourcePath != "" {
		fmt.Fprintf(out, "Sorgente:      %s\n", r.SourcePath)
	}
	if len(r.Distros) > 0 {
		fmt.Fprintf(out, "Distro target: %s\n", strings.Join(r.Distros, ", "))
	}
	if len(r.Tags) > 0 {
		fmt.Fprintf(out, "Tag:           %s\n", strings.Join(r.Tags, ", "))
	}
	if len(r.Includes) > 0 {
		fmt.Fprintf(out, "Include:       %s\n", strings.Join(r.Includes, ", "))
	}

	if len(r.Variables) > 0 {
		fmt.Fprintln(out, "\nVariabili:")
		keys := make([]string, 0, len(r.Variables))
		for k := range r.Variables {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(out, "  %s = %q\n", k, r.Variables[k])
		}
	}

	fmt.Fprintln(out, "\nStep della ricetta:")
	steps := summarizeRecipeSteps(r)
	if len(steps) == 0 {
		fmt.Fprintln(out, "  (nessuno step operativo definito)")
		return
	}
	for _, s := range steps {
		if s.Detail != "" {
			fmt.Fprintf(out, "  [%-16s] %s (%s)\n", s.Kind, s.Target, s.Detail)
		} else {
			fmt.Fprintf(out, "  [%-16s] %s\n", s.Kind, s.Target)
		}
	}
}

func splitFlagsAndPositional(args []string, flagsWithValue map[string]bool) ([]string, []string) {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			flags = append(flags, a)
			if !strings.Contains(a, "=") && flagsWithValue[a] && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
			continue
		}
		pos = append(pos, a)
	}
	return flags, pos
}

func sortedMapKeys(m map[string][]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		if len(m[k]) > 0 {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}
