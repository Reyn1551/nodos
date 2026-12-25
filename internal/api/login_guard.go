package api

import (
	"sync"
	"time"
)

const (
	guardWindow = 15 * time.Minute

	maxPasswordFails = 5  // per email and address
	maxOTPFails      = 10 // per account, whatever the address
	maxReauthFails   = 5  // wrong current password inside a session
	accountWarnFails = 20 // per email from any address: warn, never lock, so nobody can lock the owner out
)

// loginGuard counts failed attempts in memory and locks a key for a while after too many.
type loginGuard struct {
	mu      sync.Mutex
	entries map[string]*guardEntry
	now     func() time.Time
}

type guardEntry struct {
	fails       int
	windowEnds  time.Time
	lockedUntil time.Time
}

const guardMaxEntries = 10000

func newLoginGuard() *loginGuard {
	return &loginGuard{entries: map[string]*guardEntry{}, now: time.Now}
}

// lockedFor returns how long a key stays locked, or 0.
func (g *loginGuard) lockedFor(key string) time.Duration {
	g.mu.Lock()
	defer g.mu.Unlock()
	if e := g.entries[key]; e != nil {
		if d := e.lockedUntil.Sub(g.now()); d > 0 {
			return d
		}
	}
	return 0
}

// fail records a failed attempt and reports whether it was exactly the one that reached max.
// With lock set, reaching max also locks the key for guardWindow.
func (g *loginGuard) fail(key string, max int, lock bool) (reached bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	if len(g.entries) >= guardMaxEntries {
		for k, e := range g.entries {
			if now.After(e.windowEnds) && now.After(e.lockedUntil) {
				delete(g.entries, k)
			}
		}
		for k := range g.entries {
			if len(g.entries) < guardMaxEntries {
				break
			}
			delete(g.entries, k)
		}
	}
	e := g.entries[key]
	if e == nil || now.After(e.windowEnds) {
		e = &guardEntry{windowEnds: now.Add(guardWindow)}
		g.entries[key] = e
	}
	e.fails++
	if e.fails != max {
		return false
	}
	if lock {
		e.lockedUntil = now.Add(guardWindow)
	}
	return true
}

func (g *loginGuard) reset(key string) {
	g.mu.Lock()
	delete(g.entries, key)
	g.mu.Unlock()
}
