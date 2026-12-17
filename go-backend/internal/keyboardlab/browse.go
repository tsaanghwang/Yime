package keyboardlab

import (
	"errors"
	"time"

	"github.com/tsaanghwang/Yime/go-backend/input_methods/yime/engineapi"
)

// CandidatePage reads the desktop grid in order on a private cursor. It shares
// the immutable index, never the live page, selection, revision or event cache.
// The session lock also prevents Runtime.Close from releasing the mapped index.
func (a *Service) CandidatePage(id string, revision uint64, page int) (engineapi.State, error) {
	a.mu.Lock()
	s := a.sessions[id]
	if a.stopped || s == nil {
		a.mu.Unlock()
		return engineapi.State{}, errors.New("candidate session closed")
	}
	s.mu.Lock()
	a.mu.Unlock()
	defer s.mu.Unlock()
	if s.closed || s.revision != revision || s.engine.Modes().Input != "chinese" || s.pendingMiddleDots != 0 || len(s.state.Candidates) == 0 {
		return engineapi.State{}, errors.New("stale candidate list")
	}
	s.lastUsed = time.Now()
	var result engineapi.Result
	var err error
	b := s.browser
	if page == 0 {
		base, e := a.newEngine(s.mode)
		if e != nil {
			return engineapi.State{}, e
		}
		b = &keyboardEngine{base: base, modes: s.engine.modes, closeSingleQuote: s.engine.closeSingleQuote, closeDoubleQuote: s.engine.closeDoubleQuote}
		b.Reset()
		// RawInput contains only the accepted ASCII composition. Preserve the
		// adapter's literal candidate and carry-over mapping for coding symbols.
		for _, code := range s.state.RawInput {
			result, err = b.Apply(engineapi.Event{Operation: engineapi.AppendCode, Code: string(code)})
			if err != nil || result.Commit != "" {
				return engineapi.State{}, errors.New("cannot reconstruct composition")
			}
		}
	} else {
		if b == nil || page != b.state.PageNumber+1 || !b.state.HasNext {
			return engineapi.State{}, errors.New("invalid candidate cursor")
		}
		result, err = b.Apply(engineapi.Event{Operation: engineapi.PageNext})
	}
	state := result.State
	if err != nil || result.Commit != "" || state.PageNumber != page || state.RawInput != s.state.RawInput || len(state.Candidates) == 0 {
		s.browser = nil
		return engineapi.State{}, errors.New("candidate page changed")
	}
	s.browser = b
	return state, nil
}
