// Package main is Vicunia (formerly ollama-tui): a keyboard-first terminal
// client for Ollama, llama.cpp, OpenRouter and OpenAI.
//
// # Why one package
//
// Every screen is a method on model, and all screens read and write the same
// fields (chat, settings, pull, explorer, console). Moving those screens into
// their own packages would mean exporting model and its fields and changing
// every call site: a rewrite, not a move. So the code stays in package main
// and the files below are named after their job.
//
// # Where things are
//
// Startup and state
//
//	main.go        flags, config load, server start, run the program
//	app.go         the model struct, config file, data folders, ollama process
//	types.go       shared types, screens, pull steps, constants, http client
//
// Events
//
//	update.go      Update: hand every message to its handler
//	input.go       keys: exit question, host, attach, settings, history, keys,
//	               explorer, pull
//	input_chat.go  keys: model screen and chat
//
// Drawing
//
//	view.go        View, scrollable lists, chat help lines
//	screen.go      page frame, status line, viewport and message rendering
//	header.go      header, context meter, load percentages
//	format.go      time and size formatting, stream tickers
//
// Chat and models
//
//	chat.go        chat box helpers, usage, stop generation
//	reply.go       start a reply, run the tool calls, describe them
//	ollama.go      Ollama calls: capabilities, stream wait, message building
//	pull.go        pull and delete models, registry size check, pull screen
//	settings.go    settings screen, sampling options, context size
//	tools.go       the read-only local tools and the calculator
//	editor.go      the Alpaca editor: open a copy, save, close
//	alpaca.go      the built-in text editor (model, keys, view)
//	fileutil.go    paths (~ expansion), binary check, safe save, temp copy
//
// Library explorer
//
//	explorer.go         fetch and parse ollama.com, disk and memory check
//	explorer_screen.go  the explorer screens
//	explorer_keys.go    explorer keys, cursors, full description view
//	explorer_taglist.go tag list rendering
//	diskspace_*.go      free disk space, one file per operating system
//
// Console
//
//	console.go          core: input, parser, help, dispatch
//	console_commands.go commands that change state (limits, colors, set, ...)
//	console_ops.go      server work (:ps, :unload, :kill, :chat, :top, :save)
//	console_show.go     :models and :show
//
// Other subsystems
//
//	cloud.go       OpenRouter and OpenAI, including any OpenAI-compatible server
//	vicunia.go     the app name, the llama.cpp backend, Ctrl+E model sources
//	hf.go          Hugging Face lists, streamed downloads, GGUF import
//	hf_auth.go     Hugging Face token file, priority, masked settings field
//	hf_jobs.go     background download jobs shared by the HTTP API
//	hf_screen.go   the Ctrl+E chooser and the Hugging Face screen
//	api_extra.go   HTTP API: backends, llama.cpp, Hugging Face
//	llamacpp.go    llama.cpp model folder, llama-server process, streaming
//	settings_llamacpp.go  llama.cpp settings checks (folder, server, port, ctx, GPU)
//	console_llamacpp.go   :cpp-dir, :cpp-server, :cpp-port, :cpp-gpu, :keep-gguf
//	imageview.go   image protocol detection; imageview_ui.go draws and opens
//	tokenize.go    token splitting; tokenview.go the token/dump view
//	stats.go       CPU, RAM, swap and GPU readings
//	memfit.go      "may not fit in memory" warning for a download
//	session.go     the auto-saved chat offered at start-up
package main
