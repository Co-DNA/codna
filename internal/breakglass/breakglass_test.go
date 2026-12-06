package breakglass_test

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/Co-DNA/codna/internal/auth"
	"github.com/Co-DNA/codna/internal/breakglass"
	"github.com/Co-DNA/codna/internal/document"
	"github.com/Co-DNA/codna/internal/domain"
	"github.com/Co-DNA/codna/internal/sharing"
	"github.com/Co-DNA/codna/internal/store"
	"github.com/Co-DNA/codna/internal/testdb"
)

var st *store.Store

func TestMain(m *testing.M) {
	s, err := testdb.Open(context.Background(), "breakglass")
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping breakglass tests: %v\n", err)
		os.Exit(0)
	}
	st = s
	code := m.Run()
	s.Close()
	os.Exit(code)
}

func ctx() context.Context { return context.Background() }

var cli = domain.Management(domain.AuthCLI, uuid.Nil)

func person(t *testing.T, svc *auth.Service, name string) domain.Actor {
	t.Helper()
	u, err := svc.CreatePerson(ctx(), cli, name+"@codna.test", name, "a-sufficiently-long-password")
	if err != nil {
		t.Fatal(err)
	}
	a, err := svc.ActorByID(ctx(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// A share racing a quarantine must never leave a grant on a held document:
// either the share commits first and its grant is moved aside with the rest,
// or it waits for the quarantine and grants nothing. Run many times, with the
// two started together, so the window is actually probed.
func TestAShareCannotSlipInBehindAQuarantine(t *testing.T) {
	if err := testdb.Reset(ctx(), st); err != nil {
		t.Fatal(err)
	}
	authSvc := auth.New(st)
	docs := document.New(st)
	shares := sharing.New(st)
	bg := breakglass.New(st)
	owner := person(t, authSvc, "owner")
	reader := person(t, authSvc, "reader")

	for i := range 25 {
		doc, err := docs.Create(ctx(), owner, document.CreateInput{
			Space: domain.SpaceWiki, Title: fmt.Sprintf("Race %d", i), Content: "x",
		})
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		start := make(chan struct{})
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, _ = shares.Share(ctx(), owner, sharing.ShareRequest{
				DocumentRefs: []string{doc.ID.String()}, Recipient: reader.Email,
			})
		}()
		go func() {
			defer wg.Done()
			<-start
			if _, err := bg.Quarantine(ctx(), cli, doc.ID, "race"); err != nil {
				t.Errorf("quarantine %d: %v", i, err)
			}
		}()
		close(start)
		wg.Wait()

		grants, err := st.GrantsForDocument(ctx(), doc.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(grants) != 0 {
			t.Fatalf("round %d: a quarantined document holds %d grant(s)", i, len(grants))
		}
	}
}
