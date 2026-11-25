package view

import (
	"fmt"
	"strings"
	"time"

	"github.com/baalimago/duls/internal/scan"
	"github.com/baalimago/duls/internal/tui"
)

// PhaseState is where one phase of the run stands.
type PhaseState uint8

const (
	// Waiting: the phase has not started.
	Waiting PhaseState = iota
	// Working: the phase runs.
	Working
	// Done: the phase finished.
	Done
	// Cut: a deadline or an interrupt stopped the phase.
	Cut
	// Skipped: the run ended without the phase; only an answer shows it.
	Skipped
)

// Phase is one phase of the run as the phase line shows it. Flash marks a
// phase that finished a moment ago; Cause and Limit say why a cut phase
// stopped.
type Phase struct {
	Name    string
	State   PhaseState
	Elapsed time.Duration
	Flash   bool
	Cause   scan.Stop
	Limit   time.Duration
}

// spinner is the working phase's braille frames.
var spinner = []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")

// phaseItem is one phase as plain text, for measuring, and styled.
type phaseItem struct {
	plain, styled      string
	short, shortStyled string
}

func (renderer) PhaseLine(phases []Phase, frame int, opts Options) string {
	width := clampWidth(opts.Width) - 2
	items := make([]phaseItem, 0, len(phases))
	for _, p := range phases {
		items = append(items, phaseOf(p, frame, opts))
	}
	for _, level := range []struct {
		sep   string
		short bool
	}{{"   ", false}, {"  ", false}, {"  ", true}, {" ", true}} {
		plain, styled := joinPhases(items, level.sep, level.short)
		if tui.Cells(plain) <= width {
			return "  " + styled
		}
	}
	plain, _ := joinPhases(items, " ", true)
	return "  " + cut(plain, width)
}

func joinPhases(items []phaseItem, sep string, short bool) (string, string) {
	plain := make([]string, 0, len(items))
	styled := make([]string, 0, len(items))
	for _, item := range items {
		if short {
			plain, styled = append(plain, item.short), append(styled, item.shortStyled)
			continue
		}
		plain, styled = append(plain, item.plain), append(styled, item.styled)
	}
	return strings.Join(plain, sep), strings.Join(styled, sep)
}

// phaseOf renders one phase. A finished phase keeps its time, which its short
// form drops when the line is narrow.
func phaseOf(p Phase, frame int, opts Options) phaseItem {
	s := opts.Style
	clock := Clock(p.Elapsed)
	switch p.State {
	case Working:
		mark := string(spinner[frame%len(spinner)])
		text := mark + " " + p.Name + " " + clock
		styled := s.Working(mark) + " " + p.Name + " " + clock
		return phaseItem{plain: text, styled: styled, short: text, shortStyled: styled}
	case Done:
		if p.Flash {
			text := "✓ " + p.Name + " " + clock
			return phaseItem{plain: text, styled: s.Flash(text), short: "✓ " + p.Name, shortStyled: s.Flash("✓ " + p.Name)}
		}
		return phaseItem{
			plain: "✓ " + p.Name + " " + clock, styled: s.Done("✓") + " " + p.Name + " " + s.Dim(clock),
			short: "✓ " + p.Name, shortStyled: s.Done("✓") + " " + p.Name,
		}
	case Cut:
		why := " · interrupt"
		if p.Cause == scan.StopDeadline {
			why = " · deadline"
			if p.Limit > 0 {
				why = " · limit " + p.Limit.String()
			}
		}
		text := "◐ " + p.Name + " " + clock + why
		styled := s.Cut("◐") + " " + p.Name + " " + clock + s.Dim(why)
		return phaseItem{plain: text, styled: styled, short: text, shortStyled: styled}
	case Skipped:
		text := "– " + p.Name
		return phaseItem{plain: text, styled: s.Dim(text), short: text, shortStyled: s.Dim(text)}
	default:
		text := "· " + p.Name
		return phaseItem{plain: text, styled: s.Dim(text), short: text, shortStyled: s.Dim(text)}
	}
}

// Clock is a phase's elapsed time: `<0.1s` under a tenth of a second, then
// rounded to the nearest tenth below 100 s, and to the nearest second in
// minutes and seconds above. It is the one place the visual form states time
// (architecture/view.md).
func Clock(d time.Duration) string {
	if d < 100*time.Millisecond {
		return "<0.1s"
	}
	if tenths := (d + 50*time.Millisecond) / (100 * time.Millisecond); tenths < 1000 {
		return fmt.Sprintf("%d.%ds", tenths/10, tenths%10)
	}
	seconds := (d + 500*time.Millisecond) / time.Second
	return fmt.Sprintf("%dm%02ds", seconds/60, seconds%60)
}
