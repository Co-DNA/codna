package domain

import (
	"testing"

	"github.com/google/uuid"
)

// An agent answering someone sees a connection's data only when they may see
// it too (docs/adr/0051, docs/adr/0038).
func TestAnAskedAgentSeesOnlyWhatItsAskerMaySee(t *testing.T) {
	owner, agent, asker, other := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	shared := Source{Owner: &owner, Grants: []Grant{
		{PrincipalType: PrincipalUser, PrincipalID: agent},
		{PrincipalType: PrincipalUser, PrincipalID: asker},
	}}
	instance := Source{}
	bot := Actor{ID: agent, Kind: KindAgent}
	if !shared.Sees(bot) {
		t.Fatal("the agent does not see a connection shared with it")
	}
	bot.Asker = &Asker{ID: asker}
	if !shared.Sees(bot) {
		t.Error("answering someone who may see it, the agent did not")
	}
	bot.Asker = &Asker{ID: other}
	if shared.Sees(bot) {
		t.Error("answering someone who may not see it, the agent did")
	}
	if instance.Sees(Actor{ID: agent, Kind: KindAgent, Asker: &Asker{ID: asker}}) {
		t.Error("an agent saw the instance's connection's data")
	}
}
