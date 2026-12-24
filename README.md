# Vicunia 🦙💻

> **Official name:** Vicunia. The project was formerly called Ollama-TUI. The
> command, config folder, data folder and module path keep the old
> `ollama-tui` name so existing installs keep working. Ollama is still a
> supported backend; the rename only changes the client name.

<p align="center">
  <img src="https://github.com/AMC-official/Vicunia/raw/main/assets/ollama-tui-logo.svg" alt="Vicunia ASCII Icon" width="180" />
</p>

<p align="center">
<i>The official logo of Vicunia.</i>
</p>

<p align="center">
<a href="https://github.com/AMC-official/Vicunia/releases/latest">
  <img src="https://img.shields.io/github/v/release/AMC-official/Vicunia?sort=semver&cacheSeconds=300" alt="Latest release">
</a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-GPLv3-blue.svg" alt="License: GPL v3"></a>
</p>

Vicunia is a fast, keyboard-first terminal client for local and hosted language models, built entirely in Go. It talks to **[Ollama](https://ollama.com/)**, **llama.cpp** (through its local `llama-server`), **OpenRouter** and **OpenAI**, so one lightweight app covers local and cloud models. It focuses on responsiveness, native terminal rendering, and a workflow that feels at home in a shell rather than a browser.

## Backends and model sources

Switch backends with `Ctrl+B` on the model screen. The order is Ollama ->
llama.cpp -> OpenRouter -> OpenAI -> Ollama. Each backend has its own model
list; models never move between backends by themselves.

- **Ollama** keeps using its own model store. `Ctrl+P` pulls from the Ollama
  library. `Ctrl+E` now opens a small chooser: **Ollama Library** or
  **Hugging Face**.
- **llama.cpp** lists the `.gguf` files in its own folder
  (`:cpp-dir`, default `~/.local/share/ollama-tui/models/llamacpp`).
  `Ctrl+E` offers **Hugging Face** only. A downloaded file becomes a llama.cpp
  model; it does **not** become an Ollama model or enter Ollama's model store.
- **OpenRouter / OpenAI** keep their cloud model lists and API keys.

### Hugging Face downloads

In Model Explorer press `Ctrl+E`, choose **Hugging Face**, then:

1. type a repository (`owner/name`);
2. pick one GGUF file (a repository with several never picks one for you);
3. choose a destination folder (suggested, but editable);
4. watch the streamed progress; `Esc` cancels and keeps a partial file.

Downloads are streamed to disk (never held in RAM), resume from a `.part`
file, check free disk space first, and verify the size and SHA-256 from the
repository's LFS metadata when available. Set `HF_TOKEN` (or
`HUGGING_FACE_HUB_TOKEN`) for gated repositories.

### Ollama GGUF import

On the Ollama backend the downloaded GGUF is imported with a Modelfile
(`FROM ./file.gguf`) through `ollama create`. The model name is derived from
the filename and keeps the `.gguf` extension where Ollama permits it (for
example `Meta-Llama-3-8B.Q4_K_M.gguf` -> `meta-llama-3-8b.q4_k_m.gguf`).

If the derived name already exists, Vicunia adds a number before the
extension (`model-2.gguf`) instead of overwriting the existing model. If
Ollama cannot be reached, the import stops and the GGUF is kept.

After the import, Vicunia checks `/api/tags` for the new model. The source
GGUF is removed **only** after that check passes and only when
`:keep-gguf off` (the default). Any failure keeps the file and reports why.
Vicunia never touches Ollama's internal blobs and never deletes unrelated
files.

### llama.cpp setup

Install `llama-server` (from llama.cpp) and either put it in `PATH` or set
`:cpp-server /path/to/llama-server`. Useful commands:

- `:cpp-dir /path/to/ggufs` - model folder (`:llamacpp-dir` also works)
- `:cpp-port 8080` - local server port
- `:cpp-gpu 0` - GPU layers (0 = CPU only)
- `:status` - shows the llama.cpp folder, server and port

llama.cpp runs as a local `llama-server` process with one model at a time.
Switching model or quitting stops the server Vicunia started. The model list
is read from the folder only; Vicunia never scans other folders or Ollama's
store.

The same options are on the **Settings** screen (`Ctrl+O` from the chat): model
folder (`Ctrl+D` restores the default), llama-server path, port, context size
and GPU layers. Bad values keep the screen open and say why. These fields are
separate from Ollama settings; the Ollama context size is not changed.

### Deleting llama.cpp models

On the model screen, `Del` (asks first) or `Shift+Del` deletes a llama.cpp
model. The path must resolve inside the configured llama.cpp folder; names
with a path separator are refused. A loaded model is stopped first. If it
cannot be stopped, the file is not deleted. Ollama storage is never touched.

### Hugging Face token

Gated repositories need a token. Settings has a masked **HF token** field:
enter a new token to save or replace it, or press `Ctrl+X` to clear it on
save. The order is: saved token, `HF_TOKEN`, `HUGGING_FACE_HUB_TOKEN`.

The token is kept in its own file next to the config (`hf_token`, mode 0600).
It is not in `config.json` and not in the OS keyring (no extra dependency).
It is never logged or returned by the API.

Born out of a desire to ditch heavy Electron apps and web browsers, **Vicunia** provides a sleek, Vim-friendly, fully native chat experience right inside your terminal. Built and tested primarily on Linux and FreeBSD for maximum speed and reliability.

> Note: AI assistants (DeepSeek and Claude) were used in the process of making this project to assist with development and iteration.

## 📸 Screenshots

### Startup

<p align="center">
  <img src="assets/ollama-tui-startup.png" alt="Startup Screen" width="900">
</p>

<p align="center">
<i>Startup screen with model selection and automatic server management.</i>
</p>

---

### Chat Mode & List Mode

<table>
  <tr>
    <td align="center" width="50%">
      <img src="assets/ollama-tui-usage-chat-mode.png" alt="Chat Mode" width="100%">
      <br>
      <i>Chat Mode: native markdown rendering, streaming responses, context meter, and attachments.</i>
    </td>
    <td align="center" width="50%">
      <img src="assets/ollama-list-mode.png" alt="List Mode" width="100%">
      <br>
      <i>List Mode: browse conversations, copy responses, branch chats, and navigate with Vim-style controls.</i>
    </td>
  </tr>
</table>

---

### Settings

<p align="center">
  <img src="assets/ollama-inter-settings.png" alt="Settings Screen" width="900">
</p>

<p align="center">
<i>Configure the system prompt, temperature, top-P, top-K, and context token limit from one place.</i>
</p>

--------------------------------------------

## ✨ Features

### 🧠 Backends & models

* **Ollama, llama.cpp, OpenRouter and OpenAI:** Cycle between them with `Ctrl+B` on the model screen. Your chat history carries over when you switch.
* **llama.cpp:** Put GGUF files in the configured model folder, install `llama-server`, and load one model at a time. Vicunia starts and stops the server it manages.
* **Hugging Face GGUF downloads:** Press `Ctrl+E` on the model screen and choose Hugging Face. Pick a repository and GGUF file, choose a destination, and download with resume and streamed progress. Gated repositories need `HF_TOKEN` or `HUGGING_FACE_HUB_TOKEN`.
* **Ollama GGUF import:** A Hugging Face GGUF downloaded through the Ollama backend is imported through `ollama create`; the source file is removed only after the import is verified and `:keep-gguf off`.
* **Cloud models:** Hundreds of models through OpenRouter (including free `:free` ones) and OpenAI's chat models, with live streaming, vision, tools and reasoning text.
* **API key screen:** Press `Ctrl+K` to add your keys (masked while you type). The `OPENROUTER_API_KEY` and `OPENAI_API_KEY` environment variables work too.
* **Any OpenAI-compatible server:** The same screen has an **OpenAI base URL** field. Point it at LM Studio, `llama-server`, vLLM or another server that speaks the OpenAI API (for example `http://localhost:1234/v1`) and its models appear in the OpenAI list. A key is only sent when you set one. Leave the field empty to use `api.openai.com`.
* **Last model:** the model screen marks the model you picked last, for each backend, so `Enter` starts it again without scrolling.
* **Model filter:** Press `/` on the model screen to filter long lists (try `:free` on OpenRouter).
* **Built-in Model Manager (local):** Pull new models from the Ollama library (`Ctrl+P`) with a size check, a free-space check, confirmation and a live progress bar showing speed and ETA. The free space must cover the model plus a 10% buffer, otherwise the download is blocked until space is freed (`r` re-checks). Delete models with confirmation (`Del`) or instantly (`Shift+D`).
* **Ollama Library Explorer (local, `Ctrl+E` at model selection):** Browse the remote library, search by name (`/`), open a model and pick a tag. Each tag shows its name, parameters, quantization and size on separate lines; a value starting with `/` was read from the tag name (it may be wrong, or the name may have no such part). The marked model's whole description shows under the list (`d` opens it as a scrollable full screen). Before downloading it checks the exact size in the registry and the free disk space where Ollama stores models (`$OLLAMA_MODELS`, else `~/.ollama/models`); the free space must cover the model plus a 10% buffer, otherwise the download is blocked with "Not enough disk space. Required: …, Available: … Please free up space." until space is freed (`r` re-checks). The same check also reads the free RAM and GPU memory: if the model looks bigger than both, the confirmation says so, but you can still download (it may load with a small context). With enough space it asks for confirmation, then downloads through the normal pull screen.
* **Capability Detection:** Automatically detects if your model supports Vision, Thinking, or Tools, and shows it in the header. Thinking and tools are **off at the start**, also for a model that supports them. Press `Ctrl+T` to let the model think and `Ctrl+Y` to let it call tools. Tools are experimental and some models answer badly with them on, so they stay off until you ask for them. Your choice is saved for that model only, so it comes back the next time you pick the same model.
* **Remote Ollama Support:** Connect to remote servers from the command line with the `--host` argument or from the model screen with `Ctrl+H`.
* **Auto-Server Management:** Automatically starts `ollama serve` in the background when needed, and offers to stop it when you exit (only if Vicunia started it).

### 💬 Chatting

* **Native & Fast:** Built with [Bubble Tea](https://github.com/charmbracelet/bubbletea) and [Lipgloss](https://github.com/charmbracelet/lipgloss). No web wrappers, no Electron, just pure terminal speed.
* **Persistent Conversation Context:** The model remembers the whole conversation.
* **Markdown Rendering:** Replies, and your own messages, are rendered natively in the terminal (`**bold**`, `` `code` ``, lists, code blocks...).
* **Multi-line messages:** `Alt+Enter` or `Ctrl+J` adds a new line, `Enter` sends.
* **Cancelable Streams:** Stop the AI mid-generation with `Alt+S` if it starts yapping too much.
* **Type while the reply comes in:** the input box takes keys during generation, so the next message is ready before the reply ends. `Enter` then says the text is kept; press it again when the reply ends to send it. `Ctrl+F` and `Ctrl+L` wait, because they open another screen.
* **Generation Timer:** A live "waiting for the model" counter while a model loads, and the total time shown under every reply.
* **Thinking Viewer:** Press `Alt+T` to see the model's chain-of-thought (gray italic text) before the final response.
* **Branching:** Go back in time, pick a past message, and branch the conversation like ChatGPT.
* **Chat History:** Save your chats to `.json` files and load them back up anytime. `Shift+J` names the file after your first question, so you can tell the chats apart. In the history browser (`Ctrl+O`), `/` filters by name, `s` searches inside the chats and opens a chat at the matching message, `r` renames the marked chat, and `Del` deletes it after a question. A deleted chat goes to a trash folder, so `u` brings it back.
* **Auto-save and resume:** The app keeps the open chat in a file after every reply (and when you stop one). The next time you pick the same model it asks "Continue the last chat?": `y` loads it, `n` starts fresh. A crash or a closed terminal no longer loses the talk.
* **Vim-Style Navigation:** Use `Tab` to toggle between typing and "List Mode" to scroll and select messages.
* **Clipboard Integration:** Copy selected AI responses directly to your system clipboard, or press `Alt+C` in chat to copy the newest answer at once.
* **Scroll the chat:** `PgUp` and `PgDn` page through older messages. While you read, new text does not pull the view down, and a `↓ New messages` line shows that it arrived. At the bottom the view follows the reply again.
* **Find in the chat:** in List Mode, press `/`, type a word and press `Enter`. Every match is marked in yellow; the matches in the message the count points at are yellow on black. `n` and `p` jump to the next and previous message and move the strong mark with them, and `Esc` clears the find.
* **Select part of a message:** `Shift+T` in List Mode shows the marked message alone in plain text, with no markdown and no frame, so your terminal's own mouse selection copies just the text, without border characters or trailing blanks. Arrows, `PgUp`/`PgDn` and `Home`/`End` move through it; `Esc` or `Enter` goes back.
* **Regenerate and edit:** in List Mode, `R` asks your last question again (the old answer is dropped), and `E` puts your last question back in the input box so you can change it and send it again.
* **Tokens under each reply:** every answer shows how long it took and, when the server reports them, how many tokens went in and out and the speed in tokens per second.
* **Saved snippets:** `Ctrl+U` opens your saved prompts. `Enter` puts the marked one in the input box (it is not sent for you), `n` saves a new one, `Del` deletes one after a question, and `u` brings back the one you deleted last. Snippets live in your config file.

### 🛠️ Tools

When the model supports tool calling, the AI can use these tools. They are **off by default**: press `Ctrl+Y` to turn them on for the chat, and `Ctrl+Y` again to turn them off. They all run locally on your machine and are read-only:

Every tool has a strict JSON schema: each parameter has an explicit type, a description with an example, and the `required` list names the fields the model must send. Optional fields say what happens when they are left out. Small models follow these schemas much better than loose ones. While tooling is on, the app also adds a short numbered rule list to the system prompt, after your own system prompt.

| Tool | What it does |
| --- | --- |
| `calculate` | Exact math (`+ - * / % ^`, parentheses, `pi`, `e`, `sqrt`, `abs`, `round`, `floor`, `ceil`), so small models stop guessing at arithmetic |
| `get_current_time` | Current date and time on your computer, optionally in another time zone |
| `list_files` | Lists files and folders, limited to the folder you started Vicunia in |
| `read_file` | Reads a text file (first 20,000 characters), limited to the same folder |
| `get_file_metadata` | Shows the size in bytes, the modification date and the creation date of one file (Windows reports the creation date; other systems say it is not reported). Use it to check whether a file is too large to read |
| `grep_search` | Finds one exact text in the text files of a folder and its subfolders. Returns `file:line: text`, at most 20 matches, so a big project cannot fill the context |
| `browse_dirs` | Lists only the folders inside a folder, one or two levels deep, so the AI can walk the tree before it writes. The start folder is the root: no path goes above it and symlinks are never followed |

File tools never show hidden files or folders (like `.env` or `.ssh`), refuse paths outside the start folder (also through symlinks), and reject binary files. Each answer may use up to 5 rounds of tool calls.

#### ✍️ File changes (experimental)

These tools change files, so they are **off by default**. Turn them on in the console with `:writes on`.

| Tool | What it does |
| --- | --- |
| `write_file` | Creates a text file, or replaces the whole text of one. Missing folders on the way are made |
| `edit_file` | Replaces one exact piece of text in a file with another |
| `append_file` | Adds text to the end of an existing file and keeps the old text. A new file is refused: `write_file` makes one |
| `make_dir` | Creates a folder, with any missing parent folders |
| `trash_file` | Moves a file to the `.trash/` folder in the start folder. It is never deleted: the new name has a timestamp (`main.go.20261213_1330.bak`) and the file can be put back by hand |

They stay in the folder you started Vicunia in, refuse hidden files and folders and symlinks, and never write more than 1 MB at a time. `trash_file` also refuses folders, the `.trash/` folder itself, a `.trash/` that is not a plain folder, and files larger than 1 MB. Every answer that asks for a change **stops first** at a staging list: one file on each line, marked `[WRITE]`, `[EDIT]`, `[APPEND]`, `[MKDIR]` or `[TRASH]`. Nothing is written until you answer.

| Key | What it does |
|---|---|
| `↑/↓` (or `j/k`) | Move the mark in the list |
| `Enter` / `Space` | Mark the file with `[x]`, or unmark it |
| `s` | Mark every file at once, or clear every mark when all are marked. Long lists need no manual marking |
| `d` | Show that file's change: lines marked `-` in red and `+` in green |
| `a` / `y` | Accept every file in the list |
| `c` | Accept only the files marked `[x]` |
| `r` / `n` / `Esc` | Refuse the whole list |

In the change view, `↑/↓`, `PgUp/PgDn`, `Home/End` and `g/G` scroll, and `Enter` or `Esc` goes back to the list. A `trash_file` call shows a warning instead of a diff: `Warning: This file will be moved to .trash/. It can be restored manually.` A long list or a long change scrolls, so nothing is cut off on a small window. A file that cannot work (a path outside the folder, a hidden name, missing text) is marked with `!`. A second change to the same path replaces the first, so the last request is the one you see and write. The model is told which files were refused.

### 📎 Attachments

* **Text Attachment Support:** Attach files by entering their path, including text-based PDFs (not scanned images), `.txt`, `.docx`, `.odt`, and `.abw` documents and script files such as `.py` or `.sh`.
* **Vision Support:** Attach images (`.png`, `.jpg`, `.jpeg`, `.webp`) alongside text files.
* **Attachment Manager:** List, replace, delete, or edit attachments (`Ctrl+L`).
* **New file from nothing:** on the attach screen (`Ctrl+F`) or in the attachment list (`Ctrl+L`), `Ctrl+N` opens an empty text in Alpaca. Write it, press `Ctrl+S` and give it a name; the new file is made and attached at once, and the Attachment Manager opens on it. Saving never overwrites a file that is already there, so a mistyped name is refused and you can pick another one.
* **Built-in editor (Alpaca):** `Shift+N` opens a text attachment in Alpaca, a small editor that is part of the app, so no other editor program is needed. `Ctrl+S` saves, `Ctrl+Q` or `Esc` quits and asks before it drops unsaved changes, `Ctrl+G` shows the keys, `Ctrl+W` turns word wrap on or off, and `Ctrl+B` hides or shows the frame and the line numbers, so a block of text is easy to copy without them. `Ctrl+Z` takes the last change back and `Ctrl+Y` puts it back; a whole paste or a joined line is one step, so an accident is one key away from gone. An empty line shows a grey `~`; the mark goes away when you write on that line and comes back when the line is empty again, so blank lines are easy to see. `Ctrl+F` finds text: type it and press `Enter` to jump to the next match; every match is marked, and `Esc` closes the line. `Ctrl+L` opens a list of languages: the colours change at once, and a text that is not saved yet also takes the extension of the language you pick, so `Ctrl+S` writes `notes.go` and not `notes.txt`. A file that is already open keeps its name, because the app keeps that file and takes only the text back. Code files get syntax colours from their extension, and the status bar names the language. Files with no known language stay plain, and so do very large files (over 8,000 lines or 256 KB), so typing stays quick. The edited copy is attached when you save; the original file stays as it is.
* **Image viewer:** Press `Shift+V` in the Attachment Manager or in List Mode (or use `:view` in the console) to look at a picture. Terminals that can draw images (**kitty, Ghostty, WezTerm, iTerm2**) show it right in the terminal until you press Enter. Everywhere else it opens in your system's default image viewer (`xdg-open`, `open`, `termux-open`, ...). See [Image viewer](#️-image-viewer).
* **Size limits:** Attached text is capped at 20,000 characters, images at 10 MB, and calculator expressions at 500 characters / 64 nesting levels, so a large file cannot fill up memory. These limits are on by default. Use `:limits off` in the console to turn them off for this run, and `:limits on` to turn them back on.

### 🎛️ Customization

* **Settings Screen:** Configure the system prompt, temperature, top P, top K and context tokens in one place (`Shift+P` in List Mode). Blank fields use the model's own defaults.
* **Compacting a long chat:** when the context window gets full (85%), a note says so once. `:compact` then asks the model to sum up the older part of the talk, keeps the last messages and puts the summary in their place, so the talk goes on without the window filling up. Nothing is compacted without your word.
* **Header with context bar:** Shows the model, the server, capability badges and how full the context window is (green, then yellow, then red). It shrinks to one line on small screens like phones.
* **Coloured messages:** `You` and `AI` labels in their own colours, with spacing between messages.

## 📦 Prerequisites

Before you build or run this, ensure you have:
1. **Go** (1.26+ is recommended) installed.
2. **Ollama** installed and available in your `$PATH` if you want to use the Ollama backend.
3. **llama-server** installed and available in your `$PATH`, or configured with `:cpp-server /path/to/llama-server`, if you want to use the llama.cpp backend.
4. **No model is required beforehand.** If none are installed, Vicunia opens the built-in Model Manager so you can download one.

### 🐧 POSIX (FreeBSD, Linux, macOS) Dependencies

To copy text to the clipboard, the `atotto/clipboard` library requires `xclip`.

* **FreeBSD:** `sudo pkg install xclip`
* **Debian/Ubuntu:** `sudo apt install xclip`
* **RHEL/Fedora:** `sudo dnf install xclip`
* **Arch/Artix:** `sudo pacman -S xclip`
* **macOS:** No extra dependencies needed.

---

## 🚀 Installation

### 1. Clone & Build

```bash
git clone https://github.com/AMC-official/Vicunia.git
cd Vicunia
go mod tidy
```

### 2. Run the Installer

For POSIX (Linux, FreeBSD, macOS):

```bash
chmod +x install.sh
./install.sh
```

For Windows (PowerShell):

```powershell
.\install.ps1
```

### 3. Manual Run (Without Installing)

```bash
go run .
```

### 4. Build it by yourself

```bash
git clone https://github.com/AMC-official/Vicunia.git
cd Vicunia
go mod tidy
go build -o vicunia .
```

### 5. Download a ready-made binary

Prebuilt binaries for Linux, macOS, FreeBSD, OpenBSD, NetBSD and Windows are attached to every [release](https://github.com/AMC-official/Vicunia/releases).

---

## ☁️ Using OpenRouter or OpenAI

1. Create an API key at [openrouter.ai/keys](https://openrouter.ai/keys) or [platform.openai.com/api-keys](https://platform.openai.com/api-keys).
2. Start Vicunia and, on the model screen, press `Ctrl+K`. Paste the key, then press `Ctrl+S`. (Or set `OPENROUTER_API_KEY` / `OPENAI_API_KEY` in your environment instead.)
3. Press `Ctrl+B` to switch to **OpenRouter** or **OpenAI**. The model list loads, and `/` filters it.
4. Pick a model with `Enter` and chat as usual.

> **Privacy:** With a cloud backend, your messages (and attached files and images) are sent to the provider you chose. Saved keys are stored as plain text in your config file (`~/.config/vicunia/config.json` on Linux), which only your user can read. Using the environment variables avoids storing a key at all.
>
> **Cost:** OpenAI and most OpenRouter models are paid. OpenRouter's `:free` models are free but rate limited. Vicunia has no price list, so you give your prices once with `:price <in> <out>` (dollars per million tokens). After that, `:cost` shows what this run cost, and `:budget 2` adds one note when the estimate passes $2. The numbers are estimates from your prices, not a bill.

## 🌐 Connecting to a Remote Ollama Server

You can run Vicunia on one machine (like your phone or a laptop) and connect to an Ollama server running on another machine (like your main PC).

**On the server machine (the one running Ollama):**
You must expose Ollama to your local network. By default, Ollama only listens to `localhost`. Start it with:
```bash
OLLAMA_HOST=0.0.0.0 ollama serve
```
**On the client machine (the one running Vicunia):**
Find the server's **local IP address** (e.g., 192.168.1.50), then run:
```bash
vicunia --host http://192.168.1.50:11434
```

> Alternatively, run `vicunia` and press `Ctrl+H` on the model selection screen to enter the address.
> If no local models are found on first launch, Vicunia automatically opens the Model Manager so you can download one without leaving the application.

---

## 🔌 Scripts and pipes

Vicunia can answer one question and exit, with no full screen. Use it inside a script, a git hook or a Makefile.

```bash
vicunia --once --model qwen3 --prompt "give me three names for a cat"
echo "explain this error: permission denied" | vicunia --once --model llama3.2
cat notes.txt | vicunia --prompt "summarise this in one line" --model gemma3
```

* `--prompt "..."` asks one question. `--once` does the same, and also takes the question from stdin when text is piped in.
* `--model NAME` picks the model. Without it, the app uses the last model you picked for that backend.
* `--backend ollama|llamacpp|openrouter|openai` picks the backend for this run.
* The answer goes to stdout. Thinking text, the token summary and errors go to stderr, so `> file.txt` and `| less` keep only the reply.
* The exit code is 0 for an answer, 1 for a failure, 2 for a bad call.
* A one-shot run sends no tools at all, so it cannot change a file, also when `:writes on` is set for your chats.
* A local Ollama server that this run started is stopped again before the app exits.

## 🧪 Experimental API mode

Vicunia can run headless as a local HTTP server, so an external frontend can keep one session open, stream replies, switch backends, manage llama.cpp models, and cancel generation without starting a new one-shot process for each message. The API listens on `127.0.0.1` only and has no authentication.

```bash
vicunia --api
vicunia --api --api-port 11436 --model qwen3 --backend ollama
```

On start it prints:

```
Vicunia API listening on http://127.0.0.1:11435 (experimental).
```

The server binds to `127.0.0.1` only. Endpoints (JSON):

* `GET /status` - active backend, model, thinking/tools/writes state, context estimate, generating flag, message count, capability flags, API key flags, Ollama server version info when the backend is Ollama (`ollama_version`, `minimum_ollama_version`, `ollama_compatibility`, `ollama_version_error`), and (in `settings`) the saved system prompt and sampling options.
* `POST /chat` with `{"prompt": "..."}` - streams newline-delimited JSON events: `thinking`, `token`, `stats`, `error`, `pending_change`, `done`.
* `POST /cancel` - cancel the active generation.
* `POST /config` with optional `model`, `backend`, `thinking`, `tools`, `writes`, `openrouter_key`, `openai_key`, `openai_base_url`, and settings fields (`system`/`system_prompt`, `temperature`/`temp`, `top_p`, `top_k`/`topk`, `context_tokens`/`context_window_setting`/`num_ctx`/`ctx`). Only present fields are changed; a `null` (or `0` for `top_k`/`context_tokens`) resets that setting to the engine/model default. Range validation: `context_tokens` >= 512 (and <= the model maximum, or 1000000), `temperature` 0-2, `top_p` 0-1, `top_k` >= 1. The response keeps the full `/status` payload and adds `applied`, `ignored`, `rejected`, `results` (per field: `applied` with effective value, `ignored` with reason, or `rejected` with reason) and an optional `note`. `context_tokens` is applied on Ollama (stored as `num_ctx`; Ollama reloads the model on the next request, which is slow once) and ignored on cloud backends; `top_k` is ignored on OpenAI-compatible backends. `GET /status` reports the current effective values, including `context_window`/`context_limit`.
* `POST /new` - cancel any active reply, start a fresh chat in memory and clear `session.json`.
* `GET /session` - current messages (role, content, thinking, tool calls, tool results, usage, elapsed, attached context) and pending file changes.
* `POST /session/load` with `{"messages": [...], "settings": {...}}` - cancel any active reply, replace the live history and settings with a saved chat, save it to `session.json`, and return the new `/status` plus `loaded`, `message_count` and an optional `warning`. It serves both resume and rewind (send a shorter prefix).
* `POST /approve` with `{"accept": true|false, "paths": [...]}` - approve or refuse staged file changes.

The API also exposes backend, llama.cpp and Hugging Face operations:

| Endpoint | Method | What it does |
| --- | --- | --- |
| `/backends` | GET | Active backend, available backends, llama-server state, busy and download state |
| `/backend` | POST | Switch backend (`{"backend":"llamacpp"}`); `cancel:true` stops a running reply first |
| `/llamacpp/models` | GET | List GGUF files and their size/loaded state |
| `/llamacpp/load` | POST | Start `llama-server` for `{"model":"x.gguf"}` |
| `/llamacpp/unload` | POST | Stop the `llama-server` Vicunia started |
| `/llamacpp/model` | DELETE | Delete `?model=x.gguf` with the same safety checks as the TUI |
| `/hf/repo` | POST/GET | Inspect `{"repo":"owner/name"}` and list GGUF files |
| `/hf/download` | POST | Start `{"repo","file","dest","to_ollama","keep_source"}` and return a job ID |
| `/hf/status` | GET | Read one job (`?id=`) or all jobs |
| `/hf/cancel` | POST | Cancel `?id=` |
| `/hf/auth` | GET/POST | Read token state, set `{"token":"..."}`, or clear it with `{"clear":true}` |

`/config` accepts `llamacpp_dir`, `llamacpp_server`, `llamacpp_port`, `llamacpp_ctx` and `llamacpp_gpu_layers`. `/status` also reports backend and llama-server state.
`--api` mode has the same backend and model operations as the TUI. Shutting down the API stops any `llama-server` process Vicunia started.

When a reply asks for file changes, `/chat` emits a `pending_change` event listing the files and pauses until `/approve` is called. `--once`, `--prompt`, `--console` and normal TUI mode are unchanged.

## ⌨️ Keybindings

Vicunia uses a modal interface. You are either in Chat Mode (typing) or List Mode (navigating).

### Chat & List modes

| Key | Mode | Action |
| --- | --- | --- |
| Tab / Esc | Any | Toggle between Chat Mode and List Mode |
| Ctrl + F | Chat | Upload attachments by writing a path or drag-and-dropping files (`Ctrl+N` starts a new file in Alpaca) |
| Ctrl + L | Chat | List attached attachments and edit them |
| Enter | Chat | Send message to AI |
| Alt + Enter / Ctrl + J | Chat | Insert a new line in your message (Shift + Enter too, in terminals that report it) |
| Alt + S | Any | Cancel the AI mid-generation |
| Alt + C | Chat | Copy the newest AI answer to the clipboard |
| Ctrl + U | Chat | Open saved snippets (Enter inserts one, `n` adds one, `Del` deletes one, `u` undoes) |
| PgUp / PgDn | Chat | Scroll through older messages (the view follows new text again at the bottom) |
| Alt + T | Chat | Toggle the display of the model's thinking process |
| Ctrl + T | Any | Toggle Thinking mode (if supported by the model; off by default) |
| Ctrl + Y | Any | Toggle Tooling mode (if supported by the model; off by default) |
| w / z / s | List | Scroll up / down (Supports AZERTY & QWERTY) |
| Up / Down | List | Select a specific message |
| Shift + C | List | Copy the selected message to clipboard |
| Shift + T | List | Show the selected message alone in plain text, to select part of it (arrows, PgUp/PgDn, Home/End; Esc or Enter goes back) |
| / | List | Find text in the chat (Enter keeps it, Esc clears it) |
| n / p | List | Jump to the next / previous message that holds the find text |
| R | List | Ask the last question again (the old answer is dropped) |
| E | List | Put the last question back in the input box to edit it |
| Shift + N | List | Start a completely new chat |
| Shift + S | List | Switch to a different model |
| Shift + P | List | Open the Settings screen (system prompt, temperature, top P, top K, context) |
| Shift + J | List | Save current chat to `.json` (named after the first question, with the date in front; `r` in the history browser renames it) |
| Shift + B | List | Branch the chat from the selected message |
| Ctrl + O | List | Open the Chat History browser |
| Shift + V | List, Attachment Manager | View the selected image (or the newest one of the chat) |
| Ctrl + C | Any | Always ask first, in a plain border, then exit: `y` stops the server and quits, `n` leaves it running and quits, `c` or `Esc` cancels the quit. With no server of this run the question is `Quit Vicunia?`: `y` quits, `n`, `c` or `Esc` keeps the app open |
| Esc / Enter | Error screen | Quit: the app asks first, with the same `y` / `n` / `c` answers |
| Ctrl + G | Any | Open or close the console |
| : | List, Model selection | Open the console |
| Alt + H | Chat | Show or hide CPU / RAM / GPU percentages in the header |

### Chat history browser (`Ctrl+O`)

| Key | Action |
| --- | --- |
| Up / Down (or k / j) | Move through the list |
| / | Filter the list by name (Enter keeps it, Esc clears it) |
| s | Search inside the saved chats: type a word, and the list shows the chats that hold it, with the line. Enter opens the chat at that message (Esc goes back to the full list) |
| r | Rename the marked chat |
| Del (or d) | Delete the marked chat, with confirmation (it goes to the trash) |
| u | Bring back the chat you deleted last |
| Enter | Load the marked chat |
| Esc | Back to the chat (with a filter set: clear it first) |

### Model selection screen

| Key | Action |
| --- | --- |
| Up / Down (or k / j) | Move through the list |
| Enter | Select the model |
| Ctrl + B | Cycle the backend: Ollama, llama.cpp, OpenRouter, OpenAI |
| Ctrl + K | Add or edit your API keys, and the OpenAI-compatible base URL |
| Ctrl + R | Reload the model list (starts local Ollama first if it is not running) |
| / | Filter the list (Enter keeps the filter, Esc clears it) |
| Ctrl + H | Change the Ollama host URL (local Ollama only) |
| Ctrl + P | Pull a model from the Ollama library (local Ollama only; checks size and free disk space first) |
| Ctrl + E | Choose Ollama Library or Hugging Face on Ollama; choose Hugging Face on llama.cpp |
| Del (or d) | Delete the selected model; Ollama asks first or use the Ollama pull flow, llama.cpp asks before deletion |
| Shift + D | Delete the selected Ollama model immediately |
| Shift + Del | Delete the selected llama.cpp model immediately after confirmation |

### Settings, API keys and Pull screens

| Key | Action |
| --- | --- |
| Tab / Shift + Tab | Switch field |
| Enter | Next field (saves on the last one) |
| Ctrl + S | Save (Settings and API keys) |
| Esc | Cancel or go back (during a download it cancels and keeps what was already downloaded) |

## 🧰 Console mode

For details about your models, token usage and your machine's load, open the console. Start it with:

```bash
vicunia --console
```

or press **`:`** on the model screen (or in List Mode) or **`Ctrl+G`** anywhere, including the Settings screen. `Esc` (or `Ctrl+G` again) closes it and takes you back to where you were.

Type a command and press Enter (the leading `:` is optional, `Up`/`Down` recall earlier commands, `PgUp`/`PgDn` scroll):

| Command | What it does |
| --- | --- |
| `:help` | List the commands |
| `:status` | Backend, server, model, abilities, context fill and chat size |
| `:chat <prompt>` | Ask the current model one question (separate from your chat). Shows what was sent, the reply **token by token** (yellow, green, yellow, green...), how many tokens went in and out, the speed in tokens per second, the time to the first token and the total time |
| `:chat` | Without a prompt: the **whole chat as the model receives it** (system prompt, every message, attached file text, tool calls and results), each message with its size in tokens and the text coloured token by token, plus the total and the biggest consumers |
| `:dump [full]` | Same as `:chat` without a prompt. Long messages are cut after 40 lines; `:dump full` shows everything |
| `:ctx` | Only the sizes: what fills the context window, message by message |
| `:compact [keep]` | Sum up the older part of the chat and keep the last messages (6 by default). The summary is shown as a note and sent in place of the old messages, so the chat fits the window again |
| `:cost` | Tokens of this run and what they cost at your prices |
| `:price [in out]` | Show or set your prices, in dollars per million tokens (`:price 3 15`, or `:price clear`). They are saved with your settings |
| `:budget [amount]` | Show or set a cost warning for this run (`:budget 2`, or `:budget clear`). A note is added once when the estimate passes it |
| `:colors [on\|off]` | Turn the yellow/green token colours on or off |
| `:tokens` | Token usage of this run (as reported by the server), speed of the last reply and the context window |
| `:top` | CPU, RAM, swap and GPU usage right now, with bars (CPU, RAM and swap on Linux and FreeBSD; GPU through `nvidia-smi` for NVIDIA or sysfs for AMD) |
| `:images` | List the pictures of this chat |
| `:view [n\|path]` | Show a picture: by number (see `:images`), by file path, or the newest one |
| `:copy` | Copy the last AI reply to the clipboard |
| `:export [name]` | Save the chat as a Markdown file in `~/.local/share/vicunia/exports/` |
| `:set [key value]` | Show or change `temp`, `top_p`, `top_k` or `ctx` (`default` clears one). Saved like the Settings screen, with the same limits |
| `:system [text]` | Show, set or clear (`:system clear`) the system prompt |
| `:limits [on\|off]` | Size caps for attachments, files read by tools and calculator expressions. On by default; `:limits off` turns them off for this run, `:limits on` turns them back on, `:limits` alone shows the state |
| `:vulkan [on\|off]` | Optional Vulkan acceleration for a local Ollama server. Off by default. It saves `OLLAMA_VULKAN=1` or `0` for the next server start; a running server must be restarted. Hardware and Ollama support are checked where possible, and unknown results are reported as unknown |
| `:writes [on\|off]` | Experimental: let the model create and edit files and folders in the start folder, and move files to `.trash/`. Off by default; every change waits for a `y`. `:writes` alone shows the state |
| `:models [text]` | List the models, optionally only those containing `text` |
| `:show [model]` | Details about a model: family, size, quantization, context length, capabilities |
| `:ps` | Models currently loaded in memory (Ollama) |
| `:unload [model]` | Free a model from memory (Ollama), all loaded models by default |
| `:instant-unload [on\|off]` | Unload the previous model when you switch models. Saved. With no argument it shows the effective value and whether it is automatic (chosen from your RAM and the model size) or set by you. It applies to the shared Ollama server, so other applications see it too |
| `:idle-timeout [minutes]` | How long Ollama keeps a model loaded after its last request, 1 to 1440 minutes (default 5). Saved, and sent as `keep_alive` with Ollama chat requests |
| `:switch <name>` | Switch to another model (a part of the name is enough) |
| `:start` | Start the local Ollama server |
| `:stop` | Stop the reply that is being generated |
| `:kill` | Stop the Ollama server, if Vicunia started it |
| `:save [name]` | Save this console log as a `.json` file |
| `:logs` | Show where chats and console logs are saved, and the latest files |
| `:trash [restore\|empty]` | Deleted chats: list them, put one back (`restore`, a part of the name is enough) or empty the folder for good (`empty`) |
| `:clear` | Clear the console |
| `:exit` | Close the console |

### 🎨 About the token colours

Every model has its own tokenizer and Vicunia has none, so the colours come in two kinds:

* **The reply** of a `:chat <prompt>`: one streamed chunk is (almost always) one token, so these boundaries are real.
* **Text that was only sent** (system prompt, your messages, attached files): cut with a rough imitation of a BPE tokenizer. The sizes are estimates, close for English text. When the server reported a count for the last reply, `:chat` shows it next to the estimate.

Images are not counted: each one costs the model extra tokens. Saved console logs (`:save`) never contain colour codes.

### 🖼️ Image viewer

| Terminal | What happens |
| --- | --- |
| kitty, Ghostty | Drawn inline (kitty graphics protocol) |
| WezTerm, iTerm2, mintty | Drawn inline (iTerm2 image protocol) |
| anything else, tmux, screen | Opened in the default viewer: `xdg-open` / `gio open` (Linux, FreeBSD), `open` (macOS), `termux-open` (Termux), `wslview` (WSL), `start` (Windows) |

Pictures are shrunk to at most 1800 pixels before they are sent to the terminal. WebP is drawn inline by WezTerm and iTerm2; in kitty and Ghostty it opens in the default viewer unless you build with `go get golang.org/x/image/webp && go build -tags webp`. On FreeBSD install `xdg-utils` for the default viewer. Set `VICUNIA_IMAGE=kitty`, `iterm` or `off` to override the detection (for example over SSH, or inside tmux with passthrough enabled).

### 📊 Live load in the header

Press **`Alt+H`** in Chat Mode to show or hide the CPU, RAM, swap (only when it is in use) and GPU percentages in the header. They update every two seconds and turn yellow and red as the load grows. While they are hidden, nothing is read and no timer runs.

## 💾 Where things are stored

* **Settings and keys:** `config.json` in your user config folder (`~/.config/vicunia/` on Linux).
* **Hugging Face token:** `hf_token` beside `config.json`, saved with mode `0600`. It is separate from `config.json` and is not stored in the OS keyring.
* **llama.cpp GGUF files:** `~/.local/share/ollama-tui/models/llamacpp/` by default, or the folder set with `:cpp-dir` / `:llamacpp-dir`.
* **Saved chats:** `~/.local/share/vicunia/chats/` (chats saved by older versions are moved there automatically).
* **Deleted chats:** `~/.local/share/vicunia/trash/`. `u` in the history browser puts the newest one back; `:trash empty` removes them for good.
* **Saved console logs:** `~/.local/share/vicunia/console/`, as `.json` files with the log lines, the model and the token totals.
* **The open chat:** `~/.local/share/vicunia/session.json`, written after every reply so the next run can offer it back.

## 🧪 Development & Tests

```bash
go test -v .
```

Live Hugging Face integration tests require the integration build tag:

```bash
go test -tags integration -run TestLiveHF -v
```

The tests cover the parts that don't need a screen: the token splitter and the conversation dump, the image viewer's protocol detection and escape codes, message building, the calculator and file-tool safety checks, the OpenAI/OpenRouter stream parser, model list parsing and the formatting helpers. Please run them before opening a pull request.

A GitHub workflow (`.github/workflows/test.yml`) builds and vets the code on Linux, macOS and Windows and runs the tests on Linux, so a broken platform shows up before a release is made.

### Where the code lives

Everything is one Go package (`main`), because every screen is a method on the same `model` and they all share its fields. Files are named after their job, not their history:

| File | What it holds |
| --- | --- |
| `main.go`, `app.go`, `types.go` | Startup, the `model`, config, folders, shared types |
| `update.go`, `input.go`, `input_chat.go` | Message dispatch and key handling |
| `view.go`, `screen.go`, `header.go`, `format.go` | Screens, page frame, header, formatting |
| `chat.go`, `reply.go`, `ollama.go` | Chat box, the reply cycle, Ollama calls |
| `pull.go`, `settings.go`, `tools.go` | Model pull, settings, local tools |
| `editor.go`, `alpaca.go`, `fileutil.go` | Built-in Alpaca text editor: open, save, paths and safe writes |
| `explorer*.go`, `diskspace_*.go` | The library explorer and the per-OS disk check |
| `console*.go` | The console and its commands |
| `cloud.go`, `imageview*.go`, `tokenize.go`, `tokenview.go`, `stats.go`, `memfit.go`, `session.go` | Backends, image viewer, tokens, load, memory fit, saved chat |

`doc.go` has the same map as a package comment. Each test file sits next to the code it tests.

## 🖥️ Platform Support

- Tested natively and working:
  - Linux
  - FreeBSD
  - Android (tested via Termux)
- Expected to work (untested):
  - macOS / Darwin
  - Windows
- Experimental / untested:
  - NetBSD
  - OpenBSD

> The project is primarily developed and validated on Linux and FreeBSD. Other Unix-like platforms and Windows are expected to be compatible, but native support is not yet officially confirmed.

## Known Limitations

- Tool calling depends on the selected model, and small models sometimes call tools badly.
- The context meter is an estimate (about 4 characters per token). For Ollama it uses your context setting (4096 by default), for cloud models the model's own limit.
- For OpenAI, vision, tools and reasoning support are guessed from the model name, because the API doesn't report them.
- On cloud backends the Thinking toggle only controls whether reasoning text is shown. OpenAI's reasoning models also reject a custom temperature, so leave that field empty for them.
- Pulling from the Ollama library and changing the Ollama host only work for Ollama.
- Token colorizing is still a bit experimental so it might act up a bit (or a lot)

## 🛠️ Built With

* [Bubble Tea](https://github.com/charmbracelet/bubbletea) - The TUI framework.
* [Bubbles](https://github.com/charmbracelet/bubbles) - Text inputs and scrolling views.
* [Lipgloss](https://github.com/charmbracelet/lipgloss) - Style definitions for nice terminal layouts.
* [Glamour](https://github.com/charmbracelet/glamour) - Markdown rendering in the terminal.
* [Ollama API](https://github.com/ollama/ollama/blob/main/docs/api.md) - The local AI backend.
* [OpenRouter](https://openrouter.ai/docs) and [OpenAI](https://platform.openai.com/docs) APIs - The cloud backends.

> Note: In v1.1.3 and earlier, the `install.ps1` file may appear in non-Windows archives due to a `goreleaser.yml` misconfiguration. This is harmless and will be fixed in future releases. (whoops! sorry about that.)

## 📄 License

This project is licensed under the GNU General Public License v3.0 (GPL-3.0). See the [LICENSE](LICENSE) file for details.
