package tsffrontend

import (
	"sync"
	"time"
)

// Trace is process-local, optional and never part of the wire protocol.
// One writer is the UI thread. Status and discovery also run on workers.
// Keep a rolling history and, separately, the first failed edit and its
// surroundings. Idle polling cannot displace that first incident.
type Trace struct {
	mu              sync.Mutex
	start           time.Time
	sessions, count uint64
	ring            [256]TraceEvent
	incident        []TraceEvent
}

type TraceEvent struct {
	Index                       uint64
	Micros                      int64
	Session, Action, Sequence   uint64
	Generation, ReplyGeneration uint64
	ActivationChanged           bool
	Operation, Stage            string
	Epoch, FocusGeneration      uint64
	Blocked, Fault              bool
}

type TraceSnapshot struct {
	Version          int
	Total            uint64
	Incident, Recent []TraceEvent
}

func NewTrace() *Trace { return &Trace{start: time.Now()} }

func (t *Trace) nextSession() uint64 {
	if t == nil {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.sessions++
	return t.sessions
}

func (t *Trace) recent(n uint64) []TraceEvent {
	n = min(n, t.count)
	list := make([]TraceEvent, 0, n)
	for i := t.count - n; i < t.count; i++ {
		list = append(list, t.ring[i%uint64(len(t.ring))])
	}
	return list
}

func (t *Trace) add(e TraceEvent, failure bool) uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	e.Index = t.count + 1
	if e.Operation == "ui" && (e.Stage == "release" || e.Stage == "release-backspace" || e.Stage == "release-candidate") {
		e.Action = e.Index
	}
	e.Micros = time.Since(t.start).Microseconds()
	t.ring[t.count%uint64(len(t.ring))] = e
	t.count++
	if t.incident == nil && failure {
		t.incident = t.recent(64)
	} else if t.incident != nil && len(t.incident) < 160 {
		t.incident = append(t.incident, e)
	}
	return e.Index
}

func (t *Trace) Snapshot() TraceSnapshot {
	t.mu.Lock()
	defer t.mu.Unlock()
	return TraceSnapshot{Version: 1, Total: t.count, Incident: append([]TraceEvent(nil), t.incident...), Recent: t.recent(uint64(len(t.ring)))}
}

// UI accepts fixed labels only. Never record a key name from a request,
// contact coordinates, payloads, errors, activation IDs or host identities.
func (t *Trace) UI(stage string, session, action, epoch, focus uint64, blocked, fault bool) uint64 {
	if t == nil {
		return 0
	}
	switch stage {
	case "release", "release-backspace", "release-candidate", "stale", "busy", "paused", "unbound", "validation-failed", "status-failed",
		"submit", "confirmed", "not-sent", "review", "revoke", "adopt", "acknowledge", "status-revoke", "end":
	default:
		return 0
	}
	return t.add(TraceEvent{Operation: "ui", Stage: stage, Session: session, Action: action, Epoch: epoch, FocusGeneration: focus, Blocked: blocked, Fault: fault}, stage == "review" || stage == "status-failed")
}

// Session is assigned once, before publication. Reading it must not wait
// behind an in-flight transport call while the UI is revoking focus.
func (c *Client) TraceSession() uint64 { return c.session }

func (c *Client) record(e TraceEvent, stage string) {
	if c.trace == nil {
		return
	}
	e.Stage = stage
	t := c.trace
	t.add(e, e.Operation != "bind32r2" && e.Operation != "status" && stage != "exchange" && stage != "applied" && stage != "delivered")
}
