# Changelog

## [Unreleased]

### Fixed
- `tickllme --version`, and the version the MCP server reports, show the release version, not `dev`, when installed with `go install …@latest`.

## [0.4.0] - 2026-12-18

### Added
- Goal's next period can start when the goal is met, instead of fixed schedule, for "At least" and "Exactly" comparisons (requires a Tickbuddy with `goalsUntilMet`).
- `set_goal` takes `aggregate` `sum` on a 1-day period.

### Changed
- "Which goals still need something today?" also lists overdue goals with the new period start rule.

## [0.3.1] - 2026-12-15

### Changed
- Goal texts follow Tickbuddy 3.3.1, the instructions and the skill explain the updated logic.

## [0.3.0] - 2026-12-10

Goals (requires Tickbuddy 3.3.0 or later).

- `list_tracks` gives each track's current `goal`, with its `sentence` as Tickbuddy writes it ("At least 3 times per week").
- `get_stats` gives each track with a goal its `goal`: how it stands in the app's words (`standing`), its `state`, progress, goal streaks (in periods) and periods met; with `track`, also `earlierGoals` with their results.
- Level 3: `set_goal` sets a goal or changes it from today, and `end_goal` ends it; Claude says the goal and waits for a yes first.
- `add_to_counter` and `create_track` are retried safely when an answer is lost, on a Tickbuddy with `idempotencyKey`.
- The instructions and the skill explain goals: report `sentence` and `standing`, a goal streak counts periods, and "which goals still need something today?" is one `get_stats` call.


## [0.2.0] - 2026-11-22

Number and choice tracks (requires Tickbuddy 3.2.0 or later).

- `list_tracks` gives a number track's unit, decimal places and whether it allows negative values, and a choice track's options and whether they are an ordered scale.
- `get_day`, `get_ticks` and `set_tick` give a number's stored value exactly, with its `unit`, and a choice's place with its `label`; `null` is a day without a value.
- `set_tick` sets a number (`10.4` or `"10.4"`) or a choice (an option's label, `"#2"`, or the place as a number), and clears either with `null`.
- `get_stats` includes number and choice tracks, counting days with an entry; `maxValue` and `minValue` are a number's values, an ordered choice's places, or `null`.
- Level 3: `create_track` takes the new types with their settings, and `rename_option` renames a choice track's option.
- The instructions, the skill and `log_day` cover the new types: a number's 0 is a reading, a point is the decimal separator, adding to a number is reading the day and setting the total, and a choice track's options are shown for a yes before it is created.

## [0.1.0] - 2026-10-22

First release.

- Claude Code plugin (martinhammer/tickllme is its marketplace) and Claude Desktop extension for macOS, Windows and Linux.
- First version: the MCP server over stdio, with read tools at level 1 (`list_tracks`, `get_day`, `get_ticks`, `get_notes`, `get_stats`), writes at level 2 (`set_tick`, `add_to_counter`, `set_note` and the `log_day` prompt) and track tools at level 3 (`create_track`, `rename_track`).
- Sign-in from the settings, or from a Tickcli login. `tickllme login`, `logout` and `status`, sharing Tickcli's store.
