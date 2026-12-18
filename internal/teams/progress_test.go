package teams

import (
	"testing"
	"time"

	"github.com/Co-DNA/codna/internal/domain"
)

func TestAPersonIsToldHowFetchingGoes(t *testing.T) {
	h := newHarness(t)
	dana := h.person("dana@bank.test")
	eve := h.person("eve@bank.test")
	h.graph.users["dana@bank.test"] = "ms-dana"
	w := NewWatcher(st, 5*time.Minute)

	// Before CoDNA has asked Microsoft anything.
	p, err := w.For(h.ctx, eve)
	if err != nil || p.LastAsked != nil || p.Every != 300 || len(p.OnTheWay) != 0 {
		t.Fatalf("before the first run: %+v, %v", p, err)
	}

	// A recording Microsoft listed whose download breaks off: on its way,
	// to try again, and only for the person who organised the meeting.
	recorded := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	h.graph.subjects["mtg-1"] = "Weekly"
	h.graph.add("ms-dana", Recording{ID: "rec-1", MeetingID: "mtg-1", CreatedDateTime: &recorded}, media(20000, 1))
	h.graph.cut = true
	s := h.service("dana@bank.test")
	h.run(s)

	p, err = w.For(h.ctx, dana)
	if err != nil || p.LastAsked == nil || p.Unanswered != nil || len(p.OnTheWay) != 1 {
		t.Fatalf("dana, with a download broken off: %+v, %v", p, err)
	}
	if o := p.OnTheWay[0]; o.State != OnTheWayWaiting || o.NextTryAt == nil || o.Title != Title("Weekly", &recorded) {
		t.Errorf("dana's recording on its way: %+v", o)
	}
	if p, _ := w.For(h.ctx, eve); p.LastAsked == nil || len(p.OnTheWay) != 0 || p.Unanswered != nil {
		t.Errorf("eve, who organised nothing: %+v", p)
	}
	agent := domain.Actor{ID: domain.NewID(), Kind: domain.KindAgent, Email: "dana@bank.test"}
	if p, _ := w.For(h.ctx, agent); len(p.OnTheWay) != 0 || p.Unanswered != nil {
		t.Errorf("an agent is told of recordings or trouble: %+v", p)
	}

	// Microsoft answers nobody: dana is told it did not answer about her
	// meetings, and eve is not.
	h.graph.down = true
	_, _ = s.RunOnce(h.ctx)
	if p, _ := w.For(h.ctx, dana); p.Unanswered == nil {
		t.Errorf("dana is not told Microsoft did not answer: %+v", p)
	}
	if p, _ := w.For(h.ctx, eve); p.Unanswered != nil {
		t.Errorf("eve is told of trouble with someone else's meetings: %+v", p)
	}

	// Answering again, the recording is filed and no longer on its way.
	h.graph.down, h.graph.cut = false, false
	if _, err := st.Pool().Exec(h.ctx, "UPDATE teams_recordings SET next_try_at = now()"); err != nil {
		t.Fatal(err)
	}
	h.run(s)
	if p, _ := w.For(h.ctx, dana); len(p.OnTheWay) != 0 || p.Unanswered != nil {
		t.Errorf("after it was filed: %+v", p)
	}
}

func TestMicrosoftNotAnsweringIsToldFromARefusal(t *testing.T) {
	for _, c := range []struct {
		kept string
		want bool
	}{
		{trim((&GraphError{Status: 504, Code: "UnknownError"}).Error()), true},
		{trim((&GraphError{Status: 503}).Error()), true},
		{"ask Microsoft Graph: Get \"https://graph.microsoft.com/v1.0/x\": context deadline exceeded", true},
		{trim((&GraphError{Status: 404, Code: "NotFound", Message: "UnknownError"}).Error()), false},
		{trim((&GraphError{Status: 403, Code: "Forbidden", Message: "No application access policy."}).Error()), false},
		{"find them at Microsoft: Microsoft answered 404 (Request_ResourceNotFound): Resource does not exist.", false},
	} {
		if got := unanswered(c.kept); got != c.want {
			t.Errorf("unanswered(%q) = %v, want %v", c.kept, got, c.want)
		}
	}
}
