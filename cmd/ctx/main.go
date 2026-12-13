package main

import (
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-isatty"

	"github.com/0Bu/ctx-filter/v3/internal/data"
	"github.com/0Bu/ctx-filter/v3/internal/filter"
	"github.com/0Bu/ctx-filter/v3/internal/ui"
)

func isTerminal(f *os.File) bool {
	if f == nil {
		return false
	}
	fd := f.Fd()
	return isatty.IsTerminal(fd) || isatty.IsCygwinTerminal(fd)
}

func launchTUI(cfg filter.TUIConfig) int {
	client := filter.NewDirectClient(cfg.LocalOnly)
	model := ui.NewModel(client, ui.Config{
		Interval:       cfg.Interval,
		Limit:          cfg.Limit,
		ShowPassDirect: cfg.ShowPassDirect,
		NoBalance:      cfg.NoBalance,
	})
	prog := tea.NewProgram(model, tea.WithAltScreen(), tea.WithMouseCellMotion())
	if _, err := prog.Run(); err != nil {
		fmt.Fprintf(os.Stderr, data.Tr("[ctx] TUI-Fehler: %v\n", "[ctx] TUI error: %v\n"), err)
		return 1
	}
	return 0
}

func main() {
	code := filter.RunCLI(
		os.Args,
		os.Stdin,
		isTerminal(os.Stdin),
		os.Stdout,
		isTerminal(os.Stdout),
		os.Stderr,
		launchTUI,
	)
	os.Exit(code)
}
