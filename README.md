# ctx-filter (`ctx`)

Einheitliches Vorfilter-CLI (`~/.local/bin/ctx`) und interaktive Terminal-UI (`htop` + `k9s`-Stil) für KI-Coding-Agenten (Standard-Backend: OpenAI `gpt-6-luna` Standard / Luna, Fallback: DeepSeek `deepseek-flash`; optional 50-%-Flex-Tarif über `--backend flex` oder `CTX_OPENAI_SERVICE_TIER=flex` mit Fallback auf Luna Standard).

## Architektur
- **Ein einziges Go-Binary (`~/.local/bin/ctx`):** Vereint alle Vorfilter-Modi (`run`, `read`, `map`, `log`, `diff`, `hygiene`, `commit`, `ask`), Statistik-/Spool-/Cooldown-/Audit-Verwaltung (`stats`), den Session-Coordinator (`repair-lock`) und die Bubble-Tea-TUI (`tui` / `watch` bzw. Aufruf ohne Argumente im Terminal) in-process — ohne Symlinks oder externe Hilfsskripte.
- **Einheitliche Umgebungsvariablen & XDG-Datenpfad:** Alle Konfigurationen laufen über `CTX_FILTER_*` / `CTX_OPENAI_*` / `CTX_DEEPSEEK_*`; Statistiken, Response-Cache und `tee`-Roh-Logs liegen einheitlich unter `~/.local/state/ctx-filter/` (`stats/{openai,deepseek,local}.jsonl`, `cache/`, `tee/`, `spool/`).

## Build & Installation
```bash
go test ./...
go build -o ~/.local/bin/ctx ./cmd/ctx
```

## Zuverlässigkeit, Timeouts & Logs
- `log [-q "Frage"] [<datei...>]`: Akzeptiert Log-Dateien direkt als Argumente (oder per Pipe auf `stdin`); bei Terminal-`stdin` (PTY) ohne Datei bricht `log` sofort mit Exit-Code `2` ab statt zu hängen.
- `CTX_FILTER_CMD_TIMEOUT_S` (Standard: `900` Sekunden, `0` = aus): Begrenzt `run`-Befehle inklusive Kindprozessgruppe (`SIGTERM` → `SIGKILL`, Exit-Code `124`).
- `CTX_FILTER_HEARTBEAT_S` (Standard: `20` Sekunden, `0` = aus): Schreibt bei längeren Befehlen bzw. API-Aufrufen periodische Fortschrittszeilen auf `stderr`.
- `CTX_OPENAI_SERVICE_TIER` (Standard: `default` = regulärer Luna-Tarif; `flex` = 50 % günstiger) und `CTX_OPENAI_FLEX_FALLBACK` (Standard: `1` = automatischer 1× Fallback von Flex auf Standard bei `429`/`503`/`504`, Timeout oder `400` wegen `service_tier`).
- `CTX_FILTER_CACHE` (Standard: `1`, `0` = aus) und `CTX_FILTER_CACHE_TTL_S` (Standard: `1200` Sekunden = 20 Min.): Lokaler SHA-256-Antwort-Cache für idempotente Vorfilter-Anfragen (`run`, `read`, `diff`, `hygiene`, `log`, `commit`).
- `CTX_FILTER_TEE` (Standard: `1`, `0` = aus) und `CTX_FILTER_TEE_MAX_FILES` (Standard: `20`): Archiviert bei fehlgeschlagenen `run`-Aufrufen (`exitCode != 0`) oder großen gekürzten Outputs (≥ 16 KB) das bereinigte und Secret-redacted Roh-Log im Ringbuffer (`~/.local/state/ctx-filter/tee/`) und gibt `[Roh-Log: <pfad>]` aus.
- **Lokale Vorfilterung (`prestrip` & `passthrough`):** Entfernt Build-/Docker-/APT-/esptool-Noise, bestandene Testzeilen, repetitive Log-Muster sowie generierte Diff-Hunks (`go.sum`, `.pb.go`, `.snap`, Lockfiles) und reicht kompakte Outputs (inkl. `diff`) direkt ohne API-Call durch.
- **Audit, `cmd_slug` & Agenten-Compliance (`stats --audit`):** `run`-Aufrufe protokollieren den harmlosen Befehls-Slug (`cmd_slug`) in `stats/{openai,local}.jsonl`; `ctx stats --audit [--days 7] [--json]` liefert eine Read-only-Auswertung über 24h- & Mehrtages-Trends, Top-Kostentreiber, Anomalien (>60k Tokens nach Prestrip, <20 % Ersparnis, >20 s, Duplikat-Verdacht), `tee`-Logs sowie die 24h-Agenten-Nutzung (`agent_usage`) auf Basis lokaler Transkripte.
- **Repair-Lock (`repair-lock`):** Eingebauter Session-Coordinator (`ctx repair-lock acquire|heartbeat|release|wait|status|clear-cache`) unter `/tmp/ctx-filter-repair-<uid>`.

## TUI-Bedienung (`ctx` / `ctx tui` / `ctx watch`)
- `1`–`4` oder `Tab` / `Shift+Tab`: Views wechseln (*Übersicht*, *Aufrufe*, *Audit & Trends*, *Workspaces & Health*)
- `j` / `k`, `↑` / `↓`, `PgUp` / `PgDn`, `g` / `G`: Navigation (oder Mausrad & Klick auf Tabs, Spaltenheader & Zeilen)
- `Space` / `R`: Live-Refresh pausieren/fortsetzen · alle Daten sofort neu laden
- `t`: Zeitraum in *Übersicht* (`Gesamt` / `7 Tage` / `Heute`) bzw. Fenster in *Audit* (`7d` / `14d` / `30d`) umschalten
- `i`: Split-Pane Aufruf-Inspector in *Aufrufe* ein-/ausschalten (≥ 96 Spalten)
- `h` / `l` (`←` / `→`): Bereich in *Audit* bzw. Fokus *Workspaces* / *Health* wechseln
- `m`: Maus-Steuerung an-/ausschalten (aus für native Text-Markierung im Terminal)
- `p`: `pass-direct` ein-/ausblenden
- `b` / `o` / `w` / `f` / `s` / `S` / `/`: Backend / Modus / Workspace / Repo-Filter, Sortierung & Richtung, inkrementelle Suche (inkl. `cmd_slug`)
- `Enter`: Aufruf-Details öffnen (Tab 1/2/3-Anomalien), Kostentreiber in *Aufrufe* öffnen (Tab 3) bzw. Workspace in *Aufrufe* filtern (Tab 4)
- `r`: Balance aktualisieren · `d`: Spool drainen · `c`: Cooldown löschen (mit Rückfrage) · `x`: Repair-Lock `unfixable`-Cache leeren (mit Rückfrage)
- `?`: Hilfe · `q` / `Ctrl+C`: Beenden
