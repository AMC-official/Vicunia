# Changelog

All notable changes to Ollama-TUI are in this file.
The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and the versions follow [Semantic Versioning](https://semver.org/).

## [Unreleased]

## [2.1.0] - 2026-12-24

### Fixed

- FreeBSD: RAM use no longer counts the UFS buffer cache or the reclaimable part of the ZFS ARC.
- Long list entries are cut with "…" instead of wrapping and hiding the picked row.
- The picked list row no longer shifts one column.
- The chat area now fills the window and follows the real height of the status area.
- Chat shortcut columns line up under the mode tag.
- The find bar and the rename field fit on their line.
- Settings fields share one column.
- Attachment sizes and the context meter count characters, not bytes.
- Find marks ignore case in every alphabet.
- Header icons no longer use variation selectors.
- On-screen text uses the name Vicunia.
- Man page lists the llamacpp backend.

## [2.0.0] - 2026-12-17

Changes since v1.8.0. A patch release: it adds tools and fixes the quit
question and the file-change flow. It does not repeat the features of
v1.8.0 (one-shot mode, chat trash, chat search, `:compact`, cost guard).

### Added

**API and release (2.0.0)**

- API version reporting: `GET /api/version` returns `{"name":"ollama-tui","version":"2.0.0","api_version":1}`; `version` is also in `/status`; every API response carries `X-Ollama-TUI-Version`.
- CI: `go vet ./...`, `go test ./... -race`, a `gofmt` check, a tag/version/changelog check before release, and release notes taken from the matching CHANGELOG section.
- `ollama-tui --version` prints `ollama-tui 2.0.0`; the version shows in the TUI shortcuts help.

**Tools (read-only)**

- New `get_file_metadata`: size in bytes, change date and creation date
  of one file (Windows reports the creation date; other systems say it
  is not reported).
- New `grep_search`: one exact text across the text files of a folder
  and its subfolders. At most 20 matches, as `file:line: text`.
- New `browse_dirs`: the folders inside a folder, one or two levels
  deep, so the model can walk the tree before it writes.
- **Strict JSON schemas.** Every tool parameter now has an explicit
  type, a description with an example, and an explicit `required`
  list. While tools are on, the app adds a short numbered rule list
  to the system prompt, after your own system prompt.

**File changes (experimental)**

- New `append_file`: adds text to the end of a file that exists and
  keeps the old text. A new file is refused; `write_file` makes one.
- New `trash_file`: moves a file to `.trash/` in the start folder with
  a timestamp in the new name. Nothing is deleted.
- **Staging list instead of one yes/no question.** An answer that asks
  for a change stops at a list, one file per line (`[WRITE]`, `[EDIT]`,
  `[APPEND]`, `[MKDIR]`, `[TRASH]`). `Enter` or `Space` marks a file,
  `s` marks all, `d` shows that file's change, `a` or `y` accepts all,
  `c` accepts only the marked files, `r` / `n` / `Esc` refuses all.
  In the change view, `Enter` or `Esc` goes back to the list.
- A file that cannot work (path outside the folder, hidden name,
  missing text, `make_dir` over a file) is marked `!` in the list.
  A second change to the same path replaces the first one.

**Talking with a model**

- **Find shows the word.** With `/` in the chat, every match is marked
  in yellow. The matches in the message the count points at are
  yellow on black. Pressing `n` or `p` (or Up/Down while typing)
  moves the strong mark with the count.
- **Type while the reply comes in.** The input box takes keys during
  generation, so the next question is ready before the answer ends.
  `Enter` then says the text is kept; press it again after the reply
  to send it. `Ctrl+F` and `Ctrl+L` still wait, because they open
  another screen.

### Changed

- No breaking changes: all new API fields, routes, flags and CI steps are additive. Existing routes and response fields stay the same.
- **Ctrl+C always asks first**, on every screen, now in a plain
  bordered box: `y` stops the server and quits, `n` leaves it running
  and quits, `c` or `Esc` cancels. With no server of this run the
  question is "Quit Ollama-TUI?" and `n`, `c` or `Esc` keeps the app
  open. The error screen asks the same question on `Esc` or `Enter`.
- The `n` answer is back on the no-server question, with its own
  meaning: "no, keep working" (before, `n` quit like `y`).
- The quit box fits a narrow window (40 columns × 12 lines tested),
  one answer per row, with short labels.

### Fixed

- **Ctrl+C no longer quits without a question** when this run started
  no server. Before, it stopped the app at once.
- `grep_search` counts the files that hold the text, not every file
  read, and stops at 20 matches in total.
- `edit_file` on a missing file says "use write_file to make it first"
  and checks the size before it reads anything.
- `append_file` keeps a leading newline in its text and accepts a
  number as text.
- `browse_dirs` cuts a long folder list with one clear note.
- Tool-call arguments that arrive as a number or a boolean no longer
  fail for the write tools.

## [1.8.0] - 2026-12-12

A quality-of-life release: one-shot mode, undo for deletes, chat
names and search, `:compact`, a cost guard, and the first
(experimental) file-changing tools.

### Added

- **One-shot mode.** `ollama-tui --once "question"`, or pipe text in
  with `--once`. The answer goes to stdout. It needs no terminal and
  changes no files.
- **Undo for deletes.** A deleted chat goes to a trash folder.
  `:trash` lists it, `:trash restore` puts the newest back,
  `:trash empty` removes it for good.
- **Automatic chat names.** A saved chat is named after its first
  question. Rename it with `r` in the history browser.
- **Search inside saved chats.** In the history browser, `s` searches
  the text of every chat. Each hit shows the number of matches and a
  short part of the text around them.
- **`:compact`.** Replace the old part of a long chat with a short
  summary. `:compact 10` keeps the last 10 messages. Saved chats are
  not changed.
- **Cost guard.** `:price in out` sets your prices, `:budget 0.50`
  warns once when the estimate passes the limit, `:cost` shows the
  estimate so far.
- Chat find (`/` in List Mode, `n`/`p` to jump), saved snippets
  (`Ctrl+U`), regenerate (`R`) and edit-last (`E`), scroll back with
  `PgUp`/`PgDn`, select-part-of-a-message (`Shift+T`), copy the
  newest answer (`Alt+C`), and tokens under each reply.

**File changes (experimental)**

- Off by default; turn them on with `:writes on`. Tools:
  `write_file`, `edit_file`, `make_dir`.
- Each answer that asks for a change stops at a yes/no question
  before anything is written. The change is drawn as a diff and
  scrolls on a small window.
- The tools stay in the start folder and refuse hidden files,
  symlinks that lead out, and writes over 1 MB per call.

### Fixed

- `--once` with no prompt no longer waits for the keyboard.
- The prompt and model are checked before the app starts Ollama.
- Ctrl+C on the change question goes to the exit question.
- `write_file` refuses a call with no `content` field.
- `edit_file` keeps the file's own permissions.

## [1.7.2] - 2026-12-11

Earlier release. See the GitHub release notes for its list.
