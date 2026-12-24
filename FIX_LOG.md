# Vicunia (ollama-tui) 2.1.0: full review log

Paste this as a prompt if you want another assistant or future you to continue:
"Here is the review log of my Go/Bubble Tea app. Fixed items are done, do not
redo them. Work on the Open items, one at a time, with a test for each."

## How it was checked
- Original code: gofmt clean, go vet clean, tests passed. The bugs were gaps in coverage.
- Method: reading the UI code, plus temporary tests that draw screens at 40 to 120 columns.
- After the fixes: gofmt, go vet (Linux, Windows, macOS, FreeBSD), tests, race tests all pass.
- Not checked: how it looks in a real terminal. Not every line of the 32k was reviewed
  (tools, file writing, API server and cloud code got little or no reading).

## Fixed
| # | Kind | Problem | Cause | Fix | File |
|---|------|---------|-------|-----|------|
| 1 | Bug | Picked row in history could vanish with long names | rows wrapped, then the clamp cut them | one row per item, cut with "…" | view.go |
| 2 | Looks | Picked row sat one column right of the others | "> " against " " | two spaces | view.go |
| 3 | Bug | Long status errors pushed the chat past the window | height assumed 1 line | height measured from the drawn text | view.go, update.go |
| 4 | Looks | Empty rows left under the chat | fixed "+6" allowance | message area fills what is left | view.go, update.go |
| 5 | Looks | [CHAT]/[LIST] help broke mid-item, columns uneven | tag width not counted | width and indent use the tag width | view.go |
| 6 | Looks | Find bar always wrapped "clear" to a new line | input too wide | input sized to the room left | view.go |
| 7 | Looks | Rename field and its help wrapped | same | sized field, help on own row | view.go |
| 8 | Looks | Settings fields started at different columns | label pads of 24, 28 and none | one 31-column label width | view.go, update.go |
| 9 | Looks | HF token field width ignored its label | generic width | sized from the label column | view.go |
| 10 | Bug | Attachment "chars" counted bytes; images said 0 chars | len() | rune count; "(image)" | view.go |
| 11 | Bug | Context meter overcounted non-Latin text | len() | rune count | header.go |
| 12 | Bug | Find mark missed other-case Greek, Cyrillic etc. | Latin-only folding | unicode.ToLower | screen.go |
| 13 | Looks | Emoji with variation selectors can misalign borders | terminals disagree on width | 👀 🔧 📷 | header.go, view.go |
| 14 | Mismatch | UI said Ollama-TUI, project is Vicunia | rename unfinished | on-screen names use appName | view.go, console.go, console_commands.go |
| 15 | Docs | Man page synopsis lacked llamacpp | outdated | added | ollama-tui.1 |

## Tests I changed (check these)
- layout_test.go: the old test required the empty rows of #4. It now requires the chat
  to be exactly the window height.
- flow_test.go, console_output_test.go: expect the name Vicunia.

## Open (not changed)
1. RELEASE BLOCKER: version.go says 2.1.0 but CHANGELOG.md has no 2.1.0 section.
   The release notes come from that section. Add it before tagging. I did not invent one.
2. Optimization: Settings reads the HF token file from disk on every redraw. Cache it.
3. Optimization: find lowercases every message on each redraw check. Cache per message.
4. Optimization: the context meter walks the whole chat on each redraw. Cache the total.
5. Cleanup: delete .goreleaser.yml.orig, .goreleaser.yml.rej (its change is already in)
   and main.go.orig.
6. Git: the working tree has many uncommitted changes, including a deleted "Ollama-tui"
   file. Check `git status` and commit before copying these files over.
7. Commands, paths and API names still say ollama-tui. That is on purpose (vicunia.go).
