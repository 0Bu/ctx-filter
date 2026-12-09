# ai-filter

Einheitliches Vorfilter-CLI und interaktive Terminal-UI (`htop` + `k9s`-Stil) für KI-Coding-Agenten (Standard-Backend: OpenAI `gpt-6-luna` Standard / Luna, Fallback: DeepSeek `deepseek-flash`; optional 50-%-Flex-Tarif über `--backend flex` oder `AI_OPENAI_SERVICE_TIER=flex` mit Fallback auf Luna Standard).

## Architektur
- **Ein einziges Go-Binary (`~/.local/bin/ai-filter`):** Vereint alle Vorfilter-Modi (`run`, `read`, `map`, `log`, `diff`, `hygiene`, `commit`, `ask`), Statistik-/Spool-/Cooldown-/Audit-Verwaltung (`stats`), den Session-Coordinator (`repair-lock`) und die Bubble-Tea-TUI (`tui` / `watch` bzw. Aufruf ohne Argumente im Terminal) in-process — ohne Symlinks oder externe Hilfsskripte.
- **Einheitliche Umgebungsvariablen & XDG-Datenpfad:** Alle Konfigurationen laufen über `AI_FILTER_*` / `AI_OPENAI_*` / `AI_DEEPSEEK_*`; Statistiken, Response-Cache und `tee`-Roh-Logs liegen einheitlich unter `~/.local/state/ai-filter/` (`stats/{openai,deepseek,local}.jsonl`, `cache/`, `tee/`, `spool/`).

## Build & Installation
```bash
go test ./...
go build -o ~/.local/bin/ai-filter ./cmd/ai-filter
```

## Zuverlässigkeit, Timeouts & Logs
- `log [-q "Frage"] [<datei...>]`: Akzeptiert Log-Dateien direkt als Argumente (oder per Pipe auf `stdin`); bei Terminal-`stdin` (PTY) ohne Datei bricht `log` sofort mit Exit-Code `2` ab statt zu hängen.
- `AI_FILTER_CMD_TIMEOUT_S` (Standard: `900` Sekunden, `0` = aus): Begrenzt `run`-Befehle inklusive Kindprozessgruppe (`SIGTERM` → `SIGKILL`, Exit-Code `124`).
- `AI_FILTER_HEARTBEAT_S` (Standard: `20` Sekunden, `0` = aus): Schreibt bei längeren Befehlen bzw. API-Aufrufen periodische Fortschrittszeilen auf `stderr`.
- `AI_OPENAI_SERVICE_TIER` (Standard: `default` = regulärer Luna-Tarif; `flex` = 50 % günstiger) und `AI_OPENAI_FLEX_FALLBACK` (Standard: `1` = automatischer 1× Fallback von Flex auf Standard bei `429`/`503`/`504`, Timeout oder `400` wegen `service_tier`).
- `AI_FILTER_CACHE` (Standard: `1`, `0` = aus) und `AI_FILTER_CACHE_TTL_S` (Standard: `1200` Sekunden = 20 Min.): Lokaler SHA-256-Antwort-Cache für idempotente Vorfilter-Anfragen (`run`, `read`, `diff`, `hygiene`, `log`, `commit`).
- `AI_FILTER_TEE` (Standard: `1`, `0` = aus) und `AI_FILTER_TEE_MAX_FILES` (Standard: `20`): Archiviert bei fehlgeschlagenen `run`-Aufrufen (`exitCode != 0`) oder großen gekürzten Outputs (≥ 16 KB) das bereinigte und Secret-redacted Roh-Log im Ringbuffer (`~/.local/state/ai-filter/tee/`) und gibt `[Roh-Log: <pfad>]` aus.
- **Lokale Vorfilterung (`prestrip` & `passthrough`):** Entfernt Build-/Docker-/APT-/esptool-Noise, bestandene Testzeilen, repetitive Log-Muster sowie generierte Diff-Hunks (`go.sum`, `.pb.go`, `.snap`, Lockfiles) und reicht kompakte Outputs (inkl. `diff`) direkt ohne API-Call durch.
- **Audit, `cmd_slug` & Agenten-Compliance (`stats --audit`):** `run`-Aufrufe protokollieren den harmlosen Befehls-Slug (`cmd_slug`) in `stats/openai.jsonl` / `stats/local.jsonl`; `ai-filter stats --audit [--days 7] [--json]` liefert eine Read-only-Auswertung über 24h- & Mehrtages-Trends, Top-Kostentreiber, Anomalien (>60k Tokens nach Prestrip, <20 % Ersparnis, >20 s, Duplikat-Verdacht), `tee`-Logs sowie die 24h-Agenten-Nutzung (`agent_usage`) auf Basis lokaler Transkripte.
- **Repair-Lock (`repair-lock`):** Eingebauter Session-Coordinator (`ai-filter repair-lock acquire|heartbeat|release|wait|status|clear-cache`) unter `/tmp/ai-filter-repair-<uid>`.

## TUI-Bedienung (`ai-filter` / `ai-filter tui` / `ai-filter watch`)
- `1` / `2` / `3` oder `Tab` / `Shift+Tab`: Views wechseln (*Übersicht*, *Aufrufe*, *Workspaces & Health*)
- `j` / `k`, `↑` / `↓`, `PgUp` / `PgDn`, `g` / `G`: Navigation (oder Mausrad & Klick auf Tabs/Zeilen)
- `m`: Maus-Steuerung an-/ausschalten (aus für native Text-Markierung im Terminal)
- `p`: `pass-direct` ein-/ausblenden
- `b` / `o` / `w` / `s` / `/`: Backend / Modus / Workspace filtern, sortieren, inkrementelle Suche
- `Enter`: Aufruf-Details öffnen (Tab 2) bzw. Workspace in Aufrufen filtern (Tab 3)
- `r`: Balance aktualisieren · `d`: Spool drainen · `c`: Cooldown löschen (mit Rückfrage) · `x`: Repair-Lock `unfixable`-Cache leeren (mit Rückfrage)
- `?`: Hilfe · `q` / `Ctrl+C`: Beenden
