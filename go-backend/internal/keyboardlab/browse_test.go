package keyboardlab

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestDesktopBrowseKeepsLivePageAndLiteralCarry(t *testing.T) {
	sym := codingSymbols()[0]
	var records strings.Builder
	for i := 0; i < 27; i++ {
		fmt.Fprintf(&records, "词条%d\t%s\t%d\n", i, sym, 100-i)
	}
	for _, mode := range Modes() {
		a := testLabWithRecords(t, records.String())
		s := event(t, a, openSession(t, a, mode), "type", "input", sym)
		s = pageEvent(t, a, s, "next", 1)
		var got []string
		for page := 0; ; page++ {
			state, err := a.service.CandidatePage(s.SessionID, s.Revision, page)
			if err != nil {
				t.Fatal(err)
			}
			if page == 1 && !reflect.DeepEqual(state.Candidates, s.State.Candidates) {
				t.Fatal("carried dictionary candidate changed")
			}
			for _, c := range state.Candidates {
				got = append(got, c.Text)
			}
			if !state.HasNext {
				break
			}
		}
		if len(got) != 28 || got[8] != sym || got[9] != "词条8" || got[27] != "词条26" {
			t.Fatal("missing or displaced item", got)
		}
		result, err := a.service.Dispatch(Event{SessionID: s.SessionID, BaseRevision: s.Revision, EventID: "select", Type: "select", CandidateID: s.State.Candidates[0].ID}).Decode()
		if err != nil || !result.OK || result.Commit != "词条8" {
			t.Fatal("browser changed the live engine", result, err)
		}
		if _, err := a.service.CandidatePage(s.SessionID, s.Revision, 0); err == nil {
			t.Fatal("old cursor after commit")
		}
	}
}
