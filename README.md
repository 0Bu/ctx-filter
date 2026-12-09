# ai-filter

Einheitliches Vorfilter-CLI und interaktive Terminal-UI (`htop` + `k9s`-Stil) für KI-Coding-Agenten (Standard-Backend: OpenAI `gpt-6-luna` im Flex-Tarif, Fallback: `gpt-6-luna` Standard / Luna; DeepSeek `deepseek-flash` über `--backend deepseek`).

## Architektur
- **Ein einziges Go-Binary (`~/.local/bin/ai-filter`):** Vereint alle Vorfilter-Modi (`run`, `read`, `map`, `log`, `diff`, `hygiene`, `commit`, `ask`), Statistik-/Spool-/Cooldown-Verwaltung (`stats`) und die Bubble-Tea-TUI (`tui` / `watch` bzw. Aufruf ohne Argumente im Terminal) in-process.
- **Kompatibilität:** `~/.local/bin/agy-filter` zeigt als Symlink auf `ai-filter`; `agy-deepseek`, `agy-openai` und `~/.local/bin/openai-filter` funktionieren nahtlos weiter. Umgebungsvariablen unterstützen bevorzugt `AI_FILTER_*` / `AI_*` mit Fallback auf `AGY_FILTER_*` / `AGY_*`.
- **Repair-Lock-Integration:** Der unabhängige Session-Coordinator `~/.local/bin/agy-filter-repair-lock` bleibt eigenständig; Status über `agy-filter-repair-lock status`, Cache-Bereinigung in der TUI (`x` mit Bestätigung).

## Build & Installation
```bash
go test ./...
go build -o ~/.local/bin/ai-filter ./cmd/ai-filter
```

## Zuverlässigkeit, Timeouts & Logs
- `log [-q "Frage"] [<datei...>]`: Akzeptiert Log-Dateien direkt als Argumente (oder per Pipe auf `stdin`); bei Terminal-`stdin` (PTY) ohne Datei bricht `log` sofort mit Exit-Code `2` ab statt zu hängen.
- `AI_FILTER_CMD_TIMEOUT_S` (Standard: `900` Sekunden, `0` = aus): Begrenzt `run`-Befehle inklusive Kindprozessgruppe (`SIGTERM` → `SIGKILL`, Exit-Code `124`).
- `AI_FILTER_HEARTBEAT_S` (Standard: `20` Sekunden, `0` = aus): Schreibt bei längeren Befehlen bzw. API-Aufrufen periodische Fortschrittszeilen auf `stderr`.
- `AI_OPENAI_SERVICE_TIER` (Standard: `flex` = 50 % günstiger; `default`/`standard` für regulären Tarif) und `AI_OPENAI_FLEX_FALLBACK` (Standard: `1` = automatischer 1× Fallback auf Standard bei Flex-Kapazitätsengpass `429`/`503`/`504`, Timeout oder `400` wegen `service_tier`).

## TUI-Bedienung (`ai-filter` / `ai-filter tui` / `ai-filter watch`)
- `1` / `2` / `3` oder `Tab` / `Shift+Tab`: Views wechseln (*Übersicht*, *Aufrufe*, *Workspaces & Health*)
- `j` / `k`, `↑` / `↓`, `PgUp` / `PgDn`, `g` / `G`: Navigation (oder Mausrad & Klick auf Tabs/Zeilen)
- `m`: Maus-Steuerung an-/ausschalten (aus für native Text-Markierung im Terminal)
- `p`: `pass-direct` ein-/ausblenden
- `b` / `o` / `w` / `s` / `/`: Backend / Modus / Workspace filtern, sortieren, inkrementelle Suche
- `Enter`: Aufruf-Details öffnen (Tab 2) bzw. Workspace in Aufrufen filtern (Tab 3)
- `r`: Balance aktualisieren · `d`: Spool drainen · `c`: Cooldown löschen (mit Rückfrage) · `x`: Repair-Lock `unfixable`-Cache leeren (mit Rückfrage)
- `?`: Hilfe · `q` / `Ctrl+C`: Beenden
