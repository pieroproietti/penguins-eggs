package wizard

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"sort"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// ChefRecipeSummary rispecchia un elemento dell'output JSON di `chef list --json`.
type ChefRecipeSummary struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Category    string `json:"category"`
	Description string `json:"description"`
	Path        string `json:"path"`
	Version     int    `json:"version"`
}

// ChefStepSummary rispecchia uno step nell'output JSON di `chef show <ricetta> --json`.
type ChefStepSummary struct {
	Kind   string `json:"kind"`
	Target string `json:"target"`
	Detail string `json:"detail"`
}

// ChefRecipeDetail rispecchia l'output completo di `chef show <ricetta> --json`.
type ChefRecipeDetail struct {
	Version     int               `json:"version"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Category    string            `json:"category"`
	Author      string            `json:"author"`
	Tags        []string          `json:"tags"`
	Distros     []string          `json:"distros"`
	Includes    []string          `json:"includes"`
	Variables   map[string]string `json:"variables"`
	SourcePath  string            `json:"source_path"`
	Steps       []ChefStepSummary `json:"steps"`
}

const (
	chefFocusList = iota
	chefFocusRoot
	chefFocusActions
	chefFocusCount
)

const (
	chefActionDryRun = iota
	chefActionCookYes
	chefActionGet
	chefActionReload
	chefActionCount
)

type chefViewState struct {
	available   bool
	chefPath    string
	loadErr     string
	recipes     []ChefRecipeSummary
	selectedIdx int
	details     map[string]ChefRecipeDetail

	focus     int
	actionIdx int
	rootInput textinput.Model
}

func newChefViewState(sys SystemStatus) chefViewState {
	ri := textinput.New()
	ri.Prompt = ""
	ri.Placeholder = "/"
	ri.CharLimit = 128
	ri.Width = 36
	ri.SetValue("/")

	st := chefViewState{
		details:   make(map[string]ChefRecipeDetail),
		focus:     chefFocusList,
		actionIdx: chefActionDryRun,
		rootInput: ri,
	}
	st.reload(sys)
	return st
}

func (c *chefViewState) reload(sys SystemStatus) {
	c.available = sys.ChefFound
	c.chefPath = sys.ChefPath
	c.loadErr = ""
	c.recipes = nil
	c.details = make(map[string]ChefRecipeDetail)

	if !sys.ChefFound || sys.ChefPath == "" {
		return
	}

	out, err := exec.Command(sys.ChefPath, "list", "--json").Output()
	if err != nil {
		c.loadErr = fmt.Sprintf("Impossibile interrogare 'chef list --json': %v", err)
		return
	}
	var list []ChefRecipeSummary
	if err := json.Unmarshal(out, &list); err != nil {
		c.loadErr = fmt.Sprintf("Risposta JSON non valida da 'chef list --json': %v", err)
		return
	}
	c.recipes = list
	if c.selectedIdx >= len(c.recipes) {
		c.selectedIdx = 0
	}
	if len(c.recipes) == 0 {
		c.focus = chefFocusActions
		c.actionIdx = chefActionGet
	} else {
		c.ensureSelectedDetailLoaded()
	}
}

func (c *chefViewState) ensureSelectedDetailLoaded() {
	if !c.available || len(c.recipes) == 0 || c.selectedIdx < 0 || c.selectedIdx >= len(c.recipes) {
		return
	}
	id := c.recipes[c.selectedIdx].ID
	if _, ok := c.details[id]; ok {
		return
	}
	out, err := exec.Command(c.chefPath, "show", id, "--json").Output()
	if err != nil {
		return
	}
	var det ChefRecipeDetail
	if json.Unmarshal(out, &det) == nil {
		c.details[id] = det
	}
}

func (c *chefViewState) blurAll() {
	c.rootInput.Blur()
}

func (c *chefViewState) syncFocus() tea.Cmd {
	c.blurAll()
	if c.available && c.focus == chefFocusRoot {
		return c.rootInput.Focus()
	}
	return nil
}

func (c chefViewState) isTextFocused() bool {
	return c.available && c.focus == chefFocusRoot
}

func (c chefViewState) selectedRecipeID() string {
	if len(c.recipes) == 0 || c.selectedIdx < 0 || c.selectedIdx >= len(c.recipes) {
		return ""
	}
	return c.recipes[c.selectedIdx].ID
}

// BuildChefCookSpec costruisce il comando `chef cook <ricetta> --dry-run` oppure `--yes`.
func (c chefViewState) BuildChefCookSpec(dryRun bool) (CommandSpec, error) {
	id := c.selectedRecipeID()
	if id == "" {
		return CommandSpec{}, fmt.Errorf("nessuna ricetta selezionata")
	}
	args := []string{"cook", id}
	if dryRun {
		args = append(args, "--dry-run")
	} else {
		args = append(args, "--yes")
	}
	root := strings.TrimSpace(c.rootInput.Value())
	if root != "" && root != "/" {
		args = append(args, "--root", root)
	}

	title := fmt.Sprintf("Applicazione Ricetta Chef (%s)", id)
	if dryRun {
		title = fmt.Sprintf("Simulazione Ricetta Chef (%s --dry-run)", id)
	}

	return CommandSpec{
		Title:     title,
		Binary:    "chef",
		Args:      args,
		NeedsRoot: !dryRun,
	}, nil
}

func (c chefViewState) buildChefGetSpec() CommandSpec {
	return CommandSpec{
		Title:     "Sincronizzazione Dispensa Ricette Remota (chef get)",
		Binary:    "chef",
		Args:      []string{"get"},
		NeedsRoot: false,
		OnSuccess: hookReloadChef,
	}
}

func (c chefViewState) previewLine(sys SystemStatus) string {
	if !c.available {
		return "chef non installato nel PATH"
	}
	switch c.actionIdx {
	case chefActionDryRun:
		if spec, err := c.BuildChefCookSpec(true); err == nil {
			return PreviewCommandLine(spec, sys)
		}
		return "chef list --json"
	case chefActionCookYes:
		if spec, err := c.BuildChefCookSpec(false); err == nil {
			return PreviewCommandLine(spec, sys)
		}
		return "sudo chef cook <ricetta> --yes"
	case chefActionGet:
		return PreviewCommandLine(c.buildChefGetSpec(), sys)
	default:
		return "chef list --json"
	}
}

func (m Model) updateChefView(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	// Gestione garbata quando `chef` non è installato sul sistema
	if !m.chef.available {
		if key == "enter" || key == " " || key == "r" || key == "R" {
			m.sys = ProbeSystemStatus(m.opts.EggsBin, m.opts.ChefBin)
			m.chef.reload(m.sys)
			if m.chef.available {
				m.bannerInfo = fmt.Sprintf("Binario 'chef' rilevato in %s!", m.sys.ChefPath)
			} else {
				m.bannerInfo = "Il binario 'chef' non risulta ancora presente nel PATH."
			}
		}
		return m, nil
	}

	switch m.chef.focus {
	case chefFocusList:
		switch key {
		case "up", "k":
			if len(m.chef.recipes) > 0 {
				m.chef.selectedIdx = (m.chef.selectedIdx - 1 + len(m.chef.recipes)) % len(m.chef.recipes)
				m.chef.ensureSelectedDetailLoaded()
			}
		case "down", "j":
			if len(m.chef.recipes) > 0 {
				m.chef.selectedIdx = (m.chef.selectedIdx + 1) % len(m.chef.recipes)
				m.chef.ensureSelectedDetailLoaded()
			}
		case "right", "enter":
			m.chef.focus = chefFocusActions
			return m, m.chef.syncFocus()
		case "r", "R":
			m.chef.reload(m.sys)
			m.bannerInfo = "Dispensa ricette chef ricaricata."
		}
		return m, nil

	case chefFocusRoot:
		switch key {
		case "up":
			if len(m.chef.recipes) > 0 {
				m.chef.focus = chefFocusList
			} else {
				m.chef.focus = chefFocusActions
			}
			return m, m.chef.syncFocus()
		case "down", "enter":
			m.chef.focus = chefFocusActions
			return m, m.chef.syncFocus()
		}
		var cmd tea.Cmd
		m.chef.rootInput, cmd = m.chef.rootInput.Update(msg)
		return m, cmd

	case chefFocusActions:
		switch key {
		case "up":
			m.chef.focus = chefFocusRoot
			return m, m.chef.syncFocus()
		case "down":
			if len(m.chef.recipes) > 0 {
				m.chef.focus = chefFocusList
				return m, m.chef.syncFocus()
			}
		case "left", "h":
			m.chef.actionIdx = (m.chef.actionIdx - 1 + chefActionCount) % chefActionCount
		case "right", "l":
			m.chef.actionIdx = (m.chef.actionIdx + 1) % chefActionCount
		case "enter", " ":
			switch m.chef.actionIdx {
			case chefActionDryRun:
				spec, err := m.chef.BuildChefCookSpec(true)
				if err != nil {
					m.bannerErr = err.Error()
					return m, nil
				}
				return m, m.requestCommand(spec)
			case chefActionCookYes:
				spec, err := m.chef.BuildChefCookSpec(false)
				if err != nil {
					m.bannerErr = err.Error()
					return m, nil
				}
				return m, m.requestCommand(spec)
			case chefActionGet:
				return m, m.requestCommand(m.chef.buildChefGetSpec())
			case chefActionReload:
				m.sys = ProbeSystemStatus(m.opts.EggsBin, m.opts.ChefBin)
				m.chef.reload(m.sys)
				m.bannerInfo = fmt.Sprintf("Ricaricate %d ricette da chef.", len(m.chef.recipes))
			}
		}
		return m, nil
	}

	return m, nil
}

func (m Model) renderChefView(width int) string {
	c := m.chef
	var rows []string
	rows = append(rows, styleSection.Render("GESTIONE RICETTE & COSTUMI (PENGUINS-CHEF)"))
	rows = append(rows, "")

	if !c.available {
		rows = append(rows,
			styleWarn.Render("Il binario 'chef' non è installato su questo sistema (non trovato nel PATH)."),
			"",
			"La sezione Chef è opzionale e completamente disaccoppiata: tutte le funzioni di `eggs`",
			"(Produce ISO, Installazione Sistema, Configurazione) restano pienamente operative.",
			"",
			styleDim.Render("Per abilitare questa scheda installa l'eseguibile autonomo `chef` in /usr/bin/chef"),
			styleDim.Render("(es. `make chef && sudo make install-chef`) e premi Invio per ricontrollare il PATH."),
			"",
			"  "+styleButtonActive.Render("▶ Ricontrolla PATH ◀"),
		)
		return stylePanelBox.Width(width).Render(lipgloss.JoinVertical(lipgloss.Left, rows...))
	}

	if c.loadErr != "" {
		rows = append(rows, styleErr.Render(c.loadErr), "")
	}

	// Lista ricette + Dettaglio ricetta selezionata
	if len(c.recipes) == 0 {
		rows = append(rows,
			styleDim.Render("Nessuna ricetta YAML trovata nelle dispense locali (~/.chef/recipes, /etc/penguins-chef/recipes)."),
			styleDim.Render("Usa 'Scarica Dispensa (chef get)' qui sotto per sincronizzare il repository remoto."),
		)
	} else {
		listW := maxInt(28, (width-10)/3)
		detW := maxInt(36, width-listW-10)

		var listLines []string
		listTitle := "Ricette disponibili"
		if c.focus == chefFocusList {
			listTitle = "→ Ricette disponibili"
		}
		listLines = append(listLines, styleBold.Render(listTitle))

		start, end := visibleWindow(c.selectedIdx, len(c.recipes), 8)
		for i := start; i < end; i++ {
			r := c.recipes[i]
			label := r.ID
			if r.Category != "" && !strings.Contains(label, "/") {
				label = r.Category + "/" + label
			}
			label = truncateLine(label, listW-4)
			if i == c.selectedIdx {
				if c.focus == chefFocusList {
					listLines = append(listLines, styleCyan.Bold(true).Render("▶ "+label))
				} else {
					listLines = append(listLines, styleBold.Render("• "+label))
				}
			} else {
				listLines = append(listLines, styleDim.Render("  "+label))
			}
		}

		var detLines []string
		sel := c.recipes[c.selectedIdx]
		det, hasDet := c.details[sel.ID]
		if !hasDet {
			detLines = append(detLines,
				styleBold.Render(sel.ID),
				orFallback(sel.Description, "(nessuna descrizione)"),
				styleDim.Render("Path: "+sel.Path),
			)
		} else {
			title := fmt.Sprintf("%s (v%d)", orFallback(det.Name, sel.ID), maxInt(1, det.Version))
			detLines = append(detLines, styleCyan.Bold(true).Render(title))
			if det.Description != "" {
				detLines = append(detLines, truncateLine(det.Description, detW-2))
			}
			metaParts := []string{}
			if det.Category != "" {
				metaParts = append(metaParts, "cat:"+det.Category)
			}
			if len(det.Distros) > 0 {
				metaParts = append(metaParts, "distro:"+strings.Join(det.Distros, ","))
			}
			if len(metaParts) > 0 {
				detLines = append(detLines, styleDim.Render(strings.Join(metaParts, " · ")))
			}
			if len(det.Variables) > 0 {
				keys := make([]string, 0, len(det.Variables))
				for k := range det.Variables {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				var kv []string
				for _, k := range keys {
					kv = append(kv, fmt.Sprintf("%s=%s", k, det.Variables[k]))
				}
				detLines = append(detLines, styleDim.Render("Vars: "+truncateLine(strings.Join(kv, ", "), detW-8)))
			}

			detLines = append(detLines, styleBold.Render(fmt.Sprintf("Step (%d):", len(det.Steps))))
			maxSteps := 5
			for i, st := range det.Steps {
				if i >= maxSteps {
					detLines = append(detLines, styleDim.Render(fmt.Sprintf("  … +%d altri step", len(det.Steps)-maxSteps)))
					break
				}
				line := fmt.Sprintf("  [%s] %s", st.Kind, st.Target)
				if st.Detail != "" {
					line += " (" + st.Detail + ")"
				}
				detLines = append(detLines, truncateLine(line, detW-2))
			}
		}

		leftBox := styleCmdBox.Width(listW).Render(strings.Join(listLines, "\n"))
		rightBox := styleCmdBox.Width(detW).Render(strings.Join(detLines, "\n"))
		rows = append(rows, lipgloss.JoinHorizontal(lipgloss.Top, leftBox, "  ", rightBox))
	}

	rootCur := "  "
	rootLbl := styleDim.Render("Target Root (--root):")
	if c.focus == chefFocusRoot {
		rootCur = styleCyan.Bold(true).Render("→ ")
		rootLbl = styleBold.Render("Target Root (--root):")
	}
	rows = append(rows, "", fmt.Sprintf("%s%-24s %s", rootCur, rootLbl, c.rootInput.View()))

	actions := []string{
		"Simula (--dry-run)",
		"Applica (--yes)",
		"Scarica Dispensa (get)",
		"Ricarica Lista",
	}
	var btns []string
	for i, a := range actions {
		if c.focus == chefFocusActions && c.actionIdx == i {
			btns = append(btns, styleButtonActive.Render("▶ "+a+" ◀"))
		} else if c.actionIdx == i {
			btns = append(btns, styleCyan.Render("[ "+a+" ]"))
		} else {
			btns = append(btns, styleButtonIdle.Render(a))
		}
	}
	actCur := "  "
	if c.focus == chefFocusActions {
		actCur = styleCyan.Bold(true).Render("→ ")
	}
	rows = append(rows, "", actCur+strings.Join(btns, "  "))

	rows = append(rows, "", renderCommandPreviewBox(width, c.previewLine(m.sys)))
	rows = append(rows, styleDim.Render("↑/↓ seleziona ricetta/campo · ←/→ scegli azione · Enter conferma"))

	return stylePanelBox.Width(width).Render(lipgloss.JoinVertical(lipgloss.Left, rows...))
}

func visibleWindow(selected, total, size int) (int, int) {
	if total <= size {
		return 0, total
	}
	start := selected - size/2
	if start < 0 {
		start = 0
	}
	end := start + size
	if end > total {
		end = total
		start = end - size
	}
	return start, end
}
