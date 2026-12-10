//go:build !plan9

package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

const (
	paneTransitionDuration = 125 * time.Millisecond
	paneTransitionFrame    = 16 * time.Millisecond
)

// paneTransitionTick is separate from the one-second application tick so a
// pane transition can be smooth without making autosave/sync work run faster.
// The generation makes an already-queued frame harmless after a snap or
// resize.
type paneTransitionTick struct {
	when       time.Time
	generation uint64
}

type paneTransition struct {
	from, to    paneAppearance
	frame       paneAppearance
	startedAt   time.Time
	initialized bool
	active      bool
	scheduled   bool
	generation  uint64
}

func (p *paneTransition) setImmediate(target paneAppearance) {
	p.generation++
	p.from, p.to = target, target
	p.frame = target
	p.startedAt = time.Time{}
	p.initialized = true
	p.active = false
	p.scheduled = false
}

func (p *paneTransition) current(now time.Time) paneAppearance {
	if !p.initialized || !p.active {
		return p.to
	}
	if !now.Before(p.startedAt.Add(paneTransitionDuration)) {
		return p.to
	}
	progress := max(0, float64(now.Sub(p.startedAt))/float64(paneTransitionDuration))
	// Smooth-step avoids a visibly abrupt start/stop while retaining a short
	// fixed transition that cannot hold up terminal input.
	progress = progress * progress * (3 - 2*progress)
	return interpolatePaneAppearance(p.from, p.to, progress)
}

func interpolatePaneAppearance(from, to paneAppearance, progress float64) paneAppearance {
	if progress <= 0 {
		return from
	}
	if progress >= 1 {
		return to
	}
	return paneAppearance{
		sidebarWidth:      int(float64(from.sidebarWidth) + float64(to.sidebarWidth-from.sidebarWidth)*progress + .5),
		searchBrightness:  from.searchBrightness + (to.searchBrightness-from.searchBrightness)*progress,
		sidebarBrightness: from.sidebarBrightness + (to.sidebarBrightness-from.sidebarBrightness)*progress,
	}
}

// retarget starts from the frame currently visible, rather than from the
// previous target. This is what makes rapid Tab/Shift-Tab changes settle
// cleanly instead of jumping back through stale widths.
func (p *paneTransition) retarget(target paneAppearance, now time.Time) bool {
	if !p.initialized {
		p.setImmediate(target)
		return false
	}
	current := p.frame
	if current == target {
		p.setImmediate(target)
		return false
	}
	p.from, p.to = current, target
	p.frame = current
	p.startedAt = now
	p.active = true
	return true
}

func (p *paneTransition) finish(now time.Time) bool {
	if !p.active {
		return false
	}
	if now.Before(p.startedAt.Add(paneTransitionDuration)) {
		return false
	}
	p.setImmediate(p.to)
	return true
}

// updatePaneTransition is called after the ordinary Model update. It compares
// the new focus/rows/terminal state with the current target, starts or
// retargets a transition, and schedules at most one frame tick at a time.
func (m *Model) updatePaneTransition(msg tea.Msg) tea.Cmd {
	now := time.Now()
	if frame, ok := msg.(paneTransitionTick); ok {
		if frame.generation != m.paneTransition.generation {
			// The frame belonged to a canceled transition. Do not consume the
			// current transition's scheduled slot.
			return nil
		}
		now = frame.when
		m.paneTransition.scheduled = false
	}

	desired := m.desiredPaneAppearance()
	_, resize := msg.(tea.WindowSizeMsg)
	modal := m.Overlay != "" && m.Overlay != "find" && m.Overlay != "substitute"
	if !m.animatePanes || resize || modal || m.Width < 80 || m.Height < 16 {
		m.paneTransition.setImmediate(desired)
		m.sizeEditor()
		return nil
	}

	if !m.paneTransition.initialized || m.paneTransition.to != desired {
		m.paneTransition.retarget(desired, now)
	}
	// Store one frame for layout, rendering, and editor sizing. Reading the
	// clock independently from View could otherwise round the width on either
	// side of a cell boundary.
	m.paneTransition.frame = m.paneTransition.current(now)
	m.sizeEditor()
	if m.paneTransition.finish(now) || !m.paneTransition.active || m.paneTransition.scheduled {
		return nil
	}
	m.paneTransition.scheduled = true
	generation := m.paneTransition.generation
	return tea.Tick(paneTransitionFrame, func(t time.Time) tea.Msg {
		return paneTransitionTick{when: t, generation: generation}
	})
}
