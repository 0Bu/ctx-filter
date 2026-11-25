package main

import (
	"flag"
	"fmt"
	"os"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"agy-filter-tui/internal/data"
	"agy-filter-tui/internal/ui"
)

const version = "1.0.0"

func main() {
	interval := flag.Duration("interval", 2*time.Second, "Polling-Intervall für Stats und Repair-Lock")
	limit := flag.Int("limit", 500, "Maximale Anzahl geladener Aufrufe in der Historie")
	showAll := flag.Bool("all", false, "pass-direct-Aufrufe beim Start direkt einblenden")
	agyFilterBin := flag.String("agy-filter", data.DefaultAgyFilterBin, "Pfad zum agy-filter CLI")
	repairLockBin := flag.String("repair-lock", data.DefaultRepairLock, "Pfad zum agy-filter-repair-lock CLI")
	showVersion := flag.Bool("version", false, "Version anzeigen und beenden")
	flag.Parse()

	if *showVersion {
		fmt.Printf("agy-tui %s\n", version)
		return
	}
	if *interval < 200*time.Millisecond {
		fmt.Fprintln(os.Stderr, "[agy-tui] --interval muss mindestens 200ms betragen")
		os.Exit(1)
	}
	if *limit < 0 {
		fmt.Fprintln(os.Stderr, "[agy-tui] --limit muss >= 0 sein")
		os.Exit(1)
	}

	client := data.NewExecClient(*agyFilterBin, *repairLockBin)
	model := ui.NewModel(client, ui.Config{
		Interval:       *interval,
		Limit:          *limit,
		ShowPassDirect: *showAll,
	})

	prog := tea.NewProgram(model, tea.WithAltScreen())
	if _, err := prog.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "[agy-tui] TUI-Fehler: %v\n", err)
		os.Exit(1)
	}
}
