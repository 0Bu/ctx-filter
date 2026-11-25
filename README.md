# agy-tui

Interaktive Terminal-UI (`htop` + `k9s`-Stil) für `~/.local/bin/agy-filter` und `~/.local/bin/agy-filter-repair-lock`.

## Architektur
- **Single Source of Truth:** Alle Statistiken, Token-Aggregationen, Spool-Metadaten, Tarif-Badges und Quota-Cooldowns stammen direkt aus dem schreibgeschützten JSON-Endpunkt `agy-filter stats --json --no-balance` (Polling alle 2s).
- **Non-blocking Balance:** Der DeepSeek-Balance-Abruf erfolgt asynchron beim Start, alle 5 Minuten sowie manuell (`r`) über `agy-filter stats --json --balance-only`.
- **Repair-Lock-Integration:** Status über `agy-filter-repair-lock status`, Cache-Bereinigung über `agy-filter-repair-lock clear-cache` (`x` mit Bestätigung).

## Build & Installation
```bash
go test ./...
go build -o ~/.local/bin/agy-tui ./cmd/agy-tui
```

## Bedienung
- `1` / `2` / `3` oder `Tab` / `Shift+Tab`: Views wechseln (*Übersicht*, *Aufrufe*, *Workspaces & Health*)
- `j` / `k`, `↑` / `↓`, `PgUp` / `PgDn`, `g` / `G`: Navigation
- `p`: `pass-direct` ein-/ausblenden
- `b` / `m` / `w` / `s` / `/`: Backend / Modus / Workspace filtern, sortieren, inkrementelle Suche
- `Enter`: Aufruf-Details öffnen (Tab 2) bzw. Workspace in Aufrufen filtern (Tab 3)
- `r`: Balance aktualisieren · `d`: Spool drainen · `c`: Cooldown löschen (mit Rückfrage) · `x`: Repair-Lock `unfixable`-Cache leeren (mit Rückfrage)
- `?`: Hilfe · `q` / `Ctrl+C`: Beenden
