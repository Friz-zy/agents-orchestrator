# Dependency Security Audit — Supply Chain Anti-Trojan Report

Дата аудита: 2026-08-25
Методика: `scripts/deps-audit.sh` (гейт внутри `make ci`)
Область: **только бинарно-достижимые модули** (24 шт. из 52 в графе)

## Почему это защищает от «волн npm»

| Вектор npm-атак | Чем закрыт в Go / у нас |
|---|---|
| install/postinstall скрипты при установке | В Go их **не существует**: `go get` никогда не исполняет код пакета; код выполняется только после явной компиляции в наш бинарник |
| Подмена содержимого версии на прокси/зеркале | Глобальная нотализация sum.golang.org: первые увидевшие байты фиксируются подписанным transparency log, все последующие сверяются (`go mod verify`: all modules verified) |
| Тихий апгрейд на взломанную версию | go.mod пинирует точные версии; обновления — отдельные reviewable диффы (в этой сессии: x/text v0.3.8→v0.41.0, x/mod →v0.40.0) |
| Typosquatting | Прямых зависимостей всего 2 (yaml.v3, modernc.org/sqlite), обе — многолетние проекты |
| Скомпрометированный maintainer публикует «новую версию» | Остаточный риск; митигируется: минимальное число зависимостей, reputation-review при апгрейде, волны OSV/GHSA + govulncheck ловят задним числом быстро, `go mod vendor` как ядерная опция (не включён: modernc.org/libc раздула бы репозиторий на десятки МБ) |

## Результаты по базам

| База | Результат |
|---|---|
| sum.golang.org нотализация + go mod verify | ✅ all modules verified |
| Go Vulnerability Database (govulncheck, call-graph reachability) | ✅ No vulnerabilities found |
| OSV batch (агрегирует GHSA + Go vulndb + **MAL-\*** known-malicious) | ✅ 0 хитов по 24 достижимым модулям |

История remediation в этой сессии: x/text v0.3.8 → v0.41.0 (GO-2026-5970,
DoS infinite loop), x/mod v0.36.0 → v0.40.0 (GO-2026-6179/6180, sumdb
verification bypass). Наш код ни один из этих пакетов напрямую не импортирует
(экспозиция была транзитивной через TUI-дерево).

## Полная таблица: бинарно-достижимые модули

| Пакет | Версия | Тип | Go vulndb | OSV/GHSA/MAL- | Нотализация | Примечание |
|---|---|---|---|---|---|---|
| `github.com/aymanbagabas/go-osc52/v2` | `v2.0.1` | indirect | ✅ нет | ✅ нет (OSV/GHSA/MAL-) | ✅ | публичный репозиторий, нотализация sum.golang.org |
| `github.com/charmbracelet/bubbletea` | `v1.3.10` | indirect | ✅ нет | ✅ нет (OSV/GHSA/MAL-) | ✅ | популярнейший Go-TUI фреймворк |
| `github.com/charmbracelet/colorprofile` | `v0.2.3-0.20250311203215-f60798e515dc` | indirect | ✅ нет | ✅ нет (OSV/GHSA/MAL-) | ✅ | публичный репозиторий, нотализация sum.golang.org |
| `github.com/charmbracelet/lipgloss` | `v1.1.0` | indirect | ✅ нет | ✅ нет (OSV/GHSA/MAL-) | ✅ | та же org (TUI-стилизация) |
| `github.com/charmbracelet/x/ansi` | `v0.10.1` | indirect | ✅ нет | ✅ нет (OSV/GHSA/MAL-) | ✅ | публичный репозиторий, нотализация sum.golang.org |
| `github.com/charmbracelet/x/cellbuf` | `v0.0.13-0.20250311204145-2c3ea96c31dd` | indirect | ✅ нет | ✅ нет (OSV/GHSA/MAL-) | ✅ | публичный репозиторий, нотализация sum.golang.org |
| `github.com/charmbracelet/x/term` | `v0.2.1` | indirect | ✅ нет | ✅ нет (OSV/GHSA/MAL-) | ✅ | публичный репозиторий, нотализация sum.golang.org |
| `github.com/dustin/go-humanize` | `v1.0.1` | indirect | ✅ нет | ✅ нет (OSV/GHSA/MAL-) | ✅ | публичный репозиторий, нотализация sum.golang.org |
| `github.com/google/uuid` | `v1.6.0` | indirect | ✅ нет | ✅ нет (OSV/GHSA/MAL-) | ✅ | Google-maintained |
| `github.com/lucasb-eyer/go-colorful` | `v1.2.0` | indirect | ✅ нет | ✅ нет (OSV/GHSA/MAL-) | ✅ | публичный репозиторий, нотализация sum.golang.org |
| `github.com/mattn/go-isatty` | `v0.0.20` | indirect | ✅ нет | ✅ нет (OSV/GHSA/MAL-) | ✅ | публичный репозиторий, нотализация sum.golang.org |
| `github.com/mattn/go-runewidth` | `v0.0.16` | indirect | ✅ нет | ✅ нет (OSV/GHSA/MAL-) | ✅ | публичный репозиторий, нотализация sum.golang.org |
| `github.com/muesli/ansi` | `v0.0.0-20230316100256-276c6243b2f6` | indirect | ✅ нет | ✅ нет (OSV/GHSA/MAL-) | ✅ | публичный репозиторий, нотализация sum.golang.org |
| `github.com/muesli/cancelreader` | `v0.2.2` | indirect | ✅ нет | ✅ нет (OSV/GHSA/MAL-) | ✅ | публичный репозиторий, нотализация sum.golang.org |
| `github.com/muesli/termenv` | `v0.16.0` | indirect | ✅ нет | ✅ нет (OSV/GHSA/MAL-) | ✅ | публичный репозиторий, нотализация sum.golang.org |
| `github.com/remyoudompheng/bigfft` | `v0.0.0-20230129092748-24d4a6f8daec` | indirect | ✅ нет | ✅ нет (OSV/GHSA/MAL-) | ✅ | публичный репозиторий, нотализация sum.golang.org |
| `github.com/rivo/uniseg` | `v0.4.7` | indirect | ✅ нет | ✅ нет (OSV/GHSA/MAL-) | ✅ | публичный репозиторий, нотализация sum.golang.org |
| `github.com/xo/terminfo` | `v0.0.0-20220910002029-abceb7e1c41e` | indirect | ✅ нет | ✅ нет (OSV/GHSA/MAL-) | ✅ | публичный репозиторий, нотализация sum.golang.org |
| `golang.org/x/sys` | `v0.47.0` | indirect | ✅ нет | ✅ нет (OSV/GHSA/MAL-) | ✅ | официальный golang.org/x |
| `gopkg.in/yaml.v3` | `v3.0.1` | indirect | ✅ нет | ✅ нет (OSV/GHSA/MAL-) | ✅ | де-факто стандарт YAML для Go |
| `modernc.org/libc` | `v1.73.4` | indirect | ✅ нет | ✅ нет (OSV/GHSA/MAL-) | ✅ | публичный репозиторий, нотализация sum.golang.org |
| `modernc.org/mathutil` | `v1.7.1` | indirect | ✅ нет | ✅ нет (OSV/GHSA/MAL-) | ✅ | публичный репозиторий, нотализация sum.golang.org |
| `modernc.org/memory` | `v1.11.0` | indirect | ✅ нет | ✅ нет (OSV/GHSA/MAL-) | ✅ | публичный репозиторий, нотализация sum.golang.org |
| `modernc.org/sqlite` | `v1.53.0` | indirect | ✅ нет | ✅ нет (OSV/GHSA/MAL-) | ✅ | известный pure-Go порт SQLite |

### Graph-only модули (вне бинарников, трекаются отдельно)

| Модуль | Версия | Advisory | Статус |
|---|---|---|---|
| `github.com/yuin/goldmark` | v1.4.13 | GO-2026-5320 (XSS) | недостижим из наших бинарников (`go list -deps`: 0 вхождений); тянется только тестами modernc.org/libc через x/tools |
| `golang.org/x/tools` | v0.49.0 | — | там же; не входит в артефакты |

Условие эскалации: любой из них появляется в `go list -deps` — deps-audit падает.

