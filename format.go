package main

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// tickCmd fires once a second while a reply is being generated, so the
// elapsed-time counter in the status bar keeps updating.
func tickCmd(ch chan OllamaGenerateRes) tea.Cmd {
	return tea.Tick(time.Second, func(time.Time) tea.Msg {
		return tickMsg{ch: ch}
	})
}

// generatingStatus is the status-bar text while a reply is in progress. Until
// the first token arrives it says we are waiting for the model (loading a big
// model can take a while, or even swap if it doesn't fit in RAM); afterwards it
// just shows how long the reply has been running.
func (m model) generatingStatus() string {
	secs := int(time.Since(m.genStart).Seconds())
	if m.gotOutput {
		return fmt.Sprintf("Generating... %ds (Alt+S to stop)", secs)
	}
	switch {
	case secs >= 60:
		return fmt.Sprintf("Waiting for the model... %ds • it may not fit in RAM (Alt+S to stop)", secs)
	case secs >= 20:
		return fmt.Sprintf("Waiting for the model... %ds • big models load slowly (Alt+S to stop)", secs)
	}
	return fmt.Sprintf("Waiting for the model... %ds (Alt+S to stop)", secs)
}

// --- Elapsed time / formatting helpers ---

// formatDuration prints a duration the way people read it: 3.4s, 42s, 2m 5s.
func formatDuration(d time.Duration) string {
	switch {
	case d < 10*time.Second:
		return fmt.Sprintf("%.1fs", d.Seconds())
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm %ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
}

// humanBytes uses decimal units (1000): 6.0 GB is 6,000,000,000 bytes.
// File sizes use this form.
func humanBytes(n int64) string {
	const unit = 1000
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "kMGTPE"[exp])
}

// humanIBytes uses binary units (1024) with correct IEC labels: 1 GiB is
// 1,073,741,824 bytes. System memory and swap use this form, so the numbers
// match free(1), top(1) and task managers that show GiB.
func humanIBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KiB", "MiB", "GiB", "TiB", "PiB", "EiB"}
	v := float64(n)
	i := -1
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}

// barStyles keeps the bar styles by colour. There are only a few colours and
// they never change, so each style is built once.
var barStyles = map[lipgloss.Color]lipgloss.Style{}

func barStyle(c lipgloss.Color) lipgloss.Style {
	if s, ok := barStyles[c]; ok {
		return s
	}
	s := lipgloss.NewStyle().Foreground(c)
	barStyles[c] = s
	return s
}

// colorBar draws a bar of the given width: filled cells in color, the rest grey.
func colorBar(frac float64, width int, color lipgloss.Color) string {
	if frac < 0 {
		frac = 0
	}
	if frac > 1 {
		frac = 1
	}
	filled := int(frac * float64(width))
	return barStyle(color).Render(strings.Repeat("█", filled)) +
		barEmptyStyle.Render(strings.Repeat("░", width-filled))
}

func progressBar(frac float64, width int) string {
	return colorBar(frac, width, colorGreen)
}
