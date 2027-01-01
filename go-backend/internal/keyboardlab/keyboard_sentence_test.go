package keyboardlab

import (
	"fmt"
	"strings"
	"testing"
)

func TestKeyboardSentenceSelection(t *testing.T) {
	a := testLabWithRecords(t, "你好\tni hau\t100\n我\twuo\t100\n很好\theN hau\t100\n")
	defer a.service.Close()
	s := directState(t, a.service.Open("variable", a.layoutID), 200)
	seq := 0
	apply := func(kind, code, id string, status int) Response {
		seq++
		return directState(t, a.service.Dispatch(Event{Type: kind, Code: code, CandidateID: id, SessionID: s.SessionID, EventID: fmt.Sprint(seq), BaseRevision: s.Revision}), status)
	}
	typeCode := func(raw string) {
		for _, r := range raw {
			s = apply("input", string(r), "", 200)
			if s.Commit != "" {
				t.Fatal("premature commit", s.Commit)
			}
		}
	}
	typeCode("nihauwuoheNhau")
	const want = "你好我很好"
	if s.State.Sentence == nil || s.State.Sentence.Text != want || !s.State.Sentence.Exact {
		t.Fatal(s.State)
	}
	if len(s.State.Candidates) != 1 || s.State.Candidates[0].Text != want {
		t.Fatal("complete sentence missing from touch strip", s.State.Candidates)
	}
	id := s.State.Candidates[0].ID
	page, err := a.service.CandidatePage(s.SessionID, s.Revision, 0)
	if err != nil || len(page.Candidates) != 1 || page.Candidates[0].ID != id {
		t.Fatal("grid", page, err)
	}
	s = apply("backspace", "", "", 200)
	if s.Commit != "" || s.State.RawInput != "nihauwuoheNha" || len(s.State.Candidates) != 1 || s.State.Candidates[0].Exact || s.State.Candidates[0].Text != want {
		t.Fatal("incomplete", s)
	}
	apply("select", "", id, 400)
	prefix := s.State.Candidates[0].ID
	page, err = a.service.CandidatePage(s.SessionID, s.Revision, 0)
	if err != nil || len(page.Candidates) != 1 || page.Candidates[0].ID != prefix {
		t.Fatal("incomplete grid", page, err)
	}
	typeCode("u")
	apply("select", "", prefix, 400)
	s = apply("select", "", s.State.Candidates[0].ID, 200)
	if s.Commit != want || s.State.RawInput != "" {
		t.Fatal(s)
	}
	apply("select", "", id, 400)
	typeCode("nihau")
	if len(s.State.Candidates) != 1 || s.State.Candidates[0].Text != "你好" {
		t.Fatal("dictionary candidate changed")
	}
	typeCode("wuoheNha")
	s = apply("select", "", s.State.Candidates[0].ID, 200)
	if s.Commit != want || s.State.RawInput != "" {
		t.Fatal("prefix selection", s)
	}
}

func TestKeyboardSentenceLongID(t *testing.T) {
	a := testLab(t)
	defer a.service.Close()
	s := directState(t, a.service.Open("variable", a.layoutID), 200)
	for i := 0; i < 36; i++ {
		s = directState(t, a.service.Dispatch(Event{SessionID: s.SessionID, BaseRevision: s.Revision, EventID: fmt.Sprint(i), Type: "input", Code: "a"}), 200)
	}
	if len(s.State.Candidates) != 1 || len(s.State.Sentence.ID) <= 512 {
		t.Fatal("long sentence fixture")
	}
	r := directState(t, a.service.Dispatch(Event{SessionID: s.SessionID, BaseRevision: s.Revision, EventID: "choose", Type: "select", CandidateID: s.State.Candidates[0].ID}), 200)
	if r.Commit != strings.Repeat("小写", 36) {
		t.Fatal(r.Commit)
	}
}
