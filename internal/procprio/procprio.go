package procprio

import (
	"sync"
)

// PauseController allows an active FFmpeg child process to be suspended
// and resumed cleanly (e.g., when Plex/Jellyfin starts streaming).
type PauseController struct {
	mu      sync.Mutex
	pids    map[int]struct{}
	paused  bool
}

func NewPauseController() *PauseController {
	return &PauseController{
		pids: make(map[int]struct{}),
	}
}

func (p *PauseController) Register(pid int) {
	if pid <= 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pids[pid] = struct{}{}
	if p.paused {
		_ = SuspendProcess(pid)
	}
}

func (p *PauseController) Unregister(pid int) {
	if pid <= 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.pids, pid)
}

func (p *PauseController) SetPaused(paused bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.paused == paused {
		return
	}
	p.paused = paused
	for pid := range p.pids {
		if paused {
			_ = SuspendProcess(pid)
		} else {
			_ = ResumeProcess(pid)
		}
	}
}

func (p *PauseController) IsPaused() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.paused
}
